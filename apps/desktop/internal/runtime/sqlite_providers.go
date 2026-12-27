package runtime

import (
	"context"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Provider instances and settings live in config.toml (ProviderSettingsStore).
// SQLiteStorage forwards to it so Runtime owners keep one storage handle.

func (s *SQLiteStorage) ProviderSettings() *ProviderSettingsStore { return s.providers }

func (s *SQLiteStorage) UpsertProvider(config c.ProviderInstanceConfig) error {
	return s.providers.UpsertInstance(config)
}

// ListProviders returns every configured instance, defaults included, sorted
// by instance ID.
func (s *SQLiteStorage) ListProviders() ([]c.ProviderInstanceConfig, error) {
	return s.providers.Instances(), nil
}

// deleteProvider removes a non-default instance after the Registry has stopped
// its work: first its configuration, so a conflicting edit of config.toml
// aborts before any data is lost, then its accounts and its cached probe.
// Model selections that named it are left as written; they resolve to the
// first available model while it is gone.
func (s *SQLiteStorage) deleteProvider(id string) (*c.ProviderConfigurationDeleteResult, error) {
	removed, err := s.providers.DeleteInstance(id)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	err = s.transaction(func() error {
		for _, statement := range []string{
			`DELETE FROM provider_codex_reset_attempts WHERE provider_instance_id=?`,
			`DELETE FROM provider_accounts WHERE provider_instance_id=?`,
			`DELETE FROM provider_account_rotation WHERE provider_instance_id=?`,
			`DELETE FROM project_provider_accounts WHERE provider_instance_id=?`,
			`DELETE FROM mcp_associations WHERE provider_instance_id=?`,
		} {
			if _, err := s.conn.ExecContext(context.Background(), statement, id); err != nil {
				return err
			}
		}
		return nil
	})
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	s.providerCache.Remove(id)
	settings := s.providers.Settings()
	return &c.ProviderConfigurationDeleteResult{Removed: removed, Settings: &settings}, nil
}
