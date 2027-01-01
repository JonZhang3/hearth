package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"slices"
	"strings"
	"time"
)

// ListScripts returns persisted definitions in insertion order, without executing them.
func (s *SQLiteStorage) ListScripts(projectID string) ([]c.ScriptDefinition, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.requireScriptProjectLocked(projectID); err != nil {
		return nil, err
	}
	return s.listScriptsLocked(projectID)
}
func (s *SQLiteStorage) requireScriptProjectLocked(id string) error {
	var count int
	if err := s.conn.QueryRowContext(context.Background(), "SELECT count(*) FROM projects WHERE id=?", id).Scan(&count); err != nil {
		return err
	}
	if count != 1 {
		return fmt.Errorf("PROJECT_NOT_FOUND: %s", id)
	}
	return nil
}
func (s *SQLiteStorage) listScriptsLocked(projectID string) ([]c.ScriptDefinition, error) {
	rows, err := s.conn.QueryContext(context.Background(), "SELECT id,project_id,name,command,working_directory,coalesce(binding_id,''),created_at,updated_at FROM project_scripts WHERE project_id=? ORDER BY created_at ASC,rowid ASC", projectID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := []c.ScriptDefinition{}
	for rows.Next() {
		var value c.ScriptDefinition
		if err := rows.Scan(&value.ID, &value.ProjectID, &value.Name, &value.Command, &value.WorkingDirectory, &value.BindingID, &value.CreatedAt, &value.UpdatedAt); err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, rows.Err()
}
func normalizeScript(input c.ScriptCreateInput) (*c.ScriptCreateInput, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	value, err := c.ParseScriptCreateInput(raw)
	if err != nil {
		return nil, err
	}
	value.Name = trimAccountText(value.Name)
	// JavaScript trimEnd differs from Go TrimSpace for NEL and BOM.
	value.Command = strings.TrimRight(value.Command, "\u0009\u000a\u000b\u000c\u000d\u0020\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff")
	if value.Name == "" || trimAccountText(value.Command) == "" {
		return nil, errors.New("SCRIPT_INVALID: command name and command must not be empty")
	}
	return value, nil
}

// requireScriptFolderLocked refuses a command for a folder that its Project
// doesn't have. In a Project with several, every command names its folder.
func (s *SQLiteStorage) requireScriptFolderLocked(input *c.ScriptCreateInput) error {
	folders, err := s.listProjectHostBindingsLocked(input.ProjectID)
	if err != nil {
		return err
	}
	if input.BindingID == "" {
		local := slices.DeleteFunc(folders, func(folder c.ProjectHostBinding) bool { return folder.Host.Kind != "local" })
		if len(local) > 1 {
			input.BindingID = local[0].ID
		}
		return nil
	}
	if !slices.ContainsFunc(folders, func(folder c.ProjectHostBinding) bool { return folder.ID == input.BindingID }) {
		return sshPromptError("PROJECT_FOLDER_NOT_FOUND", "The Project no longer has this folder.")
	}
	return nil
}
func (s *SQLiteStorage) insertScriptLocked(input c.ScriptCreateInput, now string) (c.ScriptDefinition, error) {
	if err := s.requireScriptFolderLocked(&input); err != nil {
		return c.ScriptDefinition{}, err
	}
	value := c.ScriptDefinition{ID: uuid.NewString(), ProjectID: input.ProjectID, Name: input.Name, Command: input.Command, WorkingDirectory: input.WorkingDirectory, BindingID: input.BindingID, CreatedAt: now, UpdatedAt: now}
	_, err := s.conn.ExecContext(context.Background(), "INSERT INTO project_scripts(id,project_id,name,command,working_directory,binding_id,created_at,updated_at) VALUES(?,?,?,?,?,NULLIF(?,''),?,?)", value.ID, value.ProjectID, value.Name, value.Command, value.WorkingDirectory, value.BindingID, value.CreatedAt, value.UpdatedAt)
	return value, err
}

// CreateScript preserves intentional duplicate manual definitions, as the original does.
func (s *SQLiteStorage) CreateScript(input c.ScriptCreateInput) (*c.ScriptDefinition, error) {
	value, err := normalizeScript(input)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.requireScriptProjectLocked(value.ProjectID); err != nil {
		return nil, err
	}
	result, err := s.insertScriptLocked(*value, time.Now().UTC().Format("2006-01-02T15:04:05.000Z"))
	return &result, err
}

// CreateScripts atomically saves a discovery selection and ignores existing cwd/command pairs.
func (s *SQLiteStorage) CreateScripts(input c.ScriptCreateManyInput) (*c.ScriptCreateManyResult, error) {
	if len(input.Items) < 1 || len(input.Items) > 1000 {
		return nil, errors.New("select between 1 and 1000 commands")
	}
	values := make([]c.ScriptCreateInput, 0, len(input.Items))
	for _, item := range input.Items {
		item.ProjectID = input.ProjectID
		value, err := normalizeScript(item)
		if err != nil {
			return nil, err
		}
		values = append(values, *value)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.requireScriptProjectLocked(input.ProjectID); err != nil {
		return nil, err
	}
	result := &c.ScriptCreateManyResult{Created: []c.ScriptDefinition{}}
	err := s.transaction(func() error {
		previous, err := s.listScriptsLocked(input.ProjectID)
		if err != nil {
			return err
		}
		keys := map[string]bool{}
		for _, value := range previous {
			keys[value.BindingID+"\x00"+value.WorkingDirectory+"\x00"+value.Command] = true
		}
		now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
		for _, value := range values {
			key := value.BindingID + "\x00" + value.WorkingDirectory + "\x00" + value.Command
			if keys[key] {
				result.Skipped++
				continue
			}
			saved, err := s.insertScriptLocked(value, now)
			if err != nil {
				return err
			}
			keys[key] = true
			result.Created = append(result.Created, saved)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// getScriptLocked reads one saved command, or nil when it no longer exists.
// GetScript reads one saved command; a missing one is nil.
func (s *SQLiteStorage) GetScript(id string) (*c.ScriptDefinition, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.getScriptLocked(id)
}

func (s *SQLiteStorage) getScriptLocked(id string) (*c.ScriptDefinition, error) {
	var value c.ScriptDefinition
	err := s.conn.QueryRowContext(context.Background(), "SELECT id,project_id,name,command,working_directory,coalesce(binding_id,''),created_at,updated_at FROM project_scripts WHERE id=?", id).
		Scan(&value.ID, &value.ProjectID, &value.Name, &value.Command, &value.WorkingDirectory, &value.BindingID, &value.CreatedAt, &value.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &value, err
}

// UpdateScript changes a saved command under the same rules as creating one.
// It never runs or stops the command.
func (s *SQLiteStorage) UpdateScript(id string, input c.ScriptCreateInput) (*c.ScriptDefinition, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.getScriptLocked(id)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, fmt.Errorf("SCRIPT_NOT_FOUND: %s", id)
	}
	input.ProjectID = current.ProjectID
	value, err := normalizeScript(input)
	if err != nil {
		return nil, err
	}
	if err := s.requireScriptFolderLocked(value); err != nil {
		return nil, err
	}
	current.Name, current.Command, current.WorkingDirectory, current.BindingID = value.Name, value.Command, value.WorkingDirectory, value.BindingID
	current.UpdatedAt = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	_, err = s.conn.ExecContext(context.Background(), "UPDATE project_scripts SET name=?,command=?,working_directory=?,binding_id=NULLIF(?,''),updated_at=? WHERE id=?", current.Name, current.Command, current.WorkingDirectory, current.BindingID, current.UpdatedAt, id)
	return current, err
}

// DeleteScript removes a saved command. A run already in progress keeps
// running until it is stopped.
func (s *SQLiteStorage) DeleteScript(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.conn.ExecContext(context.Background(), "DELETE FROM project_scripts WHERE id=?", id)
	return err
}
