package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

func (s *SQLiteStorage) ListSSHTargets() ([]c.SSHTarget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(context.Background(), `SELECT config_json FROM ssh_targets ORDER BY updated_at DESC, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := []c.SSHTarget{}
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		value, err := c.ParseSSHTarget([]byte(raw))
		if err != nil {
			return nil, err
		}
		result = append(result, *value)
	}
	return result, rows.Err()
}
func (s *SQLiteStorage) GetSSHTarget(id string) (*c.SSHTarget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var raw string
	err := s.conn.QueryRowContext(context.Background(), `SELECT config_json FROM ssh_targets WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return c.ParseSSHTarget([]byte(raw))
}
func (s *SQLiteStorage) SaveSSHTarget(target c.SSHTarget) (*c.SSHTarget, error) {
	raw, err := json.Marshal(target)
	if err != nil {
		return nil, err
	}
	value, err := c.ParseSSHTarget(raw)
	if err != nil {
		return nil, err
	}
	raw, err = json.Marshal(value)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.conn.ExecContext(context.Background(), `INSERT INTO ssh_targets(id,source,config_json,updated_at) VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET source=excluded.source, config_json=excluded.config_json, updated_at=excluded.updated_at`, value.ID, value.Source, string(raw), value.UpdatedAt)
	return value, err
}
func (s *SQLiteStorage) HasSSHProjectBindings(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found int
	err := s.conn.QueryRowContext(context.Background(), `SELECT 1 FROM project_host_bindings WHERE ssh_target_id = ? LIMIT 1`, id).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
func (s *SQLiteStorage) DeleteSSHTarget(id string) (bool, error) {
	if id == "" {
		return false, errors.New("SSH connection profile is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	result, err := s.conn.ExecContext(context.Background(), `DELETE FROM ssh_targets WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count > 0, err
}
