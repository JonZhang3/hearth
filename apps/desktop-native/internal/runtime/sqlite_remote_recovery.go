package runtime

import (
	"context"
	"database/sql"
	"errors"
)

// GetRemoteEventCursor returns the last observed event for this SSH profile.
// A missing cursor starts replay at zero; database failures must not look absent.
func (s *SQLiteStorage) GetRemoteEventCursor(hostID string) (*RemoteEventCursor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cursor := &RemoteEventCursor{}
	err := s.conn.QueryRowContext(context.Background(), `SELECT incarnation, sequence FROM remote_event_cursors WHERE host_id = ?`, hostID).Scan(&cursor.Incarnation, &cursor.Sequence)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return cursor, nil
}

// SaveRemoteEventCursor deliberately replaces both fields. A restarted relay
// may have a lower sequence; MAX(sequence) would skip its new incarnation.
func (s *SQLiteStorage) SaveRemoteEventCursor(hostID, incarnation string, sequence uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.conn.ExecContext(context.Background(), `INSERT INTO remote_event_cursors(host_id, incarnation, sequence) VALUES (?, ?, ?) ON CONFLICT(host_id) DO UPDATE SET incarnation=excluded.incarnation, sequence=excluded.sequence`, hostID, incarnation, sequence)
	return err
}

// DetachRemoteWorkspace remembers an explicit user hide across host resyncs.
// Paths are remote identifiers; do not clean them with local filesystem rules.
func (s *SQLiteStorage) DetachRemoteWorkspace(bindingID, path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.conn.ExecContext(context.Background(), `INSERT OR IGNORE INTO detached_remote_workspaces(binding_id, path) VALUES (?, ?)`, bindingID, path)
	return err
}
func (s *SQLiteStorage) RestoreRemoteWorkspace(bindingID, path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.conn.ExecContext(context.Background(), `DELETE FROM detached_remote_workspaces WHERE binding_id = ? AND path = ?`, bindingID, path)
	return err
}
func (s *SQLiteStorage) IsRemoteWorkspaceDetached(bindingID, path string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found int
	err := s.conn.QueryRowContext(context.Background(), `SELECT 1 FROM detached_remote_workspaces WHERE binding_id = ? AND path = ?`, bindingID, path).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
