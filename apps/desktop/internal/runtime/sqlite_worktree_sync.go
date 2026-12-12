package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// FindWorktreeByPath scopes identical paths by execution host. Nil means local,
// never whichever remote host happens to have a matching path.
func (s *SQLiteStorage) FindWorktreeByPath(path string, host *c.ExecutionHost) (*c.Worktree, error) {
	owner := c.ExecutionHost{Kind: "local"}
	if host != nil {
		owner = *host
	}
	if owner.Kind != "local" && (owner.Kind != "ssh" || owner.ConnectionProfileID == nil || *owner.ConnectionProfileID == "") {
		return nil, errors.New("invalid Worktree execution host")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var id string
	err := s.conn.QueryRowContext(context.Background(), `SELECT w.id FROM worktrees w JOIN project_host_bindings b ON b.id=w.binding_id WHERE w.path=? AND b.host_key=?`, path, executionHostKey(owner)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.getWorktreeLocked(id)
}

// SyncWorktrees reconciles exactly one binding in a transaction. Existing
// path identity and display names survive discovery; absent entries remain as
// unavailable records so their sessions and history retain durable ownership.
func (s *SQLiteStorage) SyncWorktrees(projectID string, worktrees []c.Worktree, bindingID *string) (err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.syncWorktreesLocked(projectID, worktrees, bindingID)
}
func (s *SQLiteStorage) syncWorktreesLocked(projectID string, worktrees []c.Worktree, bindingID *string) (err error) {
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
	values := make([]c.Worktree, 0, len(worktrees))
	for _, worktree := range worktrees {
		raw, marshalErr := json.Marshal(worktree)
		if marshalErr != nil {
			return marshalErr
		}
		value, parseErr := c.ParseWorktree(raw)
		if parseErr != nil {
			return parseErr
		}
		if value.ProjectID != projectID || (value.BindingID != nil && *value.BindingID != "" && *value.BindingID != binding.ID) {
			return sshPromptError("WORKTREE_HOST_MISMATCH", "Worktree does not belong to this Project host.")
		}
		values = append(values, *value)
	}
	ctx := context.Background()
	if _, err = s.conn.ExecContext(ctx, `SAVEPOINT worktree_sync`); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			if _, rollbackErr := s.conn.ExecContext(ctx, `ROLLBACK TO worktree_sync`); rollbackErr != nil {
				err = rollbackErr
				return
			}
			if _, releaseErr := s.conn.ExecContext(ctx, `RELEASE worktree_sync`); releaseErr != nil {
				err = releaseErr
			}
		}
	}()
	if _, err = s.conn.ExecContext(ctx, `UPDATE worktrees SET availability='unavailable' WHERE binding_id=? AND availability NOT IN ('removed','detached')`, binding.ID); err != nil {
		return err
	}
	for _, value := range values {
		// A remote host keeps Worktree identities stable, so reopening a
		// detached checkout revives its tombstone and the Chats that reference it.
		if _, err = s.conn.ExecContext(ctx, `UPDATE worktrees SET availability='unavailable' WHERE id=? AND binding_id=? AND path=? AND availability='removed'`, value.ID, binding.ID, value.Path); err != nil {
			return err
		}
		var display any
		if value.DisplayName != nil {
			display = *value.DisplayName
		}
		_, err = s.conn.ExecContext(ctx, `INSERT INTO worktrees(id,project_id,binding_id,path,branch,head,is_main_worktree,availability,display_name) VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(binding_id,path) WHERE availability!='removed' DO UPDATE SET branch=excluded.branch,head=excluded.head,is_main_worktree=excluded.is_main_worktree,availability=CASE worktrees.availability WHEN 'detached' THEN 'detached' ELSE excluded.availability END`, value.ID, value.ProjectID, binding.ID, value.Path, value.Branch, value.Head, value.IsMainWorktree, value.Availability, display)
		if err != nil {
			return err
		}
	}
	_, err = s.conn.ExecContext(ctx, `RELEASE worktree_sync`)
	return err
}
