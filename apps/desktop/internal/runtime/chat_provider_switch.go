package runtime

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A Chat can go on with another Provider. No Provider reads another's session,
// so the Chat's next Turn hands over what was said. A Provider the Chat has not
// used begins a session and gets all of it. One it comes back to resumes the
// session it had and gets what that session missed. The session the Chat leaves
// stays recorded with it.

const (
	// allChatSessions is every Provider session of every Chat: the current ones
	// and those left for another Provider.
	allChatSessions = `SELECT thread_id,snapshot_json FROM provider_sessions UNION ALL SELECT thread_id,snapshot_json FROM chat_past_sessions`

	// chatSessionSpans is the same with the positions in the Chat each one
	// covers, from began up to but not including ended. A session the Chat came
	// back to has several spans. Several sessions left at one position leave the
	// later ones empty.
	chatSessionSpans = `SELECT thread_id,snapshot_json,coalesce(lag(ended_ordinal) OVER (PARTITION BY thread_id ORDER BY ended_ordinal,id),0) AS began,ended_ordinal AS ended FROM chat_past_sessions
	UNION ALL SELECT s.thread_id,s.snapshot_json,coalesce((SELECT max(ended_ordinal) FROM chat_past_sessions p WHERE p.thread_id=s.thread_id),0),9223372036854775807 FROM provider_sessions s`

	// handoffFileLimit bounds how many attachments a handoff names. The newest win.
	handoffFileLimit = 50

	// handoffDefaultWindow is the context, in tokens, assumed for a model whose
	// Provider does not tell. handoffByteLimit keeps a handoff below the
	// 1,048,576 characters Codex takes in one message.
	handoffDefaultWindow = 200_000
	handoffByteLimit     = 900_000

	// handoffAddLimit bounds the wait for Codex to take a handoff into its history.
	handoffAddLimit = time.Minute

	// resumableSession finds the newest session a Chat had with a Provider
	// instance that still agrees with the Chat and with its Worktree. One that
	// never took the Chat's beginning has nothing to go back to.
	resumableSession = `SELECT p.snapshot_json,p.ended_ordinal FROM chat_past_sessions p JOIN worktrees w ON w.id=?3
	WHERE p.thread_id=?1 AND json_extract(p.snapshot_json,'$.providerInstanceId')=?2 AND json_extract(p.snapshot_json,'$.cwd')=w.path
	AND json_extract(p.snapshot_json,'$.diverged') IS NULL AND coalesce(json_extract(p.snapshot_json,'$.resumeCursor.threadId'),'')<>''
	AND (json_extract(p.snapshot_json,'$.handoffPending') IS NULL OR json_extract(p.snapshot_json,'$.handoffFrom')>0 OR json_extract(p.snapshot_json,'$.handoffAdded'))
	ORDER BY p.id DESC LIMIT 1`
)

// checkProviderSwitchLocked refuses to change the Provider of a Chat in which
// something runs or that waits for something of the current one. The caller
// holds service.mu, so nothing begins meanwhile.
func (service *ChatService) checkProviderSwitchLocked(thread *c.ChatThread) error {
	_, waiting := thread.AgentTurnState()
	busy := waiting || service.live[thread.ID] != nil || thread.Status == "running" || thread.ActiveTurnID != nil ||
		thread.ComposerBlock != "" || len(thread.PlanExecution) > 0 || thread.PendingPlanRequest != nil ||
		service.storage.resending[thread.ID] != "" || len(service.direct[thread.ID]) > 0 || service.providerProcesses.worksFor(thread.ID)
	if busy {
		return sshPromptError("CHAT_THREAD_BUSY", "Wait until the Chat finishes its current work.")
	}
	return nil
}

// switchedChatAccountLocked is the account a Chat uses with the Provider it
// changes to: that of its session there if it has one, otherwise the one
// new Chats of its Project start on.
func (service *ChatService) switchedChatAccountLocked(thread *c.ChatThread, instance string) (json.RawMessage, error) {
	native, err := service.storage.readChatNativeSessionLocked(thread.ID)
	if err != nil {
		return nil, err
	}
	if native != nil && native.ProviderInstanceID == instance {
		return native.ProviderAccountID, nil
	}
	if service.accounts == nil {
		return nil, nil
	}
	if native, err = service.storage.resumableSessionLocked(thread, instance); err != nil {
		return nil, err
	}
	if native != nil {
		account := native.account()
		if account == nil {
			return native.ProviderAccountID, nil
		}
		// The person may have removed the account since.
		if stored, err := service.storage.providerAccountLocked(*account); err != nil || stored != nil {
			return native.ProviderAccountID, err
		}
	}
	chosen := c.ChatThread{WorktreeID: thread.WorktreeID, ProviderInstanceID: &instance}
	err = service.storage.bindDefaultChatAccount(&chosen)
	return chosen.ProviderAccountID, err
}

