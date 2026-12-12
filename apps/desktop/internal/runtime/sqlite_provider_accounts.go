package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// StoredProviderAccount retains the Runtime-owned path separately from the UI
// summary. Never serialize this storage record directly into an RPC response.
type StoredProviderAccount struct {
	Summary  c.ProviderManagedAccountSummary
	AuthPath string
}

func (s *SQLiteStorage) ListProviderAccounts(instanceID string) ([]StoredProviderAccount, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(context.Background(), `SELECT snapshot_json,auth_path FROM provider_accounts WHERE provider_instance_id=? ORDER BY updated_at DESC,account_id`, instanceID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := []StoredProviderAccount{}
	for rows.Next() {
		var raw, path string
		if err = rows.Scan(&raw, &path); err != nil {
			return nil, err
		}
		summary, err := c.ParseProviderManagedAccountSummary([]byte(raw))
		// Original list ignores malformed durable rows; single-account lookup fails.
		if err == nil {
			result = append(result, StoredProviderAccount{Summary: *summary, AuthPath: path})
		}
	}
	return result, rows.Err()
}
func (s *SQLiteStorage) GetProviderAccount(id string) (*StoredProviderAccount, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var raw, path string
	err := s.conn.QueryRowContext(context.Background(), `SELECT snapshot_json,auth_path FROM provider_accounts WHERE account_id=?`, id).Scan(&raw, &path)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	summary, err := c.ParseProviderManagedAccountSummary([]byte(raw))
	if err != nil {
		return nil, err
	}
	return &StoredProviderAccount{Summary: *summary, AuthPath: path}, nil
}
func (s *SQLiteStorage) SaveProviderAccount(account StoredProviderAccount) (*StoredProviderAccount, error) {
	raw, err := json.Marshal(account.Summary)
	if err != nil {
		return nil, err
	}
	summary, err := c.ParseProviderManagedAccountSummary(raw)
	if err != nil {
		return nil, err
	}
	// ECMAScript trim whitespace, including BOM and excluding NEL.
	if trimAccountText(account.AuthPath) == "" {
		return nil, errors.New("Provider account auth path is required.")
	}
	raw, err = json.Marshal(summary)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.conn.ExecContext(context.Background(), `INSERT INTO provider_accounts(account_id,provider_instance_id,provider_kind,snapshot_json,auth_path,created_at,updated_at) VALUES(?,?,?,?,?,?,?) ON CONFLICT(account_id) DO UPDATE SET provider_instance_id=excluded.provider_instance_id,provider_kind=excluded.provider_kind,snapshot_json=excluded.snapshot_json,auth_path=excluded.auth_path,updated_at=excluded.updated_at`, summary.AccountID, summary.ProviderInstanceID, summary.Provider, string(raw), account.AuthPath, summary.CreatedAt, summary.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &StoredProviderAccount{Summary: *summary, AuthPath: account.AuthPath}, nil
}

// GetProviderAccountSelection returns the instance's selected managed account;
// nil means the Provider's own sign-in.
func (s *SQLiteStorage) GetProviderAccountSelection(instanceID string) (*string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var id string
	err := s.conn.QueryRowContext(context.Background(), `SELECT account_id FROM provider_accounts WHERE provider_instance_id=? AND selected=1`, instanceID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// SaveProviderAccountSelection selects one of the instance's accounts, or none
// to use the Provider's own sign-in. The old selection is cleared first: the
// index allows one selected account per instance at every step.
func (s *SQLiteStorage) SaveProviderAccountSelection(instanceID string, accountID *string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		ctx := context.Background()
		if _, err := s.conn.ExecContext(ctx, `UPDATE provider_accounts SET selected=0 WHERE provider_instance_id=? AND selected=1`, instanceID); err != nil {
			return err
		}
		if accountID == nil {
			return nil
		}
		_, err := s.conn.ExecContext(ctx, `UPDATE provider_accounts SET selected=1 WHERE account_id=? AND provider_instance_id=?`, *accountID, instanceID)
		return err
	})
}

// DeleteProviderAccount clears reset attempts first; a selected account takes
// its selection with it. ProviderAccountService owns credential removal.
func (s *SQLiteStorage) DeleteProviderAccount(accountID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var count int64
	err := s.transaction(func() error {
		ctx := context.Background()
		if _, err := s.conn.ExecContext(ctx, `DELETE FROM provider_codex_reset_attempts WHERE provider_account_id=?`, accountID); err != nil {
			return err
		}
		result, err := s.conn.ExecContext(ctx, `DELETE FROM provider_accounts WHERE account_id=?`, accountID)
		if err != nil {
			return err
		}
		count, err = result.RowsAffected()
		return err
	})
	return count > 0, err
}
