package runtime

import (
	"context"
	"encoding/json"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func (s *SQLiteStorage) ListSSHForwards() ([]c.SSHPortForward, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(context.Background(), `SELECT config_json FROM ssh_forwards ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var forwards []c.SSHPortForward
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var forward c.SSHPortForward
		if err := json.Unmarshal([]byte(raw), &forward); err != nil {
			return nil, err
		}
		forwards = append(forwards, forward)
	}
	return forwards, rows.Err()
}

func (s *SQLiteStorage) SaveSSHForward(value c.SSHPortForward) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.conn.ExecContext(context.Background(), `INSERT INTO ssh_forwards(id,config_json) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET config_json=excluded.config_json`, value.ID, string(raw))
	return err
}

func (s *SQLiteStorage) DeleteSSHForward(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.conn.ExecContext(context.Background(), `DELETE FROM ssh_forwards WHERE id = ?`, id)
	return err
}
