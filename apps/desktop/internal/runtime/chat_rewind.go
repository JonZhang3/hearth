package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// RemoteChatRewindCapability marks a Relay whose Chats can be taken back to
// before a message.
const RemoteChatRewindCapability = "chat-rewind"

// chatRewindOperation is what a rewind in progress has to finish. It is stored
// before the Provider is asked, under the Thread's BranchOperationID, and is
// gone once the Chat can be used again.
type chatRewindOperation struct {
	MessageID     string             `json:"messageId"`
	Edit          *c.ChatRewindDraft `json:"edit,omitempty"`
	Draft         *c.ChatRewindDraft `json:"draft,omitempty"`
	DraftRevision int64              `json:"draftRevision,omitempty"`
	CreatedAt     string             `json:"createdAt"`
}

// chatRewound is where the Provider's conversation stands after a rewind.
type chatRewound struct {
	// native is nil when the Chat's next message starts a new session.
	native *chatNativeSession
	// copied tells that the kept messages now live in another session, where
	// boundaries has the place of each by its former kind and native ID.
	copied     bool
	boundaries map[string]chatEditBoundary
	discard    func()
}

func rewindBoundaryUnavailable() error {
	return sshPromptError("CHAT_EDIT_BOUNDARY_UNAVAILABLE", "The Provider can't go back to this message.")
}

// RewindChat takes a Chat back to before one of the user's messages. The
// Provider goes back first; the messages leave the Chat only once it has.
func (service *ChatService) RewindChat(ctx context.Context, input c.ChatRewindInput) (*c.ChatThreadSnapshot, error) {
	operation, err := uuid.Parse(input.OperationID)
	if err != nil || operation.String() != input.OperationID || input.ThreadID == "" || input.MessageID == "" || input.Edit != nil && input.Draft != nil {
		return nil, errors.New("invalid Chat rewind")
	}
	release, err := service.lockChatVersion(ctx, input.ThreadID)
	if err != nil {
		return nil, err
	}
	defer release()
	// A rewind the client gave up on would leave the Provider and the Chat apart.
	ctx = context.WithoutCancel(ctx)
	committed, err := service.storage.chatRewindCommitted(input.ThreadID, input.OperationID)
	if err != nil {
		return nil, err
	}
	if !committed {
		if err := service.beginRewind(input); err != nil {
			return nil, err
		}
		if err := service.rewindProviderAndChat(ctx, input.ThreadID, input.OperationID); err != nil {
			return nil, errors.Join(err, service.abandonRewind(input.ThreadID, input.OperationID))
		}
	}
	return service.finishRewind(input.ThreadID, input.OperationID)
}

// ResumeRewinds finishes the rewinds an earlier Runtime was stopped in.
func (service *ChatService) ResumeRewinds(ctx context.Context) {
	service.storage.mu.Lock()
	rows, err := service.storage.conn.QueryContext(ctx, `SELECT snapshot_json FROM chat_threads WHERE COALESCE(json_extract(snapshot_json,'$.branchOperationId'),'')<>''`)
	var pending []c.ChatThread
	if err == nil {
		for rows.Next() {
			var raw []byte
			var thread c.ChatThread
			if rows.Scan(&raw) == nil && json.Unmarshal(raw, &thread) == nil {
				pending = append(pending, thread)
			}
		}
		err = errors.Join(rows.Err(), rows.Close())
	}
	service.storage.mu.Unlock()
	if err != nil {
		log.Printf("Chat rewinds: %v", err)
	}
	for _, thread := range pending {
		var op chatRewindOperation
		if json.Unmarshal(thread.BranchSubmission, &op) != nil || op.MessageID == "" {
			continue
		}
		go func() {
			input := c.ChatRewindInput{ThreadID: thread.ID, MessageID: op.MessageID, OperationID: thread.BranchOperationID, Edit: op.Edit, Draft: op.Draft, ExpectedDraftRevision: op.DraftRevision}
			if _, err := service.RewindChat(ctx, input); err != nil {
				log.Printf("Chat %s did not finish going back: %v", thread.ID, err)
			}
		}()
	}
}