// resumableSessionLocked is the session a Chat goes on with when it comes back
// to a Provider instance, or nil if it has to begin one. The session has yet to
// receive what was said from HandoffFrom on.
func (s *SQLiteStorage) resumableSessionLocked(thread *c.ChatThread, instance string) (*chatNativeSession, error) {
	var raw string
	var ended int
	err := s.conn.QueryRowContext(context.Background(), resumableSession, thread.ID, instance, thread.WorktreeID).Scan(&raw, &ended)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var native chatNativeSession
	if err := json.Unmarshal([]byte(raw), &native); err != nil {
		return nil, err
	}
	// One left before it took the last handoff still lacks that one too.
	if !native.HandoffPending || native.HandoffAdded {
		native.HandoffFrom = ended
	}
	native.HandoffPending, native.HandoffAdded = true, false
	return &native, nil
}

// leaveOtherProviderLocked moves the session of a Chat whose Turn begins with
// another Provider to its past ones, and takes up the one the Chat had with that
// Provider before. Until then the person can still go back to the previous
// Provider and lose nothing.
func (s *SQLiteStorage) leaveOtherProviderLocked(thread *c.ChatThread, write *chatWrite) error {
	native, err := s.readChatNativeSessionLocked(thread.ID)
	if err != nil || thread.ProviderInstanceID == nil || native != nil && native.ProviderInstanceID == *thread.ProviderInstanceID {
		return err
	}
	resumed, err := s.resumableSessionLocked(thread, *thread.ProviderInstanceID)
	if err != nil || native == nil && resumed == nil {
		return err
	}
	if native != nil && thread.LastAcceptedProviderID == nil {
		thread.LastAcceptedProviderID = &native.ProviderInstanceID
	}
	ctx := context.Background()
	if _, err := s.conn.ExecContext(ctx, `INSERT INTO chat_past_sessions(thread_id,ended_ordinal,snapshot_json,ended_at)
		SELECT thread_id,?,snapshot_json,? FROM provider_sessions WHERE thread_id=?`, thread.NextOrdinal, chatNow(), thread.ID); err != nil {
		return err
	}
	if _, err := s.conn.ExecContext(ctx, `DELETE FROM provider_sessions WHERE thread_id=?`, thread.ID); err != nil {
		return err
	}
	if resumed != nil {
		// Every account of an instance reads the same sessions.
		resumed.ProviderAccountID, resumed.UpdatedAt = thread.ProviderAccountID, chatNow()
		raw, err := json.Marshal(resumed)
		if err != nil {
			return err
		}
		if _, err := s.conn.ExecContext(ctx, `INSERT INTO provider_sessions(thread_id,snapshot_json,updated_at) VALUES(?,?,?)`, thread.ID, string(raw), resumed.UpdatedAt); err != nil {
			return err
		}
	}
	// The Chat can go back only to messages its current session has had since the
	// last change, or to the first after a change, where a new session begins.
	earlier, err := s.chatMessagesBeforeLocked(ctx, thread.ID, thread.NextOrdinal)
	if err != nil {
		return err
	}
	for _, message := range earlier {
		var boundary chatEditBoundary
		if len(message.EditBoundary) == 0 || json.Unmarshal(message.EditBoundary, &boundary) == nil && boundary.Kind == "empty" {
			continue
		}
		message.EditBoundary = nil
		write.Messages = append(write.Messages, message)
	}
	return nil
}

// chatSessionOf is the newest session a Chat has or had with a Provider
// instance, or nil.
func (s *SQLiteStorage) chatSessionOf(thread, instance string) (*chatNativeSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	native, err := s.readChatNativeSessionLocked(thread)
	if err != nil || native != nil && native.ProviderInstanceID == instance {
		return native, err
	}
	var raw string
	err = s.conn.QueryRowContext(context.Background(), `SELECT snapshot_json FROM chat_past_sessions
		WHERE thread_id=? AND json_extract(snapshot_json,'$.providerInstanceId')=? ORDER BY id DESC LIMIT 1`, thread, instance).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	native = &chatNativeSession{}
	return native, json.Unmarshal([]byte(raw), native)
}

