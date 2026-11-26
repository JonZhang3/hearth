package runtime

import (
	"context"
	"database/sql"
	"errors"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// SaveWorktreeSessions saves views, as tests that predate per-Chat views do.
// Each File Tab's draft goes to the Worktree's shared File Tabs, as the
// session store saves it.
func (s *SQLiteStorage) SaveWorktreeSessions(sessions []*c.WorktreeSession) error {
	files := []worktreeFileWrite{}
	for _, session := range sessions {
		for _, tab := range session.Tabs {
			if file, ok := tab.(*c.FileTab); ok {
				files = append(files, worktreeFileWrite{session.WorktreeID, file.ID, cloneFileTab(file)})
			}
		}
	}
	return s.SaveWorktreeViews(sessions, nil, nil, files)
}

// GetWorktreeSession reads a Worktree's blank view, whose ID is the
// Worktree's, with its File Tabs' shared state, drafts included.
func (s *SQLiteStorage) GetWorktreeSession(id string) (*c.WorktreeSession, error) {
	s.mu.Lock()
	var raw string
	err := s.conn.QueryRowContext(context.Background(), "SELECT snapshot_json FROM worktree_views WHERE view_id = ?", id).Scan(&raw)
	s.mu.Unlock()
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	session, err := c.ParseWorktreeSession([]byte(raw))
	if err != nil {
		return nil, err
	}
	files, err := s.ListWorktreeFiles(session.WorktreeID)
	if err != nil {
		return nil, err
	}
	withSharedFiles(session, files)
	return session, nil
}

// withSharedFiles gives a stored view its File Tabs' shared state.
func withSharedFiles(session *c.WorktreeSession, files []*c.FileTab) {
	for i, tab := range session.Tabs {
		if file, ok := tab.(*c.FileTab); ok {
			for _, shared := range files {
				if shared.ID == file.ID {
					session.Tabs[i] = cloneFileTab(shared)
				}
			}
		}
	}
}

// ListWorktreeSessions lists every valid view.
func (s *SQLiteStorage) ListWorktreeSessions() ([]*c.WorktreeSession, error) {
	return s.ListAllWorktreeViews()
}
