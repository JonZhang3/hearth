package runtime

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

func chatNow() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func (s *SQLiteStorage) chatMessageLocked(id string) (*c.ChatMessage, error) {
	var raw string
	err := s.conn.QueryRowContext(context.Background(), `SELECT snapshot_json FROM chat_messages WHERE message_id=?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var message c.ChatMessage
	err = json.Unmarshal([]byte(raw), &message)
	return &message, err
}

// chatThreadWorktree returns an empty ID when the thread is absent locally.
func (s *SQLiteStorage) chatThreadWorktree(ctx context.Context, id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.chatThreadWorktreeLocked(ctx, id)
}

// chatThreadWorktreeLocked returns "" when no Thread has the identity.
func (s *SQLiteStorage) chatThreadWorktreeLocked(ctx context.Context, id string) (string, error) {
	var worktree string
	err := s.conn.QueryRowContext(ctx, `SELECT worktree_id FROM chat_threads WHERE thread_id=?`, id).Scan(&worktree)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return worktree, err
}

func (s *SQLiteStorage) chatThreadLocked(id string) (*c.ChatThread, error) {
	var raw string
	err := s.conn.QueryRowContext(context.Background(), `SELECT snapshot_json FROM chat_threads WHERE thread_id=?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, sshPromptError("CHAT_THREAD_NOT_FOUND", "The Chat is unavailable.")
	}
	if err != nil {
		return nil, err
	}
	var thread c.ChatThread
	if err = json.Unmarshal([]byte(raw), &thread); err != nil {
		return nil, err
	}
	rows, err := s.conn.QueryContext(context.Background(), `SELECT snapshot_json FROM chat_composer_submissions WHERE thread_id=? ORDER BY rowid`, id)
	if err != nil {
		return nil, err
	}
	values := []c.ChatComposerSubmission{}
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			break
		}
		var value c.ChatComposerSubmission
		if err = json.Unmarshal([]byte(raw), &value); err != nil {
			break
		}
		values = append(values, value)
	}
	if err == nil {
		err = rows.Err()
	}
	_ = rows.Close()
	if err != nil {
		return nil, err
	}
	if len(values) > 0 {
		thread.ComposerSubmissions = values
	}
	return &thread, nil
}

