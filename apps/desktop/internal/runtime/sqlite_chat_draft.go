package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// The new-chat page is one unsent Chat, the draft, that belongs to no
// Project's list. It runs where its Composer's Project and Worktree pickers
// point, which may change until its first message is sent.
const chatDraftSchema = `
CREATE TABLE chat_draft (
  singleton_id INTEGER PRIMARY KEY CHECK (singleton_id = 1),
  thread_id    TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE
);
`

// DraftChat returns the draft's Thread, or "" when there is none.
func (s *SQLiteStorage) DraftChat() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.draftChatLocked(context.Background())
}

func (s *SQLiteStorage) draftChatLocked(ctx context.Context) (string, error) {
	var id string
	err := s.conn.QueryRowContext(ctx, `SELECT thread_id FROM chat_draft WHERE singleton_id = 1`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// startedAsDraft reports whether the new-chat page holds or last held this
// Chat. Handing the draft to its SSH host deletes the desktop's copy, but the
// page still becomes that Chat's view.
func (s *SQLiteStorage) startedAsDraft(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	draft, err := s.draftChatLocked(context.Background())
	return err == nil && id != "" && (draft == id || s.handedDraft == id), err
}

// CreateDraftChat persists an empty Chat without a Tab and makes it the
// draft, replacing one that has since been sent.
func (s *SQLiteStorage) CreateDraftChat(thread c.ChatThread) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.transaction(func() error {
		ctx := context.Background()
		raw, err := json.Marshal(thread)
		if err != nil {
			return err
		}
		if err = s.insertChatThreadLocked(ctx, &thread, string(raw), thread.UpdatedAt); err != nil {
			return err
		}
		if _, err = s.writeChatThreadLocked(&thread); err != nil {
			return err
		}
		_, err = s.conn.ExecContext(ctx, `INSERT INTO chat_draft(singleton_id, thread_id) VALUES(1, ?)
			ON CONFLICT(singleton_id) DO UPDATE SET thread_id = excluded.thread_id`, thread.ID)
		return err
	})
	if err == nil {
		s.handedDraft = ""
	}
	return err
}
