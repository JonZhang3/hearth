package runtime

import (
	"context"
	"database/sql"
	"errors"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// worktreeAccountLocked is the account set for the Project a Worktree belongs
// to, nil for the Provider's own sign-in, and whether one is set. An SSH
// host's Worktrees never have one here: their work runs on the host, with the
// accounts it keeps.
func (s *SQLiteStorage) worktreeAccountLocked(instance, worktree string) (*string, bool, error) {
	var id sql.NullString
	err := s.conn.QueryRowContext(context.Background(), `SELECT p.account_id FROM project_provider_accounts p
		JOIN worktrees w ON w.project_id=p.project_id
		JOIN project_host_bindings b ON b.id=w.binding_id
		WHERE w.id=? AND b.host_key='local' AND p.provider_instance_id=?`, worktree, instance).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !id.Valid {
		return nil, true, nil
	}
	return &id.String, true, nil
}

// GetWorktreeAccount is worktreeAccountLocked for callers outside a transaction.
func (s *SQLiteStorage) GetWorktreeAccount(instance, worktree string) (*string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.worktreeAccountLocked(instance, worktree)
}

// ListProjectProviderAccounts returns the Projects that have an account of the
// instance set.
func (s *SQLiteStorage) ListProjectProviderAccounts(instance string) ([]c.ProviderAccountProject, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(context.Background(), `SELECT project_id,account_id FROM project_provider_accounts WHERE provider_instance_id=? ORDER BY project_id`, instance)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var result []c.ProviderAccountProject
	for rows.Next() {
		var entry c.ProviderAccountProject
		if err := rows.Scan(&entry.ProjectID, &entry.AccountID); err != nil {
			return nil, err
		}
		result = append(result, entry)
	}
	return result, rows.Err()
}

// SaveProjectProviderAccount stores the account new work of a Project starts
// on, or that the Project follows the instance's default. Chats without a
// Project always follow it.
func (s *SQLiteStorage) SaveProjectProviderAccount(input c.ProviderAccountProjectInput) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		ctx := context.Background()
		if input.FollowDefault {
			_, err := s.conn.ExecContext(ctx, `DELETE FROM project_provider_accounts WHERE project_id=? AND provider_instance_id=?`, input.ProjectID, input.ProviderInstanceID)
			return err
		}
		var known bool
		if err := s.conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM projects WHERE id=? AND id<>? AND removed_at IS NULL)`, input.ProjectID, c.StandaloneProjectID).Scan(&known); err != nil {
			return err
		}
		if !known {
			return &c.RuntimeError{Code: "PROJECT_NOT_FOUND", Message: "The logical Project does not exist."}
		}
		if input.AccountID != nil {
			account, err := s.providerAccountLocked(*input.AccountID)
			if err != nil {
				return err
			}
			if account == nil || account.Summary.ProviderInstanceID != input.ProviderInstanceID {
				return errors.New("Provider account does not exist.")
			}
		}
		_, err := s.conn.ExecContext(ctx, `INSERT INTO project_provider_accounts(project_id,provider_instance_id,account_id) VALUES(?,?,?)
			ON CONFLICT(project_id,provider_instance_id) DO UPDATE SET account_id=excluded.account_id`, input.ProjectID, input.ProviderInstanceID, input.AccountID)
		return err
	})
}

// setProject stores the account of a Project. Work that has started keeps the
// account it runs on.
func (r *ProviderAccountRuntime) setProject(input c.ProviderAccountProjectInput) (*c.ProviderAccountState, error) {
	value, err := r.queue.Run(input.ProviderInstanceID, func() (any, error) {
		config, err := r.accountConfig(input.ProviderInstanceID)
		if err != nil {
			return nil, err
		}
		if c.ProviderSharesLogin(config.Kind) {
			// Every Project runs on the one sign-in its CLI has.
			return nil, unsupportedAccounts()
		}
		if err := r.storage.SaveProjectProviderAccount(input); err != nil {
			return nil, err
		}
		return r.snapshots.Snapshot(config)
	})
	if err != nil {
		return nil, err
	}
	return value.(*c.ProviderAccountState), nil
}

// WorktreeAccount is the account new work in a Worktree starts on: the one set
// for its Project, otherwise the instance's default. An account that is being
// removed counts as not set.
func (o *ProviderAccountExecutions) WorktreeAccount(instance, worktree string) (*string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	account, set, err := o.storage.GetWorktreeAccount(instance, worktree)
	if err != nil {
		return nil, err
	}
	if set && (account == nil || !o.removing[*account]) {
		return account, nil
	}
	return o.active(instance)
}

// ResolveIn is Resolve for work in a Worktree: work that names no account
// starts on its Project's.
func (o *ProviderAccountExecutions) ResolveIn(worktree string, config c.ProviderInstanceConfig, requested **string) (*ProviderAccountExecution, error) {
	if requested == nil {
		account, err := o.WorktreeAccount(config.InstanceID, worktree)
		if err != nil {
			return nil, err
		}
		requested = &account
	}
	return o.Resolve(config, requested)
}
