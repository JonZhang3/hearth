package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// GetProviderModelCatalog ignores malformed persisted cache content, while
// database read failures remain errors rather than silently appearing absent.
func (s *SQLiteStorage) GetProviderModelCatalog(id string) (*c.ProviderModelCatalog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var kind, fingerprint, models, discovered string
	err := s.conn.QueryRowContext(context.Background(), `SELECT kind, config_fingerprint, models_json, discovered_at FROM provider_model_catalogs WHERE instance_id = ?`, id).Scan(&kind, &fingerprint, &models, &discovered)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(map[string]any{"instanceId": id, "kind": kind, "configFingerprint": fingerprint, "models": json.RawMessage(models), "discoveredAt": discovered})
	if err != nil {
		return nil, nil
	}
	value, err := c.ParseProviderModelCatalog(raw)
	if err != nil {
		return nil, nil
	}
	return value, nil
}
func (s *SQLiteStorage) SaveProviderModelCatalog(catalog c.ProviderModelCatalog) (*c.ProviderModelCatalog, error) {
	raw, err := json.Marshal(catalog)
	if err != nil {
		return nil, err
	}
	value, err := c.ParseProviderModelCatalog(raw)
	if err != nil {
		return nil, err
	}
	models, err := json.Marshal(value.Models)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.conn.ExecContext(context.Background(), `INSERT INTO provider_model_catalogs(instance_id, kind, config_fingerprint, models_json, discovered_at) VALUES (?, ?, ?, ?, ?) ON CONFLICT(instance_id) DO UPDATE SET kind=excluded.kind, config_fingerprint=excluded.config_fingerprint, models_json=excluded.models_json, discovered_at=excluded.discovered_at`, value.InstanceID, value.Kind, value.ConfigFingerprint, string(models), value.DiscoveredAt)
	if err != nil {
		return nil, err
	}
	return value, nil
}
func (s *SQLiteStorage) GetProviderSnapshotCache(id string) (*c.ProviderSnapshotCache, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var kind, fingerprint, snapshot, checked string
	err := s.conn.QueryRowContext(context.Background(), `SELECT kind, config_fingerprint, snapshot_json, checked_at FROM provider_snapshot_cache WHERE instance_id = ?`, id).Scan(&kind, &fingerprint, &snapshot, &checked)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(map[string]any{"instanceId": id, "kind": kind, "configFingerprint": fingerprint, "snapshot": json.RawMessage(snapshot), "checkedAt": checked})
	if err != nil {
		return nil, nil
	}
	value, err := c.ParseProviderSnapshotCache(raw)
	if err != nil {
		return nil, nil
	}
	return value, nil
}
func (s *SQLiteStorage) SaveProviderSnapshotCache(cache c.ProviderSnapshotCache) (*c.ProviderSnapshotCache, error) {
	raw, err := json.Marshal(cache)
	if err != nil {
		return nil, err
	}
	value, err := c.ParseProviderSnapshotCache(raw)
	if err != nil {
		return nil, err
	}
	snapshot, err := json.Marshal(value.Snapshot)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.conn.ExecContext(context.Background(), `INSERT INTO provider_snapshot_cache(instance_id, kind, config_fingerprint, snapshot_json, checked_at) VALUES (?, ?, ?, ?, ?) ON CONFLICT(instance_id) DO UPDATE SET kind=excluded.kind, config_fingerprint=excluded.config_fingerprint, snapshot_json=excluded.snapshot_json, checked_at=excluded.checked_at`, value.InstanceID, value.Kind, value.ConfigFingerprint, string(snapshot), value.CheckedAt)
	if err != nil {
		return nil, err
	}
	return value, nil
}
