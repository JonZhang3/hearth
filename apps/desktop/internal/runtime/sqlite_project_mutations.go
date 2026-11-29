package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"runtime"
	"time"
)

func (s *SQLiteStorage) FindLocalProjectByPath(path string) (*c.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var id string
	err := s.conn.QueryRowContext(context.Background(), `SELECT p.id FROM projects p JOIN project_host_bindings b ON b.project_id=p.id WHERE b.host_key='local' AND b.root_path=? AND p.removed_at IS NULL`, path).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.getProjectLocked(id)
}

// RestoreRemovedLocalProject revives a Project removed from this directory,
// so its Worktrees keep their identities and its Chats return with it.
func (s *SQLiteStorage) RestoreRemovedLocalProject(path string) (*c.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var id string
	err := s.conn.QueryRowContext(context.Background(), `SELECT p.id FROM projects p JOIN project_host_bindings b ON b.project_id=p.id WHERE b.host_key='local' AND b.root_path=? AND p.removed_at IS NOT NULL`, path).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	err = s.transaction(func() error {
		if _, err := s.conn.ExecContext(context.Background(), `UPDATE projects SET removed_at=NULL WHERE id=?`, id); err != nil {
			return err
		}
		_, err := s.conn.ExecContext(context.Background(), `INSERT OR IGNORE INTO sidebar_project_order(id, position) VALUES (?, (SELECT COALESCE(MAX(position), 0) + 1 FROM sidebar_project_order))`, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.getProjectLocked(id)
}

// SaveLocalProjectMetadata preserves user-owned presentation on repository
// refresh, and commits the matching local binding in the same transaction.
func (s *SQLiteStorage) SaveLocalProjectMetadata(value c.Project, existing bool) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	parsed, err := c.ParseProject(raw)
	if err != nil {
		return err
	}
	value = *parsed
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		if existing {
			current, err := s.getProjectLocked(value.ID)
			if err != nil {
				return err
			}
			if current == nil {
				return sshPromptError("PROJECT_NOT_FOUND", "The Project does not exist.")
			}
			_, err = s.conn.ExecContext(context.Background(), `UPDATE projects SET root_path=?,vcs=?,updated_at=? WHERE id=?`, value.RootPath, value.VCS, value.UpdatedAt, value.ID)
			if err != nil {
				return err
			}
		} else {
			icon, _ := json.Marshal(value.IconPreference)
			_, err := s.conn.ExecContext(context.Background(), `INSERT INTO projects(id,name,root_path,vcs,icon_preference_json,automatic_icon_json,created_at,updated_at) VALUES(?,?,?,?,?,NULL,?,?)`, value.ID, value.Name, value.RootPath, value.VCS, string(icon), value.CreatedAt, value.UpdatedAt)
			if err != nil {
				return err
			}
		}
		id := "local:" + value.ID
		previous, err := s.getProjectHostBindingLocked(id)
		if err != nil {
			return err
		}
		binding := c.ProjectHostBinding{ID: id, ProjectID: value.ID, Host: c.ExecutionHost{Kind: "local"}, RootPath: value.RootPath, VCS: value.VCS, State: "ready", PathFlavor: "posix", CreatedAt: value.CreatedAt, UpdatedAt: value.UpdatedAt}
		if runtime.GOOS == "windows" {
			binding.PathFlavor = "win32"
		}
		if previous != nil {
			binding.WorkRootPath = previous.WorkRootPath
		}
		_, err = s.saveProjectHostBindingLocked(binding)
		return err
	})
}

func (s *SQLiteStorage) FindLocalWorktreeByPath(path string) (*c.Worktree, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var id string
	err := s.conn.QueryRowContext(context.Background(), `SELECT w.id FROM worktrees w JOIN project_host_bindings b ON b.id=w.binding_id WHERE b.host_key='local' AND w.path=? AND w.availability!='removed'`, path).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.getWorktreeLocked(id)
}

func (s *SQLiteStorage) IsLocalWorktreeRemoved(project, path string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found int
	err := s.conn.QueryRowContext(context.Background(), `SELECT 1 FROM removed_local_worktrees WHERE project_id=? AND path=?`, project, path).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
func (s *SQLiteStorage) RestoreLocalWorktree(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.conn.ExecContext(context.Background(), `DELETE FROM removed_local_worktrees WHERE path=?`, path)
	return err
}

// SyncLocalWorktrees retains missing rows and all existing display names/IDs.
// A Git refresh must not delete recoverable sessions or rename a user's worktree.
func (s *SQLiteStorage) SyncLocalWorktrees(project string, values []c.Worktree) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	binding, err := s.getLocalProjectBindingLocked(project)
	if err != nil {
		return err
	}
	if binding == nil {
		return sshPromptError("PROJECT_HOST_NOT_FOUND", "The Project host binding does not exist.")
	}
	for _, value := range values {
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		if _, err = c.ParseWorktree(raw); err != nil {
			return err
		}
		if value.ProjectID != project || value.BindingID != nil && *value.BindingID != binding.ID {
			return sshPromptError("WORKTREE_HOST_MISMATCH", "Worktree does not belong to this Project host.")
		}
	}
	return s.transaction(func() error {
		if _, err := s.conn.ExecContext(context.Background(), `UPDATE worktrees SET availability='unavailable' WHERE binding_id=? AND availability!='removed'`, binding.ID); err != nil {
			return err
		}
		for _, v := range values {
			var display any
			if v.DisplayName != nil {
				display = *v.DisplayName
			}
			_, err := s.conn.ExecContext(context.Background(), `INSERT INTO worktrees(id,project_id,binding_id,path,branch,head,is_main_worktree,availability,display_name) VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(binding_id,path) WHERE availability!='removed' DO UPDATE SET branch=excluded.branch,head=excluded.head,is_main_worktree=excluded.is_main_worktree,availability=excluded.availability`, v.ID, project, binding.ID, v.Path, v.Branch, v.Head, v.IsMainWorktree, v.Availability, display)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// UpdateProjectPresentation changes labels and icon preference, never paths,
// worktree identities, automatic icon snapshots or resource ownership.
func (s *SQLiteStorage) UpdateProjectPresentation(input c.ProjectUpdateInput) (*c.ProjectWithWorktrees, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	value, err := c.ParseProjectUpdateInput(raw)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	project, err := s.getProjectLocked(value.ProjectID)
	if err != nil {
		return nil, err
	}
	if project == nil {
		return nil, sshPromptError("PROJECT_NOT_FOUND", "Project "+value.ProjectID+" does not exist.")
	}
	icon := project.IconPreference
	if value.IconPreference != nil {
		icon = *value.IconPreference
	}
	encoded, _ := json.Marshal(icon)
	if _, err = s.conn.ExecContext(context.Background(), `UPDATE projects SET name=?,icon_preference_json=?,updated_at=? WHERE id=?`, value.Name, string(encoded), time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), value.ProjectID); err != nil {
		return nil, err
	}
	project, err = s.getProjectLocked(value.ProjectID)
	if err != nil {
		return nil, err
	}
	worktrees, err := s.listProjectWorktreesLocked(value.ProjectID)
	if err != nil {
		return nil, err
	}
	bindings, err := s.listProjectHostBindingsLocked(value.ProjectID)
	if err != nil {
		return nil, err
	}
	return &c.ProjectWithWorktrees{Project: *project, Worktrees: worktrees, HostBindings: &bindings}, nil
}