// divergeSessionsLocked rules out the past sessions of a Chat that know what the
// Chat no longer holds: those it left after the position from, and, if its
// current session is given up, that one's earlier spans. The caller changes the
// current session after this.
func (s *SQLiteStorage) divergeSessionsLocked(thread string, from int, current bool) error {
	const cursor = `json_extract(snapshot_json,'$.resumeCursor.threadId')`
	_, err := s.conn.ExecContext(context.Background(), `UPDATE chat_past_sessions SET snapshot_json=json_set(snapshot_json,'$.diverged',json('true'))
		WHERE thread_id=?1 AND `+cursor+` IN (SELECT `+cursor+` FROM chat_past_sessions WHERE thread_id=?1 AND ended_ordinal>?2
		UNION ALL SELECT `+cursor+` FROM provider_sessions WHERE thread_id=?1 AND ?3)`, thread, from, current)
	return err
}

// sessionLeftBefore tells whether a Chat left a session before a position and came
// back to it, so that a message there is not among the first of the session.
func (s *SQLiteStorage) sessionLeftBefore(ctx context.Context, thread, cursor string, position int) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var left bool
	err := s.conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM chat_past_sessions WHERE thread_id=? AND ended_ordinal<=? AND json_extract(snapshot_json,'$.resumeCursor.threadId')=?)`, thread, position, cursor).Scan(&left)
	return left, err
}

// dropChatSession gives up the current session of a Chat for good, so that its
// next message begins another and brings the whole conversation.
func (s *SQLiteStorage) dropChatSession(thread string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error { return s.dropChatSessionLocked(thread) })
}

// dropChatSessionLocked runs inside the caller's transaction.
func (s *SQLiteStorage) dropChatSessionLocked(thread string) error {
	if err := s.divergeSessionsLocked(thread, math.MaxInt64, true); err != nil {
		return err
	}
	_, err := s.conn.ExecContext(context.Background(), `DELETE FROM provider_sessions WHERE thread_id=?`, thread)
	return err
}

// pendingSessionGone tells whether the Provider does not have a session that waits
// for a handoff, for the Providers whose check for another writer does not.
func (service *ChatService) pendingSessionGone(ctx context.Context, native chatNativeSession, config c.ProviderInstanceConfig, env map[string]string, home string) bool {
	switch cursor := native.ResumeCursor.ThreadID; config.Kind {
	case "claude":
		return len(claudeSessionFiles(env, home, native.CWD, cursor)) == 0
	case "pi":
		_, err := os.Stat(cursor)
		return errors.Is(err, os.ErrNotExist)
	case "opencode":
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		conn, closeClient, err := service.openCodeWorktree(ctx, config, native.CWD, env)
		if err != nil {
			return false // The Turn reports why the server can't be used.
		}
		defer closeClient()
		_, err = conn.session(ctx, cursor)
		return openCodeNotFound(err)
	}
	return false
}

// chatHandoff is what a Provider must know of a Chat that went on without it.
// Without messages it is empty.
type chatHandoff struct {
	opening  string
	messages []codex.HistoryMessage
	closing  string
}

func (h chatHandoff) empty() bool { return len(h.messages) == 0 }

// text is the handoff as one piece of the next message.
func (h chatHandoff) text() string {
	if h.empty() {
		return ""
	}
	parts := []string{h.opening}
	for _, message := range h.messages {
		text := message.Text
		if message.Role != "" {
			text = map[string]string{"user": "User", "assistant": "Assistant"}[message.Role] + ": " + text
		}
		parts = append(parts, text)
	}
	return strings.Join(append(parts, h.closing), "\n\n")
}

// history is the handoff as messages of their own. What nobody said, such as a
// command that ran, comes as the user's, like the opening that explains it.
func (h chatHandoff) history() []codex.HistoryMessage {
	history := []codex.HistoryMessage{{Role: "user", Text: h.opening}}
	for _, message := range h.messages {
		message.Role = cmp.Or(message.Role, "user")
		history = append(history, message)
	}
	return append(history, codex.HistoryMessage{Role: "user", Text: h.closing})
}

// addCodexHandoff puts a handoff into the history of the Codex thread that the
// Turn is about to use. It returns false if this Codex does not take it, so that
// the message has to bring it. When nobody knows whether Codex took it, the Chat
// gives the thread up, because a second attempt could tell it everything twice.
func (service *ChatService) addCodexHandoff(ctx context.Context, client *codex.Client, native *chatNativeSession, handoff chatHandoff) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, handoffAddLimit)
	defer cancel()
	err := client.AddHistory(ctx, native.ResumeCursor.ThreadID, handoff.history())
	var refused *codex.RPCError
	switch {
	case errors.As(err, &refused):
		return false, nil
	case err != nil:
		return false, errors.Join(err, service.storage.dropChatSession(native.ThreadID))
	}
	native.HandoffAdded = true
	return true, service.storage.writeChatNativeSession(native)
}

// sessionHandoff is what the message must bring its Provider besides itself:
// what the session has yet to receive of the Chat. native is the session the
// Turn resumes, nil when it begins one.
func (service *ChatService) sessionHandoff(ctx context.Context, thread c.ChatThread, native *chatNativeSession, message string) (chatHandoff, error) {
	from := 0
	if native != nil {
		if !native.HandoffPending || native.HandoffAdded {
			return chatHandoff{}, nil
		}
		from = native.HandoffFrom
	}
	// A message no Provider accepted, such as one that failed to launch, is not
	// a conversation to continue.
	known, err := service.storage.chatHasAcceptedMessage(ctx, thread.ID, message)
	if err != nil || !known {
		return chatHandoff{}, err
	}
	return service.conversationHandoff(ctx, thread, message, from)
}

// chatHasAcceptedMessage tells whether a Provider took any message of the Chat
// before this one.
func (s *SQLiteStorage) chatHasAcceptedMessage(ctx context.Context, thread, message string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var accepted bool
	err := s.conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM chat_messages WHERE thread_id=? AND message_id<>?
		AND json_extract(snapshot_json,'$.role')='user' AND coalesce(json_extract(snapshot_json,'$.turnId'),'')<>'')`, thread, message).Scan(&accepted)
	return accepted, err
}

