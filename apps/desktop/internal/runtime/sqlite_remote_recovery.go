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

// RetireRemoteWorktree ends a hidden remote checkout's identity before the
// host creates a new one at its path.
func (s *SQLiteStorage) RetireRemoteWorktree(bindingID, path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.conn.ExecContext(context.Background(), `UPDATE worktrees SET availability = 'removed' WHERE binding_id = ? AND path = ? AND availability = 'detached'`, bindingID, path)
	return err
}
