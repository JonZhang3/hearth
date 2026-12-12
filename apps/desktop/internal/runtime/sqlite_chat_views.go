package runtime

import (
	"context"
	"database/sql"
	"errors"
)

// A Chat's views hold its Tabs and layout. A Chat can have several: its own,
// and one for each Agent Thread opened from it, so a view is named by its own
// ID and belongs to its Chat through chat_id. A Worktree presents the view it
// opened last.
const chatViewsSchema = `
CREATE TABLE chat_views (
  view_id        TEXT PRIMARY KEY,
  chat_id        TEXT REFERENCES chats(id) ON DELETE CASCADE,
  worktree_id    TEXT NOT NULL REFERENCES worktrees(id) ON DELETE CASCADE,
  schema_version INTEGER NOT NULL,
  snapshot_json  TEXT NOT NULL,
  updated_at     TEXT NOT NULL,
  opened_at      TEXT
);
CREATE INDEX chat_views_worktree ON chat_views(worktree_id, opened_at DESC);
CREATE INDEX chat_views_chat ON chat_views(chat_id);

CREATE TABLE chat_view_threads (
  view_id   TEXT NOT NULL REFERENCES chat_views(view_id) ON DELETE CASCADE,
  thread_id TEXT NOT NULL,
  PRIMARY KEY (view_id, thread_id)
);
CREATE INDEX chat_view_threads_thread ON chat_view_threads(thread_id);
`

// chatOfView names the Chat a view belongs to: the Chat of the Thread it was
// opened for, or the agent Terminal session it shows. A Worktree's new-chat
// page and a remote Chat's view have none here.
const chatOfView = `COALESCE(
  (SELECT t.chat_id FROM chat_threads t WHERE t.thread_id = %[1]s),
  (SELECT c.id FROM chats c WHERE c.kind = 'terminal' AND 'terminal:' || c.id = %[1]s))`

// openedChatViewLocked names the view a Worktree opened last, or "" when it
// has opened none, which presents its new-chat page.
func (s *SQLiteStorage) openedChatViewLocked(ctx context.Context, worktree string) (string, error) {
	var view string
	err := s.conn.QueryRowContext(ctx, `SELECT view_id FROM chat_views WHERE worktree_id = ? AND opened_at IS NOT NULL
		ORDER BY opened_at DESC, view_id LIMIT 1`, worktree).Scan(&view)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return view, err
}

// openChatViewLocked records that a Worktree presents view. The caller writes
// the view in the same transaction, so a view that was never saved is opened
// too.
func (s *SQLiteStorage) openChatViewLocked(ctx context.Context, worktree, view, at string) error {
	_, err := s.conn.ExecContext(ctx, `UPDATE chat_views SET opened_at = ? WHERE view_id = ? AND worktree_id = ?`, at, view, worktree)
	return err
}

// TerminalViewWorktree names the Worktree of the saved view that holds a
// Terminal Tab, or "" when none does. A Terminal belongs to one view.
func (s *SQLiteStorage) TerminalViewWorktree(tabID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var worktree string
	err := s.conn.QueryRowContext(context.Background(), `SELECT v.worktree_id FROM chat_views v, json_each(v.snapshot_json, '$.tabs') t
		WHERE json_extract(t.value, '$.kind') = 'terminal' AND json_extract(t.value, '$.id') = ? LIMIT 1`, tabID).Scan(&worktree)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return worktree, err
}