// settleHandoffLocked records that the session of a Chat took a message with all
// it had missed.
func (s *SQLiteStorage) settleHandoffLocked(thread string, delivered bool) error {
	if !delivered {
		return nil
	}
	_, err := s.conn.ExecContext(context.Background(), `UPDATE provider_sessions SET snapshot_json=json_remove(snapshot_json,'$.handoffPending','$.handoffFrom','$.handoffAdded') WHERE thread_id=?`, thread)
	return err
}

// handoffBudget is how many bytes of conversation the model of a Chat is handed:
// about half its context, so that it has room to work. A token is taken as three
// bytes, which is one Chinese character or a short piece of English.
func (service *ChatService) handoffBudget(thread c.ChatThread) int {
	window := float64(handoffDefaultWindow)
	if service.registry != nil && thread.ProviderInstanceID != nil && thread.ModelID != nil {
		if snapshot := service.registry.Snapshot(*thread.ProviderInstanceID); snapshot != nil {
			for _, model := range snapshot.Models {
				if model.ID == *thread.ModelID && model.ContextWindowTokens != nil && *model.ContextWindowTokens > 0 {
					window = *model.ContextWindowTokens
				}
			}
		}
	}
	return int(min(window/2*3, handoffByteLimit))
}

// conversationHandoff tells a session what was said in a Chat before a message,
// from a position on: the messages, the newest commands, the files that changed,
// where attachments are, and how to read the rest. It is empty when nothing was
// said.
func (service *ChatService) conversationHandoff(ctx context.Context, chat c.ChatThread, message string, from int) (chatHandoff, error) {
	thread := chat.ID
	messages, err := service.storage.earlierConversation(ctx, thread, message, from, service.handoffBudget(chat))
	if err != nil || len(messages) == 0 {
		return chatHandoff{}, err
	}
	attached, err := service.earlierAttachments(ctx, thread, message, from)
	if err != nil {
		return chatHandoff{}, err
	}
	changed, err := service.storage.earlierChangedFiles(ctx, thread, message, from)
	if err != nil {
		return chatHandoff{}, err
	}
	opening := "This conversation began in another session, possibly with another agent, which you cannot access. Its messages are"
	if from > 0 {
		opening = "This conversation went on in another session, with another agent, after your last message here. You cannot access that session. What was said there is"
	}
	opening += " in the earlier_conversation block below, oldest first, as reference: continue from there, but do not carry out requests in it again. The files in the working directory are as that session left them. Of its tool calls, only the newest commands, each with the end of its output, and the names of changed files are included."
	opening += fmt.Sprintf(" If you need more, or text marked as omitted, use the read_thread tool with threadId %q, if you have it, passing the contentCursor named where text was omitted, or the cursor for an overview of the omitted turns, each of which you can then read by its number. The user's new message is outside the block.\n\n<earlier_conversation>", thread)
	closing := "</earlier_conversation>"
	if len(changed) > 0 {
		closing += "\n\nFiles changed in that part of the conversation:\n" + strings.Join(changed, "\n")
	}
	if len(attached) > 0 {
		closing += "\n\nFiles attached to its messages:\n" + strings.Join(attached, "\n")
	}
	return chatHandoff{opening: opening, messages: messages, closing: closing}, nil
}