// chatRewindCommitted tells whether the operation already took the messages
// out of the Chat. It always takes at least the selected one.
func (s *SQLiteStorage) chatRewindCommitted(thread, operation string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var committed bool
	err := s.conn.QueryRowContext(context.Background(), `SELECT EXISTS(SELECT 1 FROM chat_replaced_items WHERE thread_id=? AND operation_id=?)`, thread, operation).Scan(&committed)
	return committed, err
}

// rewindableMessageLocked reads a message the Chat can go back to, with its
// confirmed place in the Provider's conversation.
func (s *SQLiteStorage) rewindableMessageLocked(thread *c.ChatThread, id string) (*c.ChatMessage, chatEditBoundary, error) {
	var boundary chatEditBoundary
	message, err := s.chatMessageLocked(id)
	if err != nil {
		return nil, boundary, err
	}
	if message == nil || message.ThreadID != thread.ID || message.Role != "user" || message.Source == "agent-notification" ||
		message.Status == "failed" && message.TurnID == "" || slices.Contains(thread.FailedComposerMessageIDs, id) {
		return nil, boundary, sshPromptError("CHAT_EDIT_STALE", "This message is no longer part of the Chat.")
	}
	if json.Unmarshal(message.EditBoundary, &boundary) != nil {
		return nil, boundary, rewindBoundaryUnavailable()
	}
	kinds := map[string]string{"codex": "before-turn", "opencode": "before-message", "claude": "through-message", "pi": "before-entry"}
	expected, known := kinds[boundary.Provider]
	if !known || boundary.SourceThreadID != thread.ID || boundary.SessionID == "" ||
		boundary.Kind != "empty" && (boundary.Kind != expected || boundary.NativeID == "") {
		return nil, boundary, rewindBoundaryUnavailable()
	}
	return message, boundary, nil
}

