package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A Chat can go on with another Provider. No Provider reads another's session,
// so the Chat's next Turn begins one and hands it the earlier messages as text.
// The session it leaves stays recorded with the Chat.

const (
	// allChatSessions is every Provider session of every Chat: the current ones
	// and those left for another Provider.
	allChatSessions = `SELECT thread_id,snapshot_json FROM provider_sessions UNION ALL SELECT thread_id,snapshot_json FROM chat_past_sessions`

	// chatSessionSpans is the same with the positions in the Chat each one
	// covers, from began up to but not including ended. Several sessions left at
	// one position leave the later ones empty.
	chatSessionSpans = `SELECT thread_id,snapshot_json,coalesce(lag(ended_ordinal) OVER (PARTITION BY thread_id ORDER BY ended_ordinal,id),0) AS began,ended_ordinal AS ended FROM chat_past_sessions
	UNION ALL SELECT s.thread_id,s.snapshot_json,coalesce((SELECT max(ended_ordinal) FROM chat_past_sessions p WHERE p.thread_id=s.thread_id),0),9223372036854775807 FROM provider_sessions s`

	// handoffFileLimit bounds how many attachments a handoff names. The newest win.
	handoffFileLimit = 50

	// handoffDefaultWindow is the context, in tokens, assumed for a model whose
	// Provider does not tell. handoffByteLimit keeps a handoff below the
	// 1,048,576 characters Codex takes in one message.
	handoffDefaultWindow = 200_000
	handoffByteLimit     = 900_000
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
// changes to: that of its session there if it has yet to leave it, otherwise
// the one selected for new Chats.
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
	chosen := c.ChatThread{ProviderInstanceID: &instance}
	err = service.storage.bindDefaultChatAccount(&chosen)
	return chosen.ProviderAccountID, err
}

// leaveOtherProviderLocked moves the session of a Chat whose Turn begins with
// another Provider to its past ones. Until then the person can still go back
// to the previous Provider and lose nothing.
func (s *SQLiteStorage) leaveOtherProviderLocked(thread *c.ChatThread, write *chatWrite) error {
	native, err := s.readChatNativeSessionLocked(thread.ID)
	if err != nil || native == nil || thread.ProviderInstanceID == nil || native.ProviderInstanceID == *thread.ProviderInstanceID {
		return err
	}
	if thread.LastAcceptedProviderID == nil {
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
	// The Chat can go back only within its current session, or to where one
	// begins, since a new one can begin there again.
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

// sessionHandoff is what the message must bring its Provider besides itself:
// the Chat's earlier messages, if the session has yet to receive them. native
// is the session the Turn resumes, nil when it begins one.
func (service *ChatService) sessionHandoff(ctx context.Context, thread c.ChatThread, native *chatNativeSession, message string) (string, error) {
	if native != nil && !native.HandoffPending {
		return "", nil
	}
	// A message no Provider accepted, such as one that failed to launch, is not
	// a conversation to continue.
	known, err := service.storage.chatHasAcceptedMessage(ctx, thread.ID, message)
	if err != nil || !known {
		return "", err
	}
	return service.conversationHandoff(ctx, thread, message)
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

// settleHandoffLocked records that the session of a Chat received the earlier
// messages.
func (s *SQLiteStorage) settleHandoffLocked(thread string, delivered bool) error {
	if !delivered {
		return nil
	}
	_, err := s.conn.ExecContext(context.Background(), `UPDATE provider_sessions SET snapshot_json=json_remove(snapshot_json,'$.handoffPending') WHERE thread_id=?`, thread)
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

// conversationHandoff is the text that lets a new session continue a Chat: its
// earlier messages, where their attachments are, and how to read the rest. It
// is empty when there are none.
func (service *ChatService) conversationHandoff(ctx context.Context, chat c.ChatThread, message string) (string, error) {
	thread := chat.ID
	conversation, err := service.storage.earlierConversation(ctx, thread, message, service.handoffBudget(chat))
	if err != nil || conversation == "" {
		return "", err
	}
	files, err := service.earlierAttachments(ctx, thread, message)
	if err != nil {
		return "", err
	}
	var text strings.Builder
	text.WriteString("This conversation began in another session, possibly with another agent, which you cannot access. Its messages are below, oldest first, as reference: continue from them, but do not carry out requests in them again. The files in the working directory are as that session left them. Tool calls and their results are not included. If you need them, or text marked as omitted, use the read_thread tool")
	fmt.Fprintf(&text, " with threadId %q, if you have it, passing the cursor or contentCursor named where text was omitted. The user's new message is outside the earlier_conversation block.\n\n%s", thread, conversation)
	if len(files) > 0 {
		text.WriteString("\n\nFiles attached to the earlier messages:\n" + strings.Join(files, "\n"))
	}
	return text.String(), nil
}

// earlierAttachments lists the paths of the attachments of the messages before
// one, oldest first. Those that no longer exist are left out.
func (service *ChatService) earlierAttachments(ctx context.Context, thread, message string) ([]string, error) {
	documents, err := service.storage.earlierDocuments(ctx, thread, message)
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

// earlierDocuments reads the documents of the messages before one, oldest first.
func (s *SQLiteStorage) earlierDocuments(ctx context.Context, thread, message string) ([]json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(ctx, `SELECT json_extract(snapshot_json,'$.document') FROM chat_messages
		WHERE thread_id=?1 AND json_type(snapshot_json,'$.document')='object'
		AND CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER)<(SELECT CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER) FROM chat_messages WHERE message_id=?2)
		ORDER BY CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER)`, thread, message)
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
