package runtime

import (
	"context"
	"database/sql"
	"errors"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// SaveChatViewSnapshots saves views, as tests that predate per-Chat views do.
// Each File Tab's draft goes to the Worktree's shared File Tabs, as the
// session store saves it.
func (s *SQLiteStorage) SaveChatViewSnapshots(sessions []*c.ChatView) error {
	files := []worktreeFileWrite{}
	for _, session := range sessions {
		for _, tab := range session.Tabs {
			if file, ok := tab.(*c.FileTab); ok {
				files = append(files, worktreeFileWrite{session.WorktreeID, file.ID, cloneFileTab(file)})
			}
		}
	}
	return s.SaveChatViews(sessions, nil, nil, files)
}

// GetChatView reads a Worktree's blank view, whose ID is the
// Worktree's, with its File Tabs' shared state, drafts included.
func (s *SQLiteStorage) GetChatView(id string) (*c.ChatView, error) {
	s.mu.Lock()
	var raw string
	err := s.conn.QueryRowContext(context.Background(), "SELECT snapshot_json FROM chat_views WHERE view_id = ?", id).Scan(&raw)
	s.mu.Unlock()
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	session, err := c.ParseChatView([]byte(raw))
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
func withSharedFiles(session *c.ChatView, files []*c.FileTab) {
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

// ListChatViewSnapshots lists every valid view.
func (s *SQLiteStorage) ListChatViewSnapshots() ([]*c.ChatView, error) {
	return s.ListAllChatViews()
}