func (service *ChatService) beginRewind(input c.ChatRewindInput) error {
	op := chatRewindOperation{MessageID: input.MessageID, Edit: input.Edit, Draft: input.Draft, DraftRevision: input.ExpectedDraftRevision, CreatedAt: chatNow()}
	if input.Edit != nil {
		send := rewindSubmission(input.ThreadID, input.OperationID, op)
		if len(input.Edit.Content) > 256*1024 || !hasChatSubmissionContent(input.Edit.Content, input.Edit.Document) {
			return errors.New("empty or oversized Chat edit")
		}
		if _, err := chatProviderPrompt(send); err != nil {
			return err
		}
		if err := service.validateChatAttachments(send); err != nil {
			return err
		}
	}
	if input.Draft != nil && len(input.Draft.Document) > 0 && !json.Valid(input.Draft.Document) {
		return errors.New("invalid draft document")
	}
	snapshot, err := service.storage.ReadChatSnapshot(input.ThreadID, 1, nil)
	if err != nil {
		return err
	}
	if snapshot.Thread.IsSideChat() {
		return sshPromptError("CHAT_SIDE_UNSUPPORTED", "Messages in a side chat can't be edited or forked.")
	}
	if len(snapshot.PendingInteractions) > 0 {
		return sshPromptError("CHAT_THREAD_BUSY", "Stop the current Turn before editing a message.")
	}
	if input.Edit != nil {
		// Nothing is taken back for a message that could not be sent after.
		if _, err := service.resolveChatLaunch(snapshot.Thread); err != nil {
			return err
		}
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	if service.closed {
		return errors.New("Chat service closed")
	}
	err = service.storage.mutateChat(input.ThreadID, func(thread *c.ChatThread, _ *chatWrite) error {
		if thread.BranchOperationID == input.OperationID {
			return nil // An earlier attempt was interrupted.
		}
		if thread.ArchivedAt != nil {
			return sshPromptError("CHAT_ARCHIVED", "Restore the Chat before editing it.")
		}
		_, waiting := thread.AgentTurnState()
		if chatVersionBusy(thread) || waiting || service.live[thread.ID] != nil || len(thread.PlanExecution) > 0 || service.storage.resending[thread.ID] != "" {
			return sshPromptError("CHAT_THREAD_BUSY", "Stop the current Turn before editing a message.")
		}
		if input.Draft != nil && thread.DraftRevision != input.ExpectedDraftRevision {
			return sshPromptError("CHAT_DRAFT_REVISION_CONFLICT", "The draft changed before it could be saved.")
		}
		if _, _, err := service.storage.rewindableMessageLocked(thread, input.MessageID); err != nil {
			return err
		}
		thread.BranchOperationID = input.OperationID
		thread.BranchSubmission, err = json.Marshal(op)
		return err
	})
	if err != nil {
		return err
	}
	// An idle process has the conversation loaded as it was.
	service.releaseIdleProvider(input.ThreadID)
	return nil
}

// abandonRewind makes the unchanged Chat usable again.
func (service *ChatService) abandonRewind(id, operation string) error {
	service.mu.Lock()
	err := service.storage.mutateChat(id, func(thread *c.ChatThread, _ *chatWrite) error {
		if thread.BranchOperationID == operation {
			thread.BranchOperationID, thread.BranchSubmission = "", nil
		}
		return nil
	})
	if err == nil {
		service.dispatchQueuedLocked(id, false)
	}
	service.mu.Unlock()
	if err == nil {
		_, err = service.publish(id)
	}
	return err
}

func (service *ChatService) rewindProviderAndChat(ctx context.Context, id, operation string) error {
	s := service.storage
	s.mu.Lock()
	thread, err := s.chatThreadLocked(id)
	var op chatRewindOperation
	var message *c.ChatMessage
	var boundary chatEditBoundary
	if err == nil {
		if err = json.Unmarshal(thread.BranchSubmission, &op); err == nil {
			message, boundary, err = s.rewindableMessageLocked(thread, op.MessageID)
		}
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	rewound, err := service.rewindProvider(ctx, *thread, *message, boundary, operation)
	if err != nil {
		return err
	}
	if err := service.commitRewind(ctx, id, operation, op, *message, rewound); err != nil {
		if rewound.discard != nil {
			rewound.discard()
		}
		return err
	}
	service.navigationCompletions.Delete(id)
	return nil
}

// rewindProvider takes the Provider's conversation back to the boundary, in
// the same session wherever the Provider can.
func (service *ChatService) rewindProvider(ctx context.Context, thread c.ChatThread, message c.ChatMessage, boundary chatEditBoundary, operation string) (chatRewound, error) {
	if boundary.Kind == "empty" {
		// Nothing comes before the first message, so a new session follows it.
		return chatRewound{}, nil
	}
	native, err := service.storage.readChatNativeSession(thread.ID)
	if err != nil {
		return chatRewound{}, err
	}
	if thread.ProviderInstanceID == nil || native == nil || native.ResumeCursor == nil || native.ClaudeFork != nil ||
		native.NativeSessionID != boundary.SessionID && (native.NativeSessionID != "" || native.ResumeCursor.ThreadID != boundary.SessionID) ||
		native.Provider != boundary.Provider || native.ResumeCursor.Provider != native.Provider || native.ProviderInstanceID != *thread.ProviderInstanceID {
		return chatRewound{}, rewindBoundaryUnavailable()
	}
	worktree, err := service.historyWorktree(thread.WorktreeID)
	if err != nil {
		return chatRewound{}, err
	}
	if worktree.Path != native.CWD {
		return chatRewound{}, errors.New("Chat edit Worktree changed")
	}
	if service.registry == nil {
		return chatRewound{}, errors.New("Provider Registry unavailable")
	}
	config, err := service.registry.Config(native.ProviderInstanceID)
	if err != nil {
		return chatRewound{}, err
	}
	if config == nil || !config.Enabled || config.Kind != boundary.Provider {
		return chatRewound{}, sshPromptError("PROVIDER_NOT_READY", "The Chat's Provider is unavailable.")
	}
	timeout := 45 * time.Second
	if boundary.Provider == "pi" {
		timeout = 5 * time.Minute // Its extensions can ask the user first.
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// The session is where the account it last ran on keeps it.
	thread.ProviderAccountID = native.ProviderAccountID
	owned, env, home, err := service.chatLaunchEnvironment(thread, *config, worktree.Path)
	if err != nil {
		return chatRewound{}, err
	}
	lease, err := acquireChatWriter(*native, owned)
	if err != nil {
		return chatRewound{}, err
	}
	if lease != nil {
		defer func() { _ = lease.Close() }()
	}
	switch access := service.providerSessionAccess(ctx, *native, owned, env, home); {
	case owned.Kind == "pi" && access != "available":
		return chatRewound{}, piSessionOwnershipError()
	case access == "occupied":
		return chatRewound{}, sshPromptError("PROVIDER_SESSION_OCCUPIED", "The Provider session has another writer.")
	}
	switch boundary.Provider {
	case "claude":
		return rewindClaude(*native, boundary, env, home, worktree.Path)
	case "codex":
		return service.rewindCodex(ctx, thread, message, *native, boundary)
	case "pi":
		cursor, id, err := service.forkPiVersion(ctx, thread, owned, worktree.Path, env, *native, boundary, operation)
		if err != nil {
			return chatRewound{}, err
		}
		return service.rewindCopy(ctx, thread, *native, boundary, cursor, id, func() { _ = os.Remove(cursor) })
	case "opencode":
		conn, closeServer, err := service.openCodeWorktree(ctx, owned, worktree.Path, env)
		if err != nil {
			return chatRewound{}, err
		}
		defer closeServer()
		if conn.v2 {
			err := conn.revert(ctx, boundary.SessionID, boundary.NativeID)
			if err != nil && !service.providerLacksBoundary(ctx, thread, *native, boundary) {
				return chatRewound{}, err
			}
			return chatRewound{native: native}, nil
		}
		child, err := conn.fork(ctx, boundary.SessionID, boundary.NativeID, worktree.Path)
		if err != nil {
			return chatRewound{}, err
		}
		return service.rewindCopy(ctx, thread, *native, boundary, child, child, func() {
			service.discardSideSession(owned, worktree.Path, env, "opencode", child)
		})
	}
	return chatRewound{}, rewindBoundaryUnavailable()
}

// rewindClaude leaves the session as it is: Claude drops the later messages
// when it resumes for the next one.
func rewindClaude(native chatNativeSession, boundary chatEditBoundary, env map[string]string, home, cwd string) (chatRewound, error) {
	// A session Claude no longer has starts over from the Chat's own messages.
	if file := claudeSessionFile(env, home, cwd, boundary.SessionID); file != "" {
		transcript, err := os.ReadFile(file)
		if err != nil {
			return chatRewound{}, err
		}
		if !bytes.Contains(transcript, []byte(`"uuid":"`+boundary.NativeID+`"`)) {
			return chatRewound{}, rewindBoundaryUnavailable()
		}
	}
	native.ClaudeRewind, native.LastAssistantUUID = boundary.NativeID, boundary.NativeID
	return chatRewound{native: &native}, nil
}

func (service *ChatService) rewindCodex(ctx context.Context, thread c.ChatThread, message c.ChatMessage, native chatNativeSession, boundary chatEditBoundary) (chatRewound, error) {
	target, err := service.resolveChatLaunch(thread)
	if err != nil {
		return chatRewound{}, err
	}
	launch := codexHostLaunch{config: target.config, usageConfig: target.usageConfig, usageAccount: target.usageAccount, env: target.env, home: target.home}
	host, err := service.acquireCodexHost(ctx, launch)
	if err != nil {
		return chatRewound{}, err
	}
	defer host.release()
	options := codex.ThreadOptions{CWD: target.worktree.Path, RuntimeMode: thread.RuntimeMode, Selection: target.selection, ResumeID: boundary.SessionID}
	if _, err := service.openCodexThread(ctx, host, launch, thread, options); err != nil {
		return chatRewound{}, err
	}
	err = host.host.Client().Request(ctx, "thread/revert", map[string]string{"threadId": boundary.SessionID, "beforeTurnId": boundary.NativeID}, nil)
	// The thread continues in another file; the next turn loads that one.
	host.unload(boundary.SessionID)
	if err == nil {
		return chatRewound{native: &native}, nil
	}
	if service.providerLacksBoundary(ctx, thread, native, boundary) {
		return chatRewound{native: &native}, nil
	}
	var rejected *codex.RPCError
	if !errors.As(err, &rejected) {
		return chatRewound{}, err
	}
	// Older Codex versions, and the threads they made, can only be copied.
	options.ResumeID, options.ForkID, options.BeforeTurnID = "", boundary.SessionID, boundary.NativeID
	opened, err := service.openCodexThread(ctx, host, launch, thread, options)
	if err != nil {
		return chatRewound{}, err
	}
	child := opened.Thread.ID
	if child == boundary.SessionID {
		return chatRewound{}, errors.New("Provider did not create a separate Chat")
	}
	return service.rewindCopy(ctx, thread, native, boundary, child, child, func() {
		if host, err := service.acquireCodexHost(context.Background(), launch); err == nil {
			host.discard(child)
			host.release()
		}
	})
}

// rewindCopy continues the Chat in a copy of its session that ends before the
// boundary, once the copy is known to hold exactly the kept messages.
func (service *ChatService) rewindCopy(ctx context.Context, thread c.ChatThread, native chatNativeSession, boundary chatEditBoundary, cursor, id string, discard func()) (chatRewound, error) {
	rewound, err := func() (chatRewound, error) {
		history, err := service.nativeChatHistory(ctx, thread, native)
		if err != nil {
			return chatRewound{}, err
		}
		end := boundaryIndex(history, boundary)
		if end < 0 {
			return chatRewound{}, rewindBoundaryUnavailable()
		}
		child, resume := native, *native.ResumeCursor
		resume.ThreadID = cursor
		child.ResumeCursor, child.NativeSessionID = &resume, id
		boundaries, err := service.verifyReplyFork(ctx, thread, child, history.messages[:end])
		return chatRewound{native: &child, copied: true, boundaries: boundaries, discard: discard}, err
	}()
	if err != nil {
		discard()
	}
	return rewound, err
}

func (service *ChatService) nativeChatHistory(ctx context.Context, thread c.ChatThread, native chatNativeSession) (historyTranscript, error) {
	id := native.NativeSessionID
	if id == "" {
		id = native.ResumeCursor.ThreadID
	}
	history, _, _, err := service.readProviderHistorySelection(ctx, c.ProviderHistoryRequest{WorktreeID: thread.WorktreeID, ProviderInstanceID: native.ProviderInstanceID, SessionKey: historyKey{id, native.account()}.encode()}, &native)
	return history, err
}

// boundaryIndex finds the user message a boundary stands before.
func boundaryIndex(history historyTranscript, boundary chatEditBoundary) int {
	return slices.IndexFunc(history.messages, func(row c.ChatMessage) bool {
		if row.Role != "user" {
			return false
		}
		if boundary.Provider == "codex" {
			return row.TurnID == boundary.NativeID
		}
		var at chatEditBoundary
		return json.Unmarshal(row.EditBoundary, &at) == nil && at.Kind == boundary.Kind && at.NativeID == boundary.NativeID
	})
}

// providerLacksBoundary tells whether the Provider already took the message
// back, as when the Runtime stopped before it could record that.
func (service *ChatService) providerLacksBoundary(ctx context.Context, thread c.ChatThread, native chatNativeSession, boundary chatEditBoundary) bool {
	history, err := service.nativeChatHistory(ctx, thread, native)
	return err == nil && len(history.messages) > 0 && boundaryIndex(history, boundary) < 0
}

// revert removes a message and everything after it from an OpenCode 2 session.
// The files its Agent changed stay as they are.
func (conn openCodeConnection) revert(ctx context.Context, id, message string) error {
	if !validOpenCodeID(id) {
		return errors.New("Invalid OpenCode session identity")
	}
	path := "/api/session/" + id + "/revert/"
	if _, err := conn.request(ctx, http.MethodPost, path+"stage", map[string]any{"messageID": message, "files": false}, nil); err != nil {
		return err
	}
	_, err := conn.request(ctx, http.MethodPost, path+"commit", nil, nil)
	return err
}

// commitRewind moves the message and everything after it out of the Chat,
// together with the session change that made the Provider forget them.
func (service *ChatService) commitRewind(ctx context.Context, id, operation string, op chatRewindOperation, message c.ChatMessage, rewound chatRewound) error {
	s := service.storage
	return s.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
		if thread.BranchOperationID != operation {
			return errors.New("The Chat changed while going back")
		}
		now := chatNow()
		kept, err := s.chatMessagesBeforeLocked(ctx, id, message.Ordinal)
		if err != nil {
			return err
		}
		kept = slices.DeleteFunc(kept, func(item c.ChatMessage) bool { return slices.Contains(thread.FailedComposerMessageIDs, item.ID) })
		if thread.LastAcceptedModelID, err = s.forkModelBaseline(ctx, thread, kept); err != nil {
			return err
		}
		if rewound.copied {
			for _, item := range kept {
				if item.Role != "user" || len(item.EditBoundary) == 0 {
					continue
				}
				var old chatEditBoundary
				_ = json.Unmarshal(item.EditBoundary, &old)
				item.EditBoundary = nil
				if next, ok := rewound.boundaries[old.Kind+old.NativeID]; ok {
					item.EditBoundary, _ = json.Marshal(next)
				}
				write.Messages = append(write.Messages, item)
			}
		}
		const replaced = `thread_id=?1 AND CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER)>=?2`
		for _, statement := range []string{
			`INSERT INTO chat_replaced_items(item_id,thread_id,operation_id,kind,snapshot_json,replaced_at)
			 SELECT 'agent:'||parent_thread_id||':'||agent_id,parent_thread_id,?3,'agent',snapshot_json,?4 FROM chat_provider_agents
			 WHERE parent_thread_id=?1 AND json_extract(snapshot_json,'$.originTurnId') IN
			 (SELECT json_extract(snapshot_json,'$.logicalTurnId') FROM chat_messages WHERE ` + replaced + `)
			 ON CONFLICT(item_id) DO UPDATE SET operation_id=excluded.operation_id,snapshot_json=excluded.snapshot_json,replaced_at=excluded.replaced_at`,
			`DELETE FROM chat_provider_agents WHERE parent_thread_id=?1 AND EXISTS
			 (SELECT 1 FROM chat_replaced_items r WHERE r.operation_id=?3 AND r.item_id='agent:'||parent_thread_id||':'||agent_id)`,
			`INSERT INTO chat_replaced_items(item_id,thread_id,operation_id,kind,snapshot_json,replaced_at)
			 SELECT message_id,thread_id,?3,'message',snapshot_json,?4 FROM chat_messages WHERE ` + replaced,
			`INSERT INTO chat_replaced_items(item_id,thread_id,operation_id,kind,snapshot_json,replaced_at)
			 SELECT activity_id,thread_id,?3,'activity',snapshot_json,?4 FROM chat_activities WHERE ` + replaced,
			`DELETE FROM chat_messages WHERE ` + replaced,
			`DELETE FROM chat_activities WHERE ` + replaced,
			// The Provider's transcript no longer adds to an imported Chat.
			`UPDATE provider_history_imports SET activated_at=?4 WHERE thread_id=?1 AND activated_at IS NULL`,
		} {
			// Each statement uses only some of the numbered values.
			args := []any{id, message.Ordinal, operation, now}
			for len(args) > 0 && !strings.Contains(statement, fmt.Sprintf("?%d", len(args))) {
				args = args[:len(args)-1]
			}
			if _, err := s.conn.ExecContext(ctx, statement, args...); err != nil {
				return err
			}
		}
		removed := func(messageID string) (bool, error) {
			item, err := s.chatMessageLocked(messageID)
			return item == nil, err
		}
		thread.FailedComposerMessageIDs = slices.DeleteFunc(thread.FailedComposerMessageIDs, func(messageID string) bool {
			gone, failed := removed(messageID)
			err = errors.Join(err, failed)
			return gone
		})
		// Their commands stay known, so a late retry is not sent again.
		for i := range thread.ComposerSubmissions {
			submission := &thread.ComposerSubmissions[i]
			gone, failed := removed(submission.MessageID)
			err = errors.Join(err, failed)
			if gone && submission.Recovery == "pending" {
				submission.Recovery = "retained"
			}
		}
		var title nativeChatTitleState
		if json.Unmarshal(thread.TitleRead, &title) == nil && title.MessageID != "" {
			gone, failed := removed(title.MessageID)
			err = errors.Join(err, failed)
			if gone {
				thread.TitleRead = nil
			}
		}
		if err != nil {
			return err
		}
		thread.MessageCount = len(kept)
		thread.Rewinds++
		thread.Status, thread.ActiveTurnID, thread.LatestTurn = "idle", nil, nil
		thread.TurnConfiguration, thread.Usage, thread.AgentTurn, thread.PendingPlanRequest = nil, nil, nil, nil
		thread.EditDraft = nil
		if op.Draft != nil {
			thread.Draft, thread.DraftDocument = op.Draft.Content, op.Draft.Document
			thread.DraftRevision++
		}
		if rewound.native == nil {
			_, err = s.conn.ExecContext(ctx, `DELETE FROM provider_sessions WHERE thread_id=?`, id)
			return err
		}
		native := *rewound.native
		native.UpdatedAt, native.Status, native.ActiveTurnID, native.LastError = now, "ready", "", ""
		raw, err := json.Marshal(native)
		if err != nil {
			return err
		}
		_, err = s.conn.ExecContext(ctx, `UPDATE provider_sessions SET snapshot_json=?,updated_at=? WHERE thread_id=?`, raw, now, id)
		return err
	})
}

func (s *SQLiteStorage) chatMessagesBeforeLocked(ctx context.Context, thread string, ordinal int) ([]c.ChatMessage, error) {
	rows, err := s.conn.QueryContext(ctx, `SELECT snapshot_json FROM chat_messages WHERE thread_id=? AND json_extract(snapshot_json,'$.ordinal')<? ORDER BY json_extract(snapshot_json,'$.ordinal')`, thread, ordinal)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var messages []c.ChatMessage
	for rows.Next() {
		var raw []byte
		var item c.ChatMessage
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, err
		}
		messages = append(messages, item)
	}
	return messages, rows.Err()
}

