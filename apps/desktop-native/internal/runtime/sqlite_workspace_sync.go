package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// FindWorkspaceByPath scopes identical paths by execution host. Nil means local,
// never whichever remote host happens to have a matching path.
func (s *SQLiteStorage) FindWorkspaceByPath(path string, host *c.ExecutionHost) (*c.Workspace, error) {
	owner := c.ExecutionHost{Kind: "local"}
	if host != nil {
		owner = *host
	}
	if owner.Kind != "local" && (owner.Kind != "ssh" || owner.ConnectionProfileID == nil || *owner.ConnectionProfileID == "") {
		return nil, errors.New("invalid Workspace execution host")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var id string
	err := s.conn.QueryRowContext(context.Background(), `SELECT w.id FROM workspaces w JOIN project_host_bindings b ON b.id=w.binding_id WHERE w.path=? AND b.host_key=?`, path, executionHostKey(owner)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.getWorkspaceLocked(id)
}

// SyncWorkspaces reconciles exactly one binding in a transaction. Existing
// path identity and display names survive discovery; absent entries remain as
// unavailable records so their sessions and history retain durable ownership.
func (s *SQLiteStorage) SyncWorkspaces(projectID string, workspaces []c.Workspace, bindingID *string) (err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.syncWorkspacesLocked(projectID, workspaces, bindingID)
}
func (s *SQLiteStorage) syncWorkspacesLocked(projectID string, workspaces []c.Workspace, bindingID *string) (err error) {
	var binding *c.ProjectHostBinding
	if bindingID != nil && *bindingID != "" {
		binding, err = s.getProjectHostBindingLocked(*bindingID)
	} else {
		binding, err = s.getLocalProjectBindingLocked(projectID)
	}
	if err != nil {
		return err
	}
	if binding == nil || binding.ProjectID != projectID {
		return sshPromptError("PROJECT_HOST_NOT_FOUND", "The Project host binding does not exist.")
	}
	values := make([]c.Workspace, 0, len(workspaces))
	for _, workspace := range workspaces {
		raw, marshalErr := json.Marshal(workspace)
		if marshalErr != nil {
			return marshalErr
		}
		value, parseErr := c.ParseWorkspace(raw)
		if parseErr != nil {
			return parseErr
		}
		if value.ProjectID != projectID || (value.BindingID != nil && *value.BindingID != "" && *value.BindingID != binding.ID) {
			return sshPromptError("WORKSPACE_HOST_MISMATCH", "Workspace does not belong to this Project host.")
		}
		values = append(values, *value)
	}
	ctx := context.Background()
	if _, err = s.conn.ExecContext(ctx, `SAVEPOINT workspace_sync`); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			if _, rollbackErr := s.conn.ExecContext(ctx, `ROLLBACK TO workspace_sync`); rollbackErr != nil {
				err = rollbackErr
				return
			}
			if _, releaseErr := s.conn.ExecContext(ctx, `RELEASE workspace_sync`); releaseErr != nil {
				err = releaseErr
			}
		}
	}()
	if _, err = s.conn.ExecContext(ctx, `UPDATE workspaces SET availability='unavailable' WHERE binding_id=?`, binding.ID); err != nil {
		return err
	}
	for _, value := range values {
		var display any
		if value.DisplayName != nil {
			display = *value.DisplayName
		}
		_, err = s.conn.ExecContext(ctx, `INSERT INTO workspaces(id,project_id,binding_id,path,branch,head,is_main_worktree,availability,display_name) VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(binding_id,path) DO UPDATE SET branch=excluded.branch,head=excluded.head,is_main_worktree=excluded.is_main_worktree,availability=excluded.availability`, value.ID, value.ProjectID, binding.ID, value.Path, value.Branch, value.Head, value.IsMainWorktree, value.Availability, display)
		if err != nil {
			return err
		}
	}
	_, err = s.conn.ExecContext(ctx, `RELEASE workspace_sync`)
	return err
}
