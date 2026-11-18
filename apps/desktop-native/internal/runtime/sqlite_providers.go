package runtime

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"time"
)

// UpsertProvider replaces configuration only; cached catalogs are retained and
// gated by their fingerprint when read, matching the original storage boundary.
func (s *SQLiteStorage) UpsertProvider(config c.ProviderInstanceConfig) error {
	return s.writeProvider(config, false)
}

// InsertProviderIfMissing seeds defaults without overwriting any user choice.
func (s *SQLiteStorage) InsertProviderIfMissing(config c.ProviderInstanceConfig) error {
	return s.writeProvider(config, true)
}
func (s *SQLiteStorage) writeProvider(config c.ProviderInstanceConfig, onlyMissing bool) error {
	raw, err := json.Marshal(config)
	if err != nil {
		return err
	}
	value, err := c.ParseProviderInstanceConfig(raw)
	if err != nil {
		return err
	}
	raw, err = json.Marshal(value)
	if err != nil {
		return err
	}
	query := `INSERT INTO provider_instances(instance_id, kind, display_name, enabled, config_json, updated_at) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(instance_id) DO UPDATE SET kind=excluded.kind, display_name=excluded.display_name, enabled=excluded.enabled, config_json=excluded.config_json, updated_at=excluded.updated_at`
	if onlyMissing {
		query = `INSERT OR IGNORE INTO provider_instances(instance_id, kind, display_name, enabled, config_json, updated_at) VALUES (?, ?, ?, ?, ?, ?)`
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.conn.ExecContext(context.Background(), query, value.InstanceID, value.Kind, value.DisplayName, value.Enabled, string(raw), time.Now().UTC().Format("2006-01-02T15:04:05.000Z"))
	return err
}

// ListProviders retains instance-ID order and surfaces malformed configuration;
// unlike disposable model caches, authoritative user configs are not skipped.
func (s *SQLiteStorage) ListProviders() ([]c.ProviderInstanceConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(context.Background(), `SELECT config_json FROM provider_instances ORDER BY instance_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	configs := []c.ProviderInstanceConfig{}
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		config, err := c.ParseProviderInstanceConfig([]byte(raw))
		if err != nil {
			return nil, err
		}
		configs = append(configs, *config)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return configs, nil
}

// DeleteProvider is the storage operation only. The registry must first apply
// active-session/account cleanup and selection rules before deleting an instance.
func (s *SQLiteStorage) DeleteProvider(instanceID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	result, err := s.conn.ExecContext(context.Background(), `DELETE FROM provider_instances WHERE instance_id = ?`, instanceID)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	return changed > 0, err
}

func (s *SQLiteStorage) ensureNativeProviderDeletable(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ensureNativeProviderDeletableLocked(id)
}

func (s *SQLiteStorage) ensureNativeProviderDeletableLocked(id string) error {
	var ownsAccounts bool
	if err := s.conn.QueryRowContext(context.Background(), `SELECT EXISTS(SELECT 1 FROM provider_accounts WHERE provider_instance_id=? UNION ALL SELECT 1 FROM provider_account_selections WHERE provider_instance_id=? AND account_id IS NOT NULL)`, id, id).Scan(&ownsAccounts); err != nil {
		return err
	}
	if ownsAccounts {
		return sshPromptError("PROVIDER_ACCOUNT_NOT_READY", "This Provider still owns managed accounts.")
	}
	return nil
}

func (s *SQLiteStorage) deleteNativeProvider(id string, fallback *c.ModelSelection) (*c.ProviderConfigurationDeleteResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := &c.ProviderConfigurationDeleteResult{}
	err := s.transaction(func() error {
		if err := s.ensureNativeProviderDeletableLocked(id); err != nil {
			return err
		}
		settings, err := s.getProviderApplicationSettingsLocked()
		if err != nil {
			return err
		}
		dirty := false
		if settings.DefaultChatModel != nil && settings.DefaultChatModel.InstanceID == id {
			settings.DefaultChatModel, dirty = fallback, true
		}
		if settings.CommitMessageModel != nil && settings.CommitMessageModel.InstanceID == id {
			settings.CommitMessageModel, dirty = fallback, true
		}
		if dirty {
			settings, err = s.saveProviderApplicationSettingsLocked(*settings)
			if err != nil {
				return err
			}
		}
		result, err := s.conn.ExecContext(context.Background(), `DELETE FROM provider_instances WHERE instance_id=?`, id)
		if err != nil {
			return err
		}
		rows, err := result.RowsAffected()
		out.Settings, out.Removed = settings, rows != 0
		return err
	})
	return out, err
}
