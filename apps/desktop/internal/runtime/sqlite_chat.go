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
	"strings"
	"time"
	"unicode/utf8"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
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
	err := s.conn.QueryRowContext(ctx, `SELECT chat.worktree_id FROM chat_threads t JOIN chats chat ON chat.id=t.chat_id WHERE t.thread_id=?`, id).Scan(&worktree)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return worktree, err
}

func (s *SQLiteStorage) chatThreadLocked(id string) (*c.ChatThread, error) {
	var raw string
	err := s.conn.QueryRowContext(context.Background(), `SELECT `+chatSQL(chatThreadJSON, "t")+` FROM chat_threads t WHERE t.thread_id=?`, id).Scan(&raw)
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

func (s *SQLiteStorage) writeChatThreadLocked(thread *c.ChatThread) (int64, error) {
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
	_, err = s.conn.ExecContext(context.Background(), `UPDATE chat_threads SET snapshot_json=`+storedChatThread+`,updated_at=? WHERE thread_id=? AND `+chatSQL(chatThreadInWorktree, "chat_threads"), string(raw), thread.UpdatedAt, thread.ID, thread.WorktreeID)
	if err != nil {
		return 0, err
	}
	return s.advanceChatRevisionLocked(context.Background(), thread.ID, 0)
}

// CreateChatWithSession commits both identities together. A failed Tab write
// cannot leave an orphan conversation or replace an existing resource owner.
func (s *SQLiteStorage) CreateChatWithSession(thread c.ChatThread, session *c.ChatView) error {
	return s.createChatWithSession(thread, session, nil)
}

func (s *SQLiteStorage) createChatWithSession(thread c.ChatThread, session *c.ChatView, preserveHistory func() error) error {
	if session == nil || session.WorktreeID != thread.WorktreeID {
		return errors.New("Chat and Tab Worktree ownership mismatch")
	}
	raw, err := json.Marshal(session)
	if err != nil {
		return err
	}
	if _, err = c.ParseChatView(raw); err != nil {
		return err
	}
	if !slices.ContainsFunc(session.Tabs, func(tab c.ViewTab) bool {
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
		if err = s.insertChatThreadLocked(context.Background(), &thread, string(threadRaw), thread.UpdatedAt); err != nil {
			return err
		}
		if _, err = s.writeChatThreadLocked(&thread); err != nil {
			return err
		}
		if err = s.writeChatViewLocked(context.Background(), session, session.UpdatedAt); err != nil {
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
		_, err = s.writeChatThreadLocked(thread)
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
	defer func() { _ = rows.Close() }()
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
	return s.readChatHistory(c.ChatHistoryRead{ThreadID: id, TurnLimit: turnLimit}, before, activity, "", false)
}

const (
	chatHistoryOrdinal = `CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER)`
	chatHistoryPrompt  = `thread_id=? AND json_extract(snapshot_json,'$.role')='user' AND COALESCE(json_extract(snapshot_json,'$.source'),'user')<>'agent-notification'`
	chatHistoryEnd     = int64(9007199254740991)
)

// A presented page is only for the Desktop: it leaves out large finished tool
// outputs (see omitChatToolOutput), so it must never be written back.
func (s *SQLiteStorage) readChatHistory(input c.ChatHistoryRead, before *int64, activity *chatActivityCursor, target string, presented bool) (*c.ChatThreadSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := input.ThreadID
	thread, err := s.chatThreadLocked(id)
	if err != nil {
		return nil, err
	}
	if input.WorktreeID != "" && thread.WorktreeID != input.WorktreeID {
		return nil, sshPromptError("WORKTREE_HOST_MISMATCH", "The selected Worktree does not own this Chat.")
	}
	if input.QuestionsOnly {
		index, err := s.readChatQuestionsLocked(thread, input.QuestionsAfter)
		if err != nil {
			return nil, err
		}
		// The relay validates ownership and archive status using this identity.
		return &c.ChatThreadSnapshot{Thread: c.ChatThread{
			ID: id, WorktreeID: thread.WorktreeID, ArchivedAt: thread.ArchivedAt,
		}, Questions: index}, nil
	}
	if input.ActivityID != "" {
		var raw string
		err := s.conn.QueryRowContext(context.Background(), `SELECT snapshot_json FROM chat_activities WHERE thread_id=? AND activity_id=?`, id, input.ActivityID).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sshPromptError("CHAT_ACTIVITY_NOT_FOUND", "This tool call is no longer in the Chat.")
		}
		if err != nil {
			return nil, err
		}
		item, err := decodeChatPageActivity(raw)
		if err != nil {
			return nil, err
		}
		return &c.ChatThreadSnapshot{Thread: c.ChatThread{
			ID: id, WorktreeID: thread.WorktreeID, ArchivedAt: thread.ArchivedAt,
		}, Activities: []c.ChatActivity{item}}, nil
	}
	if input.PastedTextID != "" {
		result := &c.ChatThreadSnapshot{Thread: c.ChatThread{
			ID: id, WorktreeID: thread.WorktreeID, ArchivedAt: thread.ArchivedAt,
		}, Messages: []c.ChatMessage{}}
		var raw string
		err := s.conn.QueryRowContext(context.Background(), `SELECT m.snapshot_json FROM chat_messages AS m, json_each(m.snapshot_json,'$.document.pastedRanges') AS p
			WHERE m.thread_id=? AND json_extract(p.value,'$.id')=? ORDER BY CAST(json_extract(m.snapshot_json,'$.ordinal') AS INTEGER) DESC LIMIT 1`, id, input.PastedTextID).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			return result, nil
		}
		var message c.ChatMessage
		if err == nil {
			err = json.Unmarshal([]byte(raw), &message)
		}
		if err != nil {
			return nil, err
		}
		result.Messages = append(result.Messages, message)
		return result, nil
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
	if err = s.conn.QueryRowContext(context.Background(), chatRevisionOf, id).Scan(&result.SnapshotSequence); err != nil {
		return nil, err
	}
	turnLimit := max(1, min(100, input.TurnLimit))
	upper := chatHistoryEnd
	if before != nil {
		upper = *before
	}
	lower := int64(0)
	next := ""
	if target != "" {
		lower, upper, next, err = s.chatQuestionWindowLocked(thread, target, turnLimit, input.FromMessageID != "")
	} else {
		err = s.conn.QueryRowContext(context.Background(), `SELECT COALESCE(MIN(ordinal),0) FROM (
			SELECT `+chatHistoryOrdinal+` AS ordinal FROM chat_messages WHERE `+chatHistoryPrompt+` AND `+chatHistoryOrdinal+`<?
			ORDER BY ordinal DESC LIMIT ?)`, id, upper, turnLimit).Scan(&lower)
	}
	if err != nil {
		return nil, err
	}
	var hasMore bool
	if err = s.conn.QueryRowContext(context.Background(), `SELECT EXISTS(SELECT 1 FROM chat_messages WHERE thread_id=? AND json_extract(snapshot_json,'$.role')='user' AND COALESCE(json_extract(snapshot_json,'$.source'),'user')<>'agent-notification' AND CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER)<?)`, id, lower).Scan(&hasMore); err != nil {
		return nil, err
	}
	if !hasMore {
		lower = 0 // An imported Chat can open with a reply or a notice.
	}
	result.Page = &c.ChatPage{HasMore: hasMore, ThreadSequence: result.SnapshotSequence, TargetMessageID: target, NextMessageID: next}
	if hasMore {
		cursor := strconv.FormatInt(lower, 10)
		result.Page.BeforeCursor = &cursor
	}
	if before != nil {
		cursor := strconv.FormatInt(*before, 10)
		result.Page.ActivityPageBeforeCursor = &cursor
	} else if target != "" && upper != chatHistoryEnd {
		cursor := strconv.FormatInt(upper, 10)
		result.Page.ActivityPageBeforeCursor = &cursor
	}
	if err := s.readChatPageRows(result, lower, upper, activity, 40000, presented); err != nil {
		return nil, err
	}
	// Pending requests are actionable independently of the transcript page.
	// Paging backward must not hide an approval or an unanswered question.
	if result.PendingInteractions, err = s.pendingInteractionsLocked(id); err != nil {
		return nil, err
	}
	return result, nil
}

// pendingInteractionsLocked returns what a Chat waits for the user to approve or
// answer, oldest first.
func (s *SQLiteStorage) pendingInteractionsLocked(id string) ([]c.ChatActivity, error) {
	rows, err := s.conn.QueryContext(context.Background(), `SELECT snapshot_json FROM chat_activities WHERE thread_id=? AND json_extract(snapshot_json,'$.status')='pending' AND json_extract(snapshot_json,'$.kind') IN ('approval','user-input') ORDER BY created_at,activity_id`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	pending := []c.ChatActivity{}
	for rows.Next() {
		var raw string
		var item c.ChatActivity
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &item); err != nil {
			return nil, err
		}
		if len(item.Interaction) == 0 {
			item.Interaction = projectChatInteraction(item, "")
		}
		pending = append(pending, item)
	}
	return pending, rows.Err()
}

func (s *SQLiteStorage) readChatQuestionsLocked(thread *c.ChatThread, after *c.ChatQuestionCursor) (*c.ChatQuestionIndex, error) {
	const limit = 1024 // Keep a complete page well within the SSH relay frame.
	filter, args, err := chatVisibleQuestions(thread)
	if err != nil {
		return nil, err
	}
	if after != nil {
		filter += ` AND (` + chatHistoryOrdinal + `,message_id)>(?,?)`
		args = append(args, after.Ordinal, after.MessageID)
	}
	args = append(args, limit+1)
	rows, err := s.conn.QueryContext(context.Background(), `SELECT message_id,`+chatHistoryOrdinal+`,COALESCE(json_extract(snapshot_json,'$.content'),'')
		FROM chat_messages WHERE `+filter+` ORDER BY `+chatHistoryOrdinal+`,message_id LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	index := &c.ChatQuestionIndex{Items: []c.ChatQuestionIndexItem{}}
	for rows.Next() {
		if len(index.Items) == limit {
			last := index.Items[limit-1]
			index.NextCursor = &c.ChatQuestionCursor{Ordinal: last.Ordinal, MessageID: last.MessageID}
			break
		}
		var question c.ChatQuestionIndexItem
		var content string
		if err := rows.Scan(&question.MessageID, &question.Ordinal, &content); err != nil {
			return nil, err
		}
		body, _, _ := core.ChatUserContent(content)
		body = strings.TrimSpace(body)
		count := 0
		for i := range body {
			if count == 180 {
				body = body[:i] + "…"
				break
			}
			count++
		}
		question.Preview = body
		index.Items = append(index.Items, question)
	}
	return index, rows.Err()
}

func chatVisibleQuestions(thread *c.ChatThread) (string, []any, error) {
	if len(thread.FailedComposerMessageIDs) == 0 {
		return chatHistoryPrompt, []any{thread.ID}, nil
	}
	excluded, err := json.Marshal(thread.FailedComposerMessageIDs)
	return chatHistoryPrompt + ` AND message_id NOT IN (SELECT value FROM json_each(?))`, []any{thread.ID, string(excluded)}, err
}

func (s *SQLiteStorage) chatQuestionWindowLocked(thread *c.ChatThread, target string, limit int, forward bool) (lower, upper int64, next string, err error) {
	db := s.conn
	ctx := context.Background()
	var ordinal int64
	err = db.QueryRowContext(ctx, `SELECT `+chatHistoryOrdinal+` FROM chat_messages WHERE `+chatHistoryPrompt+` AND message_id=?`, thread.ID, target).Scan(&ordinal)
	// A restored prompt remains a valid pagination boundary at its original
	// ordinal even after it stops being a direct jump target.
	if errors.Is(err, sql.ErrNoRows) || !forward && slices.Contains(thread.FailedComposerMessageIDs, target) {
		return 0, 0, "", errors.New("Chat question is unavailable")
	}
	if err != nil {
		return
	}
	lower, upper = ordinal, chatHistoryEnd
	visible, args, err := chatVisibleQuestions(thread)
	if err != nil {
		return 0, 0, "", err
	}
	after := limit
	if !forward {
		prior := limit / 2
		after -= prior
		if prior > 0 {
			priorArgs := append([]any{ordinal}, args...)
			priorArgs = append(priorArgs, ordinal, prior)
			err = db.QueryRowContext(ctx, `SELECT COALESCE(MIN(ordinal),?) FROM (
				SELECT `+chatHistoryOrdinal+` AS ordinal FROM chat_messages WHERE `+visible+` AND `+chatHistoryOrdinal+`<?
				ORDER BY ordinal DESC LIMIT ?)`, priorArgs...).Scan(&lower)
			if err != nil {
				return
			}
		}
	}
	var boundary int64
	err = db.QueryRowContext(ctx, `SELECT `+chatHistoryOrdinal+`,message_id FROM chat_messages WHERE `+visible+` AND `+chatHistoryOrdinal+`>=?
		ORDER BY `+chatHistoryOrdinal+`,message_id LIMIT 1 OFFSET ?`, append(args, ordinal, after)...).Scan(&boundary, &next)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	} else if err == nil {
		upper = boundary
	}
	return
}

func (s *SQLiteStorage) readChatPageRows(result *c.ChatThreadSnapshot, lower, upper int64, activity *chatActivityCursor, activityLimit int, presented bool) error {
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
	// Exclude legacy diagnostic and approved review rows before paging.
	query += ` AND NOT (
		(json_extract(snapshot_json,'$.kind') IS 'warning' AND (
			json_extract(snapshot_json,'$.eventType') IS 'warning' OR
			(json_extract(snapshot_json,'$.eventType') IS 'guardianWarning' AND instr(COALESCE(json_extract(snapshot_json,'$.detail'),''),?)=1)
		)) OR
		(json_extract(snapshot_json,'$.kind') IS 'tool' AND json_extract(snapshot_json,'$.payload.type') IS 'approvalReview'
			AND json_extract(snapshot_json,'$.payload.review.status') IS 'approved')
	)`
	args = append(args, codexGuardianApprovalPrefix)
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
		item, err := decodeChatPageActivity(raw)
		if err != nil {
			return err
		}
		if presented && len(raw) > chatToolOutputInline {
			omitChatToolOutput(&item)
		}
		result.Activities = append(result.Activities, item)
		lastCreated = created
		return nil
	})
	// Older provider snapshots have raw input and a name but no typed actions.
	// Use the provider recorded on that turn, including when a chat switched models.
	var turnProviders map[string]string
	for i := range result.Activities {
		a := &result.Activities[i]
		if a.Tool != nil || a.Kind != "tool" || (a.Payload["toolName"] == nil && a.Payload["type"] != "tool") {
			continue
		}
		if turnProviders == nil {
			turnProviders = map[string]string{}
			for _, m := range result.Messages {
				var ref struct{ Provider string }
				if len(m.NativeRefs) > 0 && json.Unmarshal(m.NativeRefs, &ref) == nil && ref.Provider != "" {
					turnProviders[m.TurnID] = ref.Provider
					if m.LogicalTurnID != "" {
						turnProviders[m.LogicalTurnID] = ref.Provider
					}
				}
			}
		}
		name := chatProviderString(a.Payload, "toolName", "command")
		if name == "" {
			name = a.Title
		}
		provider := turnProviders[a.TurnID]
		if provider == "" {
			provider = turnProviders[a.LogicalTurnID]
		}
		a.Tool = setProviderToolAction(a.Payload, provider, name, a.Payload["input"])
		a.Tool.Terminal = a.Status != "running" && a.Status != "pending" && a.Status != "unknown"
		a.Payload["toolName"] = name
		if a.Payload["type"] == "tool" && a.Payload["command"] == name {
			delete(a.Payload, "command")
		}
	}
	slices.Reverse(result.Activities)
	return err
}

// decodeChatPageActivity reads a stored row as the transcript shows it.
func decodeChatPageActivity(raw string) (c.ChatActivity, error) {
	var item c.ChatActivity
	if err := json.Unmarshal([]byte(raw), &item); err != nil {
		return item, err
	}
	if item.Kind == "tool" && isCodexPhaseTool(item.Payload) {
		item.Kind, item.Phase, item.Tool, item.ToolCallID = "tool-phase", codexPhaseMarker(item.Payload), nil, ""
	}
	if item.Kind == "tool" && (item.Payload["type"] == "hookRun" || item.Payload["type"] == "hookPrompt") {
		decodeCodexHook(&item, item.Payload)
	}
	// Older snapshots persisted the native refusal inside a successful completion.
	if item.Tool == nil && item.Kind == "tool" && item.Status == "done" && item.Payload["status"] == "declined" && (item.Payload["type"] == "commandExecution" || item.Payload["type"] == "fileChange") {
		item.Status = string(c.ChatToolDeclined)
	}
	return item, nil
}

// chatToolOutputInline is the largest stored tool row a presented page
// carries whole. Smaller outputs are not worth a second read.
const chatToolOutputInline = 4 << 10

// chatToolCommandInline is the most of a command a presented page carries.
const chatToolCommandInline = 1 << 10

// shortChatToolCommand returns the start of a long command.
func shortChatToolCommand(command string) string {
	if len(command) <= chatToolCommandInline {
		return command
	}
	end := chatToolCommandInline
	for !utf8.RuneStart(command[end]) {
		end--
	}
	return command[:end] + "…"
}

// omitChatToolOutput leaves a finished tool's output, and the rest of a long
// command, for the Desktop to read when the row is expanded. The collapsed row
// needs neither: its steps, paths and links stay. Rows that show their results without being
// expanded, edits, Agents, Browser steps and nested tools stay whole.
func omitChatToolOutput(a *c.ChatActivity) {
	tool := a.Tool
	if a.Kind != "tool" || tool == nil || a.Status != string(c.ChatToolDone) || a.BrowserTool != "" || tool.Standalone ||
		tool.Action == "agent" || tool.Action == "edit" || len(tool.Changes) != 0 || len(a.Steps) != 0 || a.Payload["nestedTools"] != nil {
		return
	}
	a.Detail, a.OutputOmitted = "", true
	a.Title = shortChatToolCommand(a.Title)
	if command, ok := a.Payload["command"].(string); ok {
		a.Payload["command"] = shortChatToolCommand(command)
	}
	for i := range tool.Actions {
		// A search row finds its path in the command, so it needs all of it.
		if action := &tool.Actions[i]; action.Type != "search" {
			action.Command = shortChatToolCommand(action.Command)
		}
	}
	for i := range tool.Results {
		result := &tool.Results[i]
		if result.Kind != "link" {
			result.Text = ""
		}
		if result.Kind == "image" {
			result.URI = ""
		}
	}
	for _, key := range []string{"result", "output", "detail", "outputDelta", "aggregatedOutput", "contentItems", "functionOutput"} {
		delete(a.Payload, key)
	}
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
	rows, err := s.conn.QueryContext(context.Background(), `SELECT `+chatSQL(chatThreadJSON, "t")+` FROM chat_threads t WHERE `+chatSQL(chatThreadInWorktree, "t")+` ORDER BY t.updated_at DESC,t.thread_id`, worktreeID)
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
