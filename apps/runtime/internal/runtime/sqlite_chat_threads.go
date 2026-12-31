package runtime

import (
	"context"
	"errors"
)

// A Thread runs in its Chat's Worktree, kept in chats.worktree_id: moving a Chat
// moves every Thread it holds. Only an Agent Thread can have a Worktree of its
// own, in chat_threads.worktree_id, and stays there. A stored Thread snapshot
// carries no worktreeId.
const (
	// chatThreadWorktreeID is the Worktree of the chat_threads row named by %[1]s.
	chatThreadWorktreeID = `COALESCE(%[1]s.worktree_id, (SELECT worktree_id FROM chats WHERE id = %[1]s.chat_id))`
	// chatThreadJSON reads the snapshot of the chat_threads row named by %[1]s
	// with its Worktree, as c.ChatThread presents it.
	chatThreadJSON = `json_set(%[1]s.snapshot_json, '$.worktreeId', ` + chatThreadWorktreeID + `)`
	// chatThreadInWorktree tests whether the chat_threads row named by %[1]s runs
	// in the Worktree bound to the next parameter. It suits rows found otherwise:
	// chatThreadsOfWorktree finds all of a Worktree.
	chatThreadInWorktree = chatThreadWorktreeID + ` = ?`
	// chatThreadsOfWorktree lists the IDs of the Threads in the Worktree bound to
	// the next parameter, by index.
	chatThreadsOfWorktree = `WITH here(id) AS (VALUES (?))
		SELECT t.thread_id FROM here JOIN chats ON chats.worktree_id = here.id JOIN chat_threads t ON t.chat_id = chats.id AND t.worktree_id IS NULL
		UNION ALL SELECT t.thread_id FROM here JOIN chat_threads t ON t.worktree_id = here.id`
	// storedChatThread drops the Worktree from a snapshot about to be stored.
	storedChatThread = `json_remove(?, '$.worktreeId')`
)

// chatRevisionSchema numbers Thread writes across the database. A snapshot
// carries its Thread's revision, so the Desktop keeps the newest one; the
// number never repeats, even for a Thread removed and later handed back.
const chatRevisionSchema = `
CREATE TABLE chat_revision (
  singleton_id INTEGER PRIMARY KEY CHECK (singleton_id = 1),
  value        INTEGER NOT NULL
);
`

// chatRevisionOf reads the revision of the Thread bound to its parameter, or
// 0 when there is no such Thread.
const chatRevisionOf = `SELECT COALESCE((SELECT revision FROM chat_threads WHERE thread_id = ?), 0)`

// advanceChatRevisionLocked gives thread the next revision, and at least floor.
func (s *SQLiteStorage) advanceChatRevisionLocked(ctx context.Context, thread string, floor int64) (int64, error) {
	var revision int64
	if err := s.conn.QueryRowContext(ctx, `UPDATE chat_revision SET value = MAX(value + 1, ?) RETURNING value`, floor).Scan(&revision); err != nil {
		return 0, err
	}
	result, err := s.conn.ExecContext(ctx, `UPDATE chat_threads SET revision = ? WHERE thread_id = ?`, revision, thread)
	if err != nil {
		return 0, err
	}
	if changed, _ := result.RowsAffected(); changed != 1 {
		return 0, errors.New("The Chat Thread is unavailable")
	}
	return revision, nil
}

// moveChatLocked moves the Chat holding thread, with every Thread that has no
// Worktree of its own, to worktree and that Worktree's Project.
func (s *SQLiteStorage) moveChatLocked(ctx context.Context, thread, worktree string) error {
	result, err := s.conn.ExecContext(ctx, `UPDATE chats SET worktree_id = w.id, project_id = w.project_id
		FROM worktrees w WHERE w.id = ?1 AND chats.id = (SELECT chat_id FROM chat_threads WHERE thread_id = ?2)`, worktree, thread)
	if err != nil {
		return err
	}
	if moved, _ := result.RowsAffected(); moved != 1 {
		return errors.New("The Chat or its Worktree is unavailable")
	}
	return nil
}