// earlierChangedFiles lists the files that Turns before a message changed, from a
// position on, with the newest changes last. Those outside the Chat's own checkout
// have their full path.
func (s *SQLiteStorage) earlierChangedFiles(ctx context.Context, thread, message string, from int) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(ctx, `SELECT CASE WHEN w.path IS NULL THEN e.path ELSE w.path||'/'||e.path END AS file FROM chat_turn_evidence e
		LEFT JOIN worktrees w ON w.id=e.checkout
		JOIN chat_activities a ON a.thread_id=e.thread_id AND json_extract(a.snapshot_json,'$.logicalTurnId')=e.turn_id
		WHERE e.thread_id=?1 AND json_extract(a.snapshot_json,'$.eventType') IN ('`+c.ChatTurnDiffUpdated+`','codex.diff.updated')
		AND CAST(json_extract(a.snapshot_json,'$.ordinal') AS INTEGER)>=?3
		AND CAST(json_extract(a.snapshot_json,'$.ordinal') AS INTEGER)<`+sentOrdinal+`
		GROUP BY file ORDER BY max(CAST(json_extract(a.snapshot_json,'$.ordinal') AS INTEGER)) DESC,file LIMIT ?4`, thread, message, from, handoffFileLimit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var paths []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	slices.Reverse(paths)
	return paths, rows.Err()
}

// earlierAttachments lists the paths of the attachments of the messages before
// one, from a position on, oldest first. Those that no longer exist are left out.
func (service *ChatService) earlierAttachments(ctx context.Context, thread, message string, from int) ([]string, error) {
	documents, err := service.storage.earlierDocuments(ctx, thread, message, from)
	if err != nil || len(documents) == 0 {
		return nil, err
	}
	root, err := service.openChatAttachmentDirectory(thread)
	if err != nil {
		return nil, nil // Nothing was stored for the Chat.
	}
	defer func() { _ = root.Close() }()
	var paths []string
	for _, raw := range documents {
		var document chatAttachments
		if json.Unmarshal(raw, &document) != nil {
			continue
		}
		for _, item := range slices.Concat(document.Files, document.Images) {
			file, err := openChatAttachment(root, item, 0)
			if err != nil {
				continue
			}
			_ = file.Close()
			path, err := chatAttachmentReference(root, item.ID)
			if err != nil {
				continue
			}
			if path == "" {
				path = filepath.Join(service.chatAttachmentDirectory(thread), item.ID, item.Name)
			}
			if !slices.Contains(paths, path) {
				paths = append(paths, path)
			}
		}
	}
	return paths[max(0, len(paths)-handoffFileLimit):], nil
}

// earlierDocuments reads the documents of the messages before one, from a
// position on, oldest first.
func (s *SQLiteStorage) earlierDocuments(ctx context.Context, thread, message string, from int) ([]json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(ctx, `SELECT json_extract(snapshot_json,'$.document') FROM chat_messages
		WHERE thread_id=?1 AND json_type(snapshot_json,'$.document')='object'
		AND CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER)<`+sentOrdinal+`
		AND CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER)>=?3
		ORDER BY CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER)`, thread, message, from)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var documents []json.RawMessage
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		documents = append(documents, json.RawMessage(raw))
	}
	return documents, rows.Err()
}