func (s *SQLiteStorage) writeChatThreadLocked(thread *c.ChatThread, event string) (int64, error) {
	for _, submission := range thread.ComposerSubmissions {
		raw, err := json.Marshal(submission)
		if err != nil {
			return 0, err
		}
		fingerprint := fmt.Sprintf("%x", sha256.Sum256(raw))
		result, err := s.conn.ExecContext(context.Background(), `INSERT INTO chat_composer_submissions(command_id,thread_id,message_id,fingerprint,snapshot_json) VALUES(?,?,?,?,?) ON CONFLICT(command_id) DO UPDATE SET snapshot_json=excluded.snapshot_json WHERE chat_composer_submissions.thread_id=excluded.thread_id AND chat_composer_submissions.message_id=excluded.message_id`, submission.CommandID, thread.ID, submission.MessageID, fingerprint, string(raw))
		if err != nil {
			return 0, err
		}
		if changed, _ := result.RowsAffected(); changed != 1 {
			return 0, errors.New("Composer submission ownership mismatch")
		}
	}
	stored := *thread
	stored.ComposerSubmissions = nil
	raw, err := json.Marshal(stored)
	if err != nil {
		return 0, err
	}
	_, err = s.conn.ExecContext(context.Background(), `UPDATE chat_threads SET snapshot_json=?,updated_at=? WHERE thread_id=? AND worktree_id=?`, string(raw), thread.UpdatedAt, thread.ID, thread.WorktreeID)
	if err != nil {
		return 0, err
	}
	result, err := s.conn.ExecContext(context.Background(), `INSERT INTO chat_events(event_id,thread_id,event_type,payload_json,created_at) VALUES(?,?,?,'{}',?)`, uuid.NewString(), thread.ID, event, thread.UpdatedAt)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

// CreateChatWithSession commits both identities together. A failed Tab write
// cannot leave an orphan conversation or replace an existing resource owner.
func (s *SQLiteStorage) CreateChatWithSession(thread c.ChatThread, session *c.WorktreeSession) error {
	return s.createChatWithSession(thread, session, nil)
}

func (s *SQLiteStorage) createChatWithSession(thread c.ChatThread, session *c.WorktreeSession, preserveHistory func() error) error {
	if session == nil || session.WorktreeID != thread.WorktreeID {
		return errors.New("Chat and Tab Worktree ownership mismatch")
	}
	raw, err := json.Marshal(session)
	if err != nil {
		return err
	}
	if _, err = c.ParseWorktreeSession(raw); err != nil {
		return err
	}
	if !slices.ContainsFunc(session.Tabs, func(tab c.WorktreeTab) bool {
		chat, ok := tab.(*c.ChatTab)
		return ok && chat.ThreadID == thread.ID && chat.WorktreeID == thread.WorktreeID
	}) {
		return errors.New("Chat Tab binding missing")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		threadRaw, err := json.Marshal(thread)
		if err != nil {
			return err
		}
		if _, err = s.conn.ExecContext(context.Background(), `INSERT INTO chat_threads(thread_id,worktree_id,snapshot_json,updated_at) VALUES(?,?,?,?)`, thread.ID, thread.WorktreeID, string(threadRaw), thread.UpdatedAt); err != nil {
			return err
		}
		if _, err = s.writeChatThreadLocked(&thread, "thread.created"); err != nil {
			return err
		}
		if err = s.writeWorktreeSessionLocked(context.Background(), session, session.UpdatedAt); err != nil {
			return err
		}
		if preserveHistory != nil {
			if err := preserveHistory(); err != nil {
				return err
			}
		}
		return s.pruneClosedEmptyChatThreads(session.WorktreeID)
	})
}

// LandingChat returns the Thread reserved as a Worktree's new-chat page, or
// "" when it has none.
func (s *SQLiteStorage) LandingChat(worktree string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var id string
	err := s.conn.QueryRowContext(context.Background(), `SELECT thread_id FROM chat_landing WHERE worktree_id=?`, worktree).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// CreateLandingChat persists an empty Chat without a Tab and makes it the
// Worktree's new-chat page, replacing a page that has since been used.
func (s *SQLiteStorage) CreateLandingChat(thread c.ChatThread) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		raw, err := json.Marshal(thread)
		if err != nil {
			return err
		}
		if _, err = s.conn.ExecContext(context.Background(), `INSERT INTO chat_threads(thread_id,worktree_id,snapshot_json,updated_at) VALUES(?,?,?,?)`, thread.ID, thread.WorktreeID, string(raw), thread.UpdatedAt); err != nil {
			return err
		}
		if _, err = s.writeChatThreadLocked(&thread, "thread.created"); err != nil {
			return err
		}
		_, err = s.conn.ExecContext(context.Background(), `INSERT INTO chat_landing(worktree_id,thread_id) VALUES(?,?) ON CONFLICT(worktree_id) DO UPDATE SET thread_id=excluded.thread_id`, thread.WorktreeID, thread.ID)
		return err
	})
}

