package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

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
	return s.providerAccountLocked(id)
}
func (s *SQLiteStorage) providerAccountLocked(id string) (*StoredProviderAccount, error) {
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

// adoptSystemSignIn makes account what no account stood for on this host until
// now: the Chats and Terminals of the instance that name none move to it, and
// it becomes the default if there is none.
func (s *SQLiteStorage) adoptSystemSignIn(instance, account string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		// Work of an SSH host signs in there, with that host's accounts.
		const remote = `SELECT w.id FROM worktrees w JOIN project_host_bindings b ON b.id=w.binding_id WHERE b.host_key<>'local'`
		// A Chat that has not started and names no account takes the default
		// when it does; null is the choice of none.
		const chats = `SELECT t.thread_id FROM chat_threads t JOIN chats ON chats.id=t.chat_id
			WHERE json_extract(t.snapshot_json,'$.providerInstanceId')=?2 AND json_extract(t.snapshot_json,'$.providerAccountId') IS NULL
			AND (json_type(t.snapshot_json,'$.providerAccountId')='null' OR json_extract(t.snapshot_json,'$.messageCount')>0 OR json_extract(t.snapshot_json,'$.configurationLocked'))
			AND chats.worktree_id NOT IN (` + remote + `)`
		for _, statement := range []string{
			`UPDATE provider_sessions SET snapshot_json=json_set(snapshot_json,'$.providerAccountId',?1)
				WHERE json_extract(snapshot_json,'$.providerAccountId') IS NULL AND json_extract(snapshot_json,'$.providerInstanceId')=?2 AND thread_id IN (` + chats + `)`,
			// So did the sessions a Chat left for another Provider.
			`UPDATE chat_past_sessions SET snapshot_json=json_set(snapshot_json,'$.providerAccountId',?1)
				WHERE json_extract(snapshot_json,'$.providerAccountId') IS NULL AND json_extract(snapshot_json,'$.providerInstanceId')=?2
				AND thread_id NOT IN (SELECT t.thread_id FROM chat_threads t JOIN chats ON chats.id=t.chat_id WHERE chats.worktree_id IN (` + remote + `))`,
			// The Turn a Chat last ran signed in as the same account.
			`UPDATE chat_threads SET snapshot_json=json_set(snapshot_json,'$.turnConfiguration.providerAccountId',?1)
				WHERE json_type(snapshot_json,'$.turnConfiguration')='object' AND json_extract(snapshot_json,'$.turnConfiguration.providerAccountId') IS NULL AND thread_id IN (` + chats + `)`,
			`UPDATE chat_threads SET snapshot_json=json_set(snapshot_json,'$.providerAccountId',?1) WHERE thread_id IN (` + chats + `)`,
			`UPDATE terminal_agent_recovery SET metadata_json=json_set(metadata_json,'$.providerAccountId',?1)
				WHERE json_extract(metadata_json,'$.providerInstanceId')=?2 AND json_extract(metadata_json,'$.providerAccountId') IS NULL
				AND worktree_id NOT IN (` + remote + `)`,
			`UPDATE provider_accounts SET selected=1 WHERE account_id=?1 AND provider_instance_id=?2
				AND NOT EXISTS (SELECT 1 FROM provider_accounts WHERE provider_instance_id=?2 AND selected=1)`,
		} {
			if _, err := s.conn.ExecContext(context.Background(), statement, account, instance); err != nil {
				return err
			}
		}
		return nil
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
		if _, err := s.conn.ExecContext(ctx, `DELETE FROM provider_account_rotation WHERE account_key=?`, accountID); err != nil {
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

// providerAccountRotationRow is an account's stored place in the rotation;
// an empty key is the Provider's own sign-in.
type providerAccountRotationRow struct {
	key           string
	position      int
	paused        bool
	cooldownUntil *string
}

// ListProviderAccountRotation returns the stored rotation in its order.
func (s *SQLiteStorage) ListProviderAccountRotation(instanceID string) ([]providerAccountRotationRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(context.Background(), `SELECT account_key,position,paused,cooldown_until FROM provider_account_rotation WHERE provider_instance_id=? ORDER BY position,account_key`, instanceID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var result []providerAccountRotationRow
	for rows.Next() {
		var row providerAccountRotationRow
		var paused int
		var until sql.NullString
		if err := rows.Scan(&row.key, &row.position, &paused, &until); err != nil {
			return nil, err
		}
		row.paused = paused == 1
		if until.Valid {
			row.cooldownUntil = &until.String
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

// SaveProviderAccountArrangement stores the order and pauses of an
// instance's accounts. Cooldowns stay: rearranging does not reset a limit.
func (s *SQLiteStorage) SaveProviderAccountArrangement(instanceID string, entries []c.ProviderAccountArrangement) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		ctx := context.Background()
		keys := make([]any, 0, len(entries)+1)
		keys = append(keys, instanceID)
		for i, entry := range entries {
			key := ""
			if entry.AccountID != nil {
				key = *entry.AccountID
			}
			keys = append(keys, key)
			paused := 0
			if entry.Paused {
				paused = 1
			}
			if _, err := s.conn.ExecContext(ctx, `INSERT INTO provider_account_rotation(provider_instance_id,account_key,position,paused) VALUES(?,?,?,?) ON CONFLICT(provider_instance_id,account_key) DO UPDATE SET position=excluded.position,paused=excluded.paused`, instanceID, key, i, paused); err != nil {
				return err
			}
		}
		_, err := s.conn.ExecContext(ctx, `DELETE FROM provider_account_rotation WHERE provider_instance_id=? AND account_key NOT IN (`+sqlPlaceholders(len(keys)-1)+`)`, keys...)
		return err
	})
}

// SaveProviderAccountCooldown records when an account can be used again; nil
// clears it. An account without a place in the rotation goes last.
func (s *SQLiteStorage) SaveProviderAccountCooldown(instanceID, key string, until *string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var value any
	if until != nil {
		value = *until
	}
	_, err := s.conn.ExecContext(context.Background(), `INSERT INTO provider_account_rotation(provider_instance_id,account_key,position,cooldown_until) VALUES(?,?,(SELECT COALESCE(MAX(position),-1)+1 FROM provider_account_rotation WHERE provider_instance_id=?),?) ON CONFLICT(provider_instance_id,account_key) DO UPDATE SET cooldown_until=excluded.cooldown_until`, instanceID, key, instanceID, value)
	return err
}

// DeleteProviderAccountRotation forgets an instance's rotation.
func (s *SQLiteStorage) DeleteProviderAccountRotation(instanceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.conn.ExecContext(context.Background(), `DELETE FROM provider_account_rotation WHERE provider_instance_id=?`, instanceID)
	return err
}

// sqlPlaceholders returns n comma-separated parameters.
func sqlPlaceholders(n int) string {
	if n == 0 {
		return "NULL"
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}