// rewindSubmission is the message an edit sends. Its identity comes from the
// operation, so finishing twice sends once.
func rewindSubmission(thread, operation string, op chatRewindOperation) c.ChatSendInput {
	return c.ChatSendInput{ThreadID: thread, CommandID: operation, MessageID: uuid.NewSHA1(uuid.MustParse(operation), []byte("edited-user-message")).String(),
		CreatedAt: op.CreatedAt, Content: op.Edit.Content, Document: op.Edit.Document, Mode: c.ChatSendQueue}
}

// finishRewind sends the replacement of an edit, or gives the Chat back.
func (service *ChatService) finishRewind(id, operation string) (*c.ChatThreadSnapshot, error) {
	service.storage.mu.Lock()
	thread, err := service.storage.chatThreadLocked(id)
	service.storage.mu.Unlock()
	if err != nil {
		return nil, err
	}
	var op chatRewindOperation
	if thread.BranchOperationID == operation {
		if err := json.Unmarshal(thread.BranchSubmission, &op); err != nil {
			return nil, err
		}
	}
	if op.Edit == nil {
		if err := service.abandonRewind(id, operation); err != nil {
			return nil, err
		}
		return service.readPresentedChat(id)
	}
	send := rewindSubmission(id, operation, op)
	if _, err := service.StartTurn(send); err != nil {
		// The conversation has gone back, so the new message stays in it.
		failure := service.storage.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
			if thread.BranchOperationID != operation {
				return nil
			}
			thread.BranchOperationID, thread.BranchSubmission = "", nil
			write.Messages = append(write.Messages, c.ChatMessage{ID: send.MessageID, ThreadID: id, Role: "user", Source: "user", Stream: "assistant", Ordinal: thread.NextOrdinal,
				Content: send.Content, Document: send.Document, Status: "failed", CreatedAt: send.CreatedAt, UpdatedAt: chatNow()})
			thread.MessageCount++
			thread.NextOrdinal++
			return nil
		})
		_, published := service.publish(id)
		if err := errors.Join(failure, published); err != nil {
			return nil, err
		}
		return nil, sshPromptError(c.ChatRewindSendFailed, err.Error())
	}
	return service.readPresentedChat(id)
}