// UpdateChatDraft uses the original compare-and-swap revision boundary. A stale
// window must never overwrite a newer draft, including interaction documents.
func (s *SQLiteStorage) UpdateChatDraft(input c.ChatDraftUpdateInput) (*c.ChatThread, error) {
	if input.ThreadID == "" || input.ExpectedDraftRevision < 0 {
		return nil, errors.New("invalid Chat draft input")
	}
	if len(input.Document) > 0 && !json.Valid(input.Document) {
		return nil, errors.New("invalid draft document")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var saved *c.ChatThread
	err := s.transaction(func() error {
		thread, err := s.chatThreadLocked(input.ThreadID)
		if err != nil {
			return err
		}
		if thread.DraftRevision != input.ExpectedDraftRevision {
			return sshPromptError("CHAT_DRAFT_REVISION_CONFLICT", "The draft changed before it could be saved.")
		}
		for _, id := range input.FailedComposerMessageIDs {
			if slices.Contains(thread.FailedComposerMessageIDs, id) {
				continue
			}
			var raw string
			if err = s.conn.QueryRowContext(context.Background(), `SELECT snapshot_json FROM chat_messages WHERE message_id=? AND thread_id=?`, id, thread.ID).Scan(&raw); err != nil {
				return sshPromptError("CHAT_MESSAGE_NOT_RESTORABLE", "Only failed startup messages from this Chat can be restored to the Composer.")
			}
			var message c.ChatMessage
			if err = json.Unmarshal([]byte(raw), &message); err != nil {
				return err
			}
			if message.Role != "user" || message.Source == "agent-notification" || message.Status != "failed" || message.TurnID != "" {
				return sshPromptError("CHAT_MESSAGE_NOT_RESTORABLE", "Only failed startup messages from this Chat can be restored to the Composer.")
			}
			thread.FailedComposerMessageIDs = append(thread.FailedComposerMessageIDs, id)
		}
		thread.Draft, thread.DraftDocument = input.Draft, slices.Clone(input.Document)
		thread.DraftRevision++
		thread.UpdatedAt = chatNow()
		_, err = s.writeChatThreadLocked(thread, "thread.draft-updated")
		saved = thread
		return err
	})
	return saved, err
}

// The Provider body already includes pasted blocks. Project only their count
// from the saved draft so the queue can describe them without duplicating text.
func (s *SQLiteStorage) projectChatQueuePastesLocked(id string, queue *c.ChatMessageQueue) error {
	rows, err := s.conn.QueryContext(context.Background(), `
		SELECT message_id, COALESCE(json_array_length(original_json, '$.composerDraft.document.pastedTexts'), 0)
		FROM chat_composer_submissions
		WHERE thread_id=? AND json_extract(snapshot_json, '$.status')='queued' AND json_valid(original_json)`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	counts := make(map[string]int)
	for rows.Next() {
		var messageID string
		var count int
		if err := rows.Scan(&messageID, &count); err != nil {
			return err
		}
		if count > 0 {
			counts[messageID] = count
		}
	}
	for i := range queue.Items {
		queue.Items[i].PastedTextCount = counts[queue.Items[i].MessageID]
	}
	return rows.Err()
}

// ReadChatSnapshot uses user-turn boundaries rather than slicing messages in
// the middle of a logical turn. Each page has a durable event watermark.
func (s *SQLiteStorage) ReadChatSnapshot(id string, turnLimit int, before *int64) (*c.ChatThreadSnapshot, error) {
	return s.readChatSnapshotPage(id, turnLimit, before, nil)
}

type chatActivityCursor struct {
	ordinal int64
	created string
	id      string
}

func parseChatActivityCursor(value string) (*chatActivityCursor, error) {
	if ordinal, err := strconv.ParseInt(value, 10, 64); err == nil && ordinal >= 0 {
		return &chatActivityCursor{ordinal: ordinal}, nil
	}
	var fields []json.RawMessage
	var cursor chatActivityCursor
	if json.Unmarshal([]byte(value), &fields) != nil || len(fields) != 3 ||
		json.Unmarshal(fields[0], &cursor.ordinal) != nil || cursor.ordinal < 0 ||
		json.Unmarshal(fields[1], &cursor.created) != nil || cursor.created == "" ||
		json.Unmarshal(fields[2], &cursor.id) != nil || cursor.id == "" {
		return nil, errors.New("invalid Chat activity cursor")
	}
	return &cursor, nil
}

func (s *SQLiteStorage) readChatSnapshotPage(id string, turnLimit int, before *int64, activity *chatActivityCursor) (*c.ChatThreadSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	thread, err := s.chatThreadLocked(id)
	if err != nil {
		return nil, err
	}
	if queue := thread.MessageQueue; queue != nil && len(queue.Items) != 0 {
		if err := s.projectChatQueuePastesLocked(id, queue); err != nil {
			return nil, err
		}
	}
	result := &c.ChatThreadSnapshot{Thread: *thread, Messages: []c.ChatMessage{}, Activities: []c.ChatActivity{}, Agents: []c.ChatAgent{}}
	if err = s.conn.QueryRowContext(context.Background(), `SELECT EXISTS(SELECT 1 FROM provider_history_imports WHERE thread_id=?)`, id).Scan(&result.ImportedHistory); err != nil {
		return nil, err
	}
	if thread.ArchivedAt == nil {
		result.Agents, err = s.chatAgentsLocked(id)
		if err != nil {
			return nil, err
		}
		if result.SideChats, err = s.chatSideChatsLocked(id); err != nil {
			return nil, err
		}
	}
	var planRequest c.ChatPlanRequest
	if json.Unmarshal(thread.PendingPlanRequest, &planRequest) == nil && planRequest.MessageID != "" {
		message, err := s.chatMessageLocked(planRequest.MessageID)
		if err != nil {
			return nil, err
		}
		if message != nil && message.ThreadID == thread.ID {
			result.ActivePlan = message
		}
	}
	result.Thread.ComposerSubmissions = slices.DeleteFunc(slices.Clone(thread.ComposerSubmissions), func(submission c.ChatComposerSubmission) bool {
		return submission.Status != "preparing" && submission.Status != "starting" && submission.Status != "queued" && submission.Recovery != "pending"
	})
	if err = s.conn.QueryRowContext(context.Background(), `SELECT COALESCE(MAX(sequence),0) FROM chat_events WHERE thread_id=?`, id).Scan(&result.SnapshotSequence); err != nil {
		return nil, err
	}
	turnLimit = max(1, min(100, turnLimit))
	upper := int64(9007199254740991)
	if before != nil {
		upper = *before
	}
	rows, err := s.conn.QueryContext(context.Background(), `SELECT CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER) FROM chat_messages WHERE thread_id=? AND json_extract(snapshot_json,'$.role')='user' AND COALESCE(json_extract(snapshot_json,'$.source'),'user')<>'agent-notification' AND CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER)<? ORDER BY CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER) DESC LIMIT ?`, id, upper, turnLimit)
	if err != nil {
		return nil, err
	}
	lower := int64(0)
	for rows.Next() {
		if err = rows.Scan(&lower); err != nil {
			_ = rows.Close()
			return nil, err
		}
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, err
	}
	var hasMore bool
	if err = s.conn.QueryRowContext(context.Background(), `SELECT EXISTS(SELECT 1 FROM chat_messages WHERE thread_id=? AND json_extract(snapshot_json,'$.role')='user' AND COALESCE(json_extract(snapshot_json,'$.source'),'user')<>'agent-notification' AND CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER)<?)`, id, lower).Scan(&hasMore); err != nil {
		return nil, err
	}
	result.Page = &c.ChatPage{HasMore: hasMore, ThreadSequence: result.SnapshotSequence}
	if hasMore {
		cursor := strconv.FormatInt(lower, 10)
		result.Page.BeforeCursor = &cursor
	}
	if before != nil {
		cursor := strconv.FormatInt(*before, 10)
		result.Page.ActivityPageBeforeCursor = &cursor
	}
	if err := s.readChatPageRows(result, lower, upper, activity, 40000); err != nil {
		return nil, err
	}
	// Pending requests are actionable independently of the transcript page.
	// Paging backward must not hide an approval or an unanswered question.
	pending, err := s.conn.QueryContext(context.Background(), `SELECT snapshot_json FROM chat_activities WHERE thread_id=? AND json_extract(snapshot_json,'$.status')='pending' AND json_extract(snapshot_json,'$.kind') IN ('approval','user-input') ORDER BY created_at,activity_id`, id)
	if err != nil {
		return nil, err
	}
	result.PendingInteractions = []c.ChatActivity{}
	for pending.Next() {
		var raw string
		var item c.ChatActivity
		if err = pending.Scan(&raw); err == nil {
			err = json.Unmarshal([]byte(raw), &item)
		}
		if err != nil {
			break
		}
		if len(item.Interaction) == 0 {
			item.Interaction = projectChatInteraction(item, "")
		}
		result.PendingInteractions = append(result.PendingInteractions, item)
	}
	if err == nil {
		err = pending.Err()
	}
	_ = pending.Close()
	if err != nil {
		return nil, err
	}
	result.Versions, err = s.readChatVersionsLocked(result.Thread)
	if err != nil {
		return nil, err
	}

	return result, nil
}

func (s *SQLiteStorage) readChatPageRows(result *c.ChatThreadSnapshot, lower, upper int64, activity *chatActivityCursor, activityLimit int) error {
	const ordinal = `CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER)`
	args := []any{result.Thread.ID, lower, upper}
	if err := queryChatPageRows(s.conn, `SELECT snapshot_json,created_at FROM chat_messages WHERE thread_id=? AND `+ordinal+`>=? AND `+ordinal+`<? ORDER BY `+ordinal+`,created_at,message_id LIMIT 20000`, args, func(raw, _ string) error {
		var message c.ChatMessage
		if err := json.Unmarshal([]byte(raw), &message); err != nil {
			return err
		}
		result.Messages = append(result.Messages, message)
		return nil
	}); err != nil {
		return err
	}
	query := `SELECT snapshot_json,created_at FROM chat_activities WHERE thread_id=? AND ` + ordinal + `>=? AND ` + ordinal + `<?`
	if activity != nil {
		if activity.id == "" {
			query += ` AND ` + ordinal + `<?`
			args = append(args, activity.ordinal)
		} else {
			query += ` AND (` + ordinal + `,created_at,activity_id)<(?,?,?)`
			args = append(args, activity.ordinal, activity.created, activity.id)
		}
	}
	query += ` ORDER BY ` + ordinal + ` DESC,created_at DESC,activity_id DESC LIMIT ?`
	args = append(args, activityLimit+1)
	var lastCreated string
	err := queryChatPageRows(s.conn, query, args, func(raw, created string) error {
		if len(result.Activities) == activityLimit {
			last := result.Activities[activityLimit-1]
			raw, err := json.Marshal([]any{last.Ordinal, lastCreated, last.ID})
			cursor := string(raw)
			result.Page.BeforeActivityCursor = &cursor
			return err
		}
		var item c.ChatActivity
		if err := json.Unmarshal([]byte(raw), &item); err != nil {
			return err
		}
		result.Activities = append(result.Activities, item)
		lastCreated = created
		return nil
	})
	slices.Reverse(result.Activities)
	return err
}

func queryChatPageRows(conn *sql.Conn, query string, args []any, accept func(raw, created string) error) error {
	rows, err := conn.QueryContext(context.Background(), query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var raw, created string
		if err := rows.Scan(&raw, &created); err != nil {
			return err
		}
		if err := accept(raw, created); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *SQLiteStorage) ListChatThreads(worktreeID string) ([]c.ChatThread, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(context.Background(), `SELECT snapshot_json FROM chat_threads WHERE worktree_id=? ORDER BY updated_at DESC,thread_id`, worktreeID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	values := []c.ChatThread{}
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		var value c.ChatThread
		if err = json.Unmarshal([]byte(raw), &value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}
