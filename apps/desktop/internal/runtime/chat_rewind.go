package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

// RemoteChatRewindCapability marks a Relay whose Chats can be taken back to
// before a message.
const RemoteChatRewindCapability = "chat-rewind"

// piRewindLimit leaves time for Pi's extensions, which can ask the user first.
const piRewindLimit = 5 * time.Minute

// chatRewind is a Chat going back to before one of its messages.
type chatRewind struct {
	operation string
	thread    c.ChatThread
	message   c.ChatMessage
	boundary  chatEditBoundary
	// execution keeps everything else out of the Chat meanwhile. It is never
	// stored: a Runtime that stops first leaves the Chat as it was.
	execution *chatExecution
	rewound   chatRewound
}

// chatRewound is where the Provider's conversation stands after a rewind.
type chatRewound struct {
	// native is nil when the Chat's next message starts a new session.
	native *chatNativeSession
	// moved finds the place of a kept message in the copy of the session where
	// the Chat continues, if it has one. It is nil in the same session.
	moved   func(chatEditBoundary) (chatEditBoundary, bool)
	discard func()
}

func rewindBoundaryUnavailable() error {
	return sshPromptError("CHAT_EDIT_BOUNDARY_UNAVAILABLE", "The Provider can't go back to this message.")
}

// RewindChat takes a Chat back to before one of the user's messages. The
// Provider goes back first. Then the messages leave the Chat in one write,
// together with the edited message that is sent or the Composer's new draft.
func (service *ChatService) RewindChat(ctx context.Context, input c.ChatRewindInput) (*c.ChatThreadSnapshot, error) {
	operation, err := uuid.Parse(input.OperationID)
	if err != nil || operation.String() != input.OperationID || input.ThreadID == "" || input.MessageID == "" {
		return nil, errors.New("invalid Chat rewind")
	}
	release, err := service.lockChatVersion(ctx, input.ThreadID)
	if err != nil {
		return nil, err
	}
	defer release()
	done, err := service.storage.chatRewound(input.ThreadID, input.OperationID)
	if err == nil && !done {
		// A rewind the client gave up on would leave the Provider and the Chat apart.
		err = service.rewindChat(context.WithoutCancel(ctx), input)
	}
	if err != nil {
		return nil, err
	}
	return service.readPresentedChat(input.ThreadID)
}

func (service *ChatService) rewindChat(ctx context.Context, input c.ChatRewindInput) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var send *c.ChatSendInput
	if input.Edit != nil {
		send = editedChatMessage(input)
	}
	if err := service.bringMovedSession(ctx, input.ThreadID); err != nil {
		return err
	}
	rewind, err := service.beginRewind(input, send, cancel)
	if err != nil {
		return err
	}
	defer service.releaseChat(rewind.execution)
	// An idle process has the conversation loaded as it was.
	service.releaseIdleProvider(input.ThreadID)
	if rewind.rewound, err = service.rewindProvider(ctx, *rewind); err != nil {
		return err
	}
	if send != nil {
		route, _ := ctx.Value(relayBrowserRouteKey{}).(c.BrowserAgentHost)
		_, err = service.startTurn(*send, route, nil, rewind)
	} else {
		err = service.returnToComposer(rewind)
	}
	if err != nil && rewind.rewound.discard != nil {
		// Nothing owns the copy if the Chat did not move to it.
		if moved, unknown := service.storage.chatRewound(input.ThreadID, input.OperationID); unknown == nil && !moved {
			rewind.rewound.discard()
		}
	}
	return err
}

// chatRewound tells whether the operation already took the messages out of the
// Chat. It always takes at least the selected one.
func (s *SQLiteStorage) chatRewound(thread, operation string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var done bool
	err := s.conn.QueryRowContext(context.Background(), `SELECT EXISTS(SELECT 1 FROM chat_replaced_items WHERE thread_id=? AND operation_id=?)`, thread, operation).Scan(&done)
	return done, err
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
	kinds := map[string][]string{"codex": {"before-turn"}, "opencode": {"before-message"}, "claude": {"through-message", "before-message"}, "pi": {"before-entry"}, "antigravity": {"through-message"}, "grok": {"before-prompt"}}[boundary.Provider]
	if kinds == nil || boundary.SourceThreadID != thread.ID || boundary.SessionID == "" ||
		boundary.Kind != "empty" && (!slices.Contains(kinds, boundary.Kind) || boundary.NativeID == "") {
		return nil, boundary, rewindBoundaryUnavailable()
	}
	return message, boundary, nil
}

// beginRewind keeps the Chat for a rewind it can make. Nothing is taken back
// for an edited message that could not be sent after.
func (service *ChatService) beginRewind(input c.ChatRewindInput, send *c.ChatSendInput, cancel context.CancelFunc) (*chatRewind, error) {
	snapshot, err := service.storage.ReadChatSnapshot(input.ThreadID, 1, nil)
	if err != nil {
		return nil, err
	}
	if snapshot.Thread.IsSideChat() {
		return nil, sshPromptError("CHAT_SIDE_UNSUPPORTED", "Messages in a side chat can't be edited or forked.")
	}
	if send != nil {
		if core.ChatMessageTooLong(send.Content) || !hasChatSubmissionContent(send.Content, send.Document) {
			return nil, errors.New("empty or oversized Chat edit")
		}
		if _, err := chatProviderPrompt(*send, nil, c.ProviderInstanceConfig{}); err != nil {
			return nil, err
		}
		if err := service.checkChatSend(&snapshot.Thread, *send); err != nil {
			return nil, err
		}
		if _, err := service.resolveChatLaunch(snapshot.Thread); err != nil {
			return nil, err
		}
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	service.storage.mu.Lock()
	defer service.storage.mu.Unlock()
	thread, err := service.storage.chatThreadLocked(input.ThreadID)
	if err != nil {
		return nil, err
	}
	if thread.ArchivedAt != nil {
		return nil, sshPromptError("CHAT_ARCHIVED", "Restore the Chat before editing it.")
	}
	_, waiting := thread.AgentTurnState()
	if chatVersionBusy(thread) || waiting || len(snapshot.PendingInteractions) > 0 || len(thread.PlanExecution) > 0 || service.storage.resending[thread.ID] != "" {
		return nil, sshPromptError("CHAT_THREAD_BUSY", "Stop the current Turn before editing a message.")
	}
	message, boundary, err := service.storage.rewindableMessageLocked(thread, input.MessageID)
	if err != nil {
		return nil, err
	}
	execution, err := service.holdChatLocked(*thread, input.OperationID, cancel)
	if err != nil {
		return nil, err
	}
	execution.rewinding = true
	return &chatRewind{operation: input.OperationID, thread: *thread, message: *message, boundary: boundary, execution: execution}, nil
}

// holdChatLocked keeps a Chat for work that is not a Turn, whose dialogs reach
// the user through the execution. Hand it to releaseChat in the end.
func (service *ChatService) holdChatLocked(thread c.ChatThread, operation string, cancel context.CancelFunc) (*chatExecution, error) {
	if service.closed || service.live[thread.ID] != nil {
		return nil, sshPromptError("CHAT_THREAD_BUSY", "Wait until the Chat finishes its current work.")
	}
	execution := &chatExecution{actionQuestions: true, cancel: cancel, done: make(chan struct{}), input: c.ChatSendInput{ThreadID: thread.ID}, logicalTurn: operation, worktreeID: thread.WorktreeID}
	if thread.ProviderInstanceID != nil {
		execution.providerInstanceID = *thread.ProviderInstanceID
	}
	_ = json.Unmarshal(thread.ProviderAccountID, &execution.providerAccountID)
	service.beginWorkLocked(thread.ID, execution)
	return execution, nil
}

// working tells whether anything runs in a Chat, a Turn or other work.
func (service *ChatService) working(id string) bool {
	service.mu.Lock()
	defer service.mu.Unlock()
	return service.live[id] != nil
}

// releaseChat ends a hold, unless a Turn has taken its place.
func (service *ChatService) releaseChat(execution *chatExecution) {
	service.releaseExecution(execution.input.ThreadID, execution)
	close(execution.done)
}

// rewindProvider takes the Provider's conversation back to the boundary, in
// the same session wherever the Provider can.
func (service *ChatService) rewindProvider(ctx context.Context, rewind chatRewind) (chatRewound, error) {
	thread, boundary := rewind.thread, rewind.boundary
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
		timeout = piRewindLimit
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
		return rewindClaude(*native, rewind.message.ID, boundary, env, home, worktree.Path)
	case "codex":
		return service.rewindCodex(ctx, thread, *native, boundary)
	case "pi":
		cursor, id, err := service.forkHeldPi(ctx, rewind.execution, thread, owned, worktree.Path, env, *native, boundary)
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
			service.discardSideSession(owned, worktree.Path, env, home, "opencode", child)
		})
	case "antigravity":
		return service.rewindAntigravity(ctx, thread, *native, owned, env, home, boundary)
	case "grok":
		return rewindGrok(ctx, *native, owned, env, boundary)
	}
	return chatRewound{}, rewindBoundaryUnavailable()
}

// rewindClaude leaves the session as it is: Claude drops the later messages
// when it resumes for the next one. It cannot find a message from before a
// compaction then, so the Chat continues in a copy of the session as it was at
// that message.
func rewindClaude(native chatNativeSession, message string, boundary chatEditBoundary, env map[string]string, home, cwd string) (chatRewound, error) {
	reply := boundary.NativeID
	if boundary.Kind != "through-message" {
		reply = "" // Claude had yet to reply to anything.
	}
	native.ClaudeRewind, native.LastAssistantUUID = reply, reply
	file := claudeSessionFile(env, home, cwd, boundary.SessionID)
	if file == "" {
		if reply == "" {
			return chatRewound{}, rewindBoundaryUnavailable()
		}
		// Claude looks for the reply itself. Without it, or without the session,
		// the Chat starts over from its own messages.
		return chatRewound{native: &native}, nil
	}
	transcript, err := os.ReadFile(file)
	if err != nil {
		return chatRewound{}, err
	}
	kept, end, compacted := claudeEntryBefore(transcript, message, reply)
	if end == 0 {
		return chatRewound{}, rewindBoundaryUnavailable()
	}
	native.ClaudeRewind = kept
	if !compacted {
		return chatRewound{native: &native}, nil
	}
	id, cursor := uuid.NewString(), *native.ResumeCursor
	cursor.ThreadID = id
	native.NativeSessionID, native.ResumeCursor, native.ClaudeRewind = id, &cursor, ""
	path := filepath.Join(filepath.Dir(file), id+".jsonl")
	discard := func() { _ = os.Remove(path) }
	session := func(id string) []byte { return []byte(`"sessionId":"` + id + `"`) }
	copied := bytes.ReplaceAll(transcript[:end], session(boundary.SessionID), session(id))
	// Claude resumes the branch named last, so far one from before this message,
	// which the Chat may have taken back.
	copied = fmt.Appendf(copied, `{"type":"last-prompt","leafUuid":%q,"sessionId":%q}`+"\n", kept, id)
	if err := os.WriteFile(path, copied, 0o600); err != nil {
		discard()
		return chatRewound{}, err
	}
	moved := func(at chatEditBoundary) (chatEditBoundary, bool) {
		ours := at.SessionID == boundary.SessionID
		at.SessionID = id
		return at, ours
	}
	return chatRewound{native: &native, moved: moved, discard: discard}, nil
}

// claudeEntry is a line of the transcript Claude keeps for a session.
type claudeEntry struct{ Type, Subtype, UUID, ParentUUID string }

// claudeEntryBefore finds what Claude had last when it got a message: its
// reply, or a message it was stopped from answering. end is where that entry
// ends in the transcript, which Claude may have compacted later.
func claudeEntryBefore(transcript []byte, message, reply string) (kept string, end int, compacted bool) {
	entries, ends, offset, compaction := map[string]claudeEntry{}, map[string]int{}, 0, 0
	for line := range bytes.Lines(transcript) {
		offset += len(line)
		var entry claudeEntry
		if json.Unmarshal(line, &entry) != nil || entry.UUID == "" {
			continue
		}
		entries[entry.UUID], ends[entry.UUID] = entry, offset
		if entry.Subtype == "compact_boundary" {
			compaction = offset
		}
	}
	kept = reply
	at := entries[message]
	for range entries {
		at = entries[at.ParentUUID]
		if at.Type == "user" || at.Type == "assistant" {
			kept = at.UUID
			break
		}
	}
	return kept, ends[kept], compaction > ends[kept]
}

// passClaudeRewind lets Claude resume the whole session again once it has a
// later message of the Chat. Claude saves a message before it replies, so one
// whose reply was stopped is there too, and going back again would lose it.
func (s *SQLiteStorage) passClaudeRewind(ctx context.Context, native *chatNativeSession, env map[string]string, home string) error {
	if native.ClaudeRewind == "" {
		return nil
	}
	file := claudeSessionFile(env, home, native.CWD, native.ResumeCursor.ThreadID)
	if file == "" {
		return nil
	}
	transcript, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var later []string
	_, transcript, _ = bytes.Cut(transcript, []byte(`"uuid":"`+native.ClaudeRewind+`"`))
	for line := range bytes.Lines(transcript) {
		var entry claudeEntry
		if json.Unmarshal(line, &entry) == nil && entry.Type == "user" {
			later = append(later, entry.UUID)
		}
	}
	messages, _ := json.Marshal(later)
	s.mu.Lock()
	defer s.mu.Unlock()
	result, err := s.conn.ExecContext(ctx, `UPDATE provider_sessions SET snapshot_json=json_remove(snapshot_json,'$.claudeRewind')
 WHERE thread_id=?1 AND json_extract(snapshot_json,'$.claudeRewind')=?2 AND EXISTS
 (SELECT 1 FROM chat_messages WHERE thread_id=?1 AND message_id IN (SELECT value FROM json_each(?3)))`, native.ThreadID, native.ClaudeRewind, messages)
	if err != nil {
		return err
	}
	if passed, err := result.RowsAffected(); err != nil || passed == 0 {
		return err
	}
	native.ClaudeRewind = ""
	return nil
}

func (service *ChatService) rewindCodex(ctx context.Context, thread c.ChatThread, native chatNativeSession, boundary chatEditBoundary) (chatRewound, error) {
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
		moved := func(at chatEditBoundary) (chatEditBoundary, bool) {
			next, ok := boundaries[at.Kind+at.NativeID]
			return next, ok
		}
		return chatRewound{native: &child, moved: moved, discard: discard}, err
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
	// It may have done so just as the time for it ran out.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	history, err := service.nativeChatHistory(ctx, thread, native)
	return err == nil && len(history.messages) > 0 && boundaryIndex(history, boundary) < 0
}

// revert removes a message and everything after it from an OpenCode 2 session.
// The files its Agent changed stay as they are.
func (conn openCodeConnection) revert(ctx context.Context, id, message string) error {
	if !validOpenCodeID(id) {
		return errors.New("Invalid OpenCode session identity")
	}
	path := "/api/session/" + id + "/revert"
	if _, err := conn.request(ctx, http.MethodPost, path+"/stage", map[string]any{"messageID": message, "files": false}, nil); err != nil {
		// Only the answer may be lost. Left staged, the revert would still happen.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_, _ = conn.request(ctx, http.MethodDelete, path, nil, nil)
		return err
	}
	// Should this fail, OpenCode commits the revert when the next message comes.
	_, _ = conn.request(ctx, http.MethodPost, path+"/commit", nil, nil)
	return nil
}

// takeBackLocked moves the message and everything after it out of the Chat,
// together with the session change that made the Provider forget them.
func (s *SQLiteStorage) takeBackLocked(thread *c.ChatThread, write *chatWrite, rewind *chatRewind) error {
	ctx, id, message, rewound := context.Background(), thread.ID, rewind.message, rewind.rewound
	now := chatNow()
	kept, err := s.chatMessagesBeforeLocked(ctx, id, message.Ordinal)
	if err != nil {
		return err
	}
	kept = slices.DeleteFunc(kept, func(item c.ChatMessage) bool { return slices.Contains(thread.FailedComposerMessageIDs, item.ID) })
	if thread.LastAcceptedModelID, err = s.forkModelBaseline(ctx, thread, kept); err != nil {
		return err
	}
	thread.LastAcceptedProviderID = acceptedChatProvider(kept)
	if rewound.moved != nil {
		for _, item := range kept {
			if item.Role != "user" || len(item.EditBoundary) == 0 {
				continue
			}
			var at chatEditBoundary
			_ = json.Unmarshal(item.EditBoundary, &at)
			item.EditBoundary = nil
			if next, ok := rewound.moved(at); ok {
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
		args := []any{id, message.Ordinal, rewind.operation, now}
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
	thread.PlanHandOff, thread.SkippedPlan = nil, nil
	thread.EditDraft = nil
	// A copy the Chat moves to replaces the session, as a new one does.
	current, err := s.readChatNativeSessionLocked(id)
	if err != nil {
		return err
	}
	replacedSession := rewound.native == nil || current == nil || current.ResumeCursor == nil || rewound.native.ResumeCursor == nil || current.ResumeCursor.ThreadID != rewound.native.ResumeCursor.ThreadID
	if err := s.divergeSessionsLocked(id, message.Ordinal, replacedSession); err != nil {
		return err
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

// editedChatMessage is the message an edit sends, an ordinary one in every
// other way.
func editedChatMessage(input c.ChatRewindInput) *c.ChatSendInput {
	content, document := input.Edit.Content, withoutChatPlan(input.Edit.Document)
	send := &c.ChatSendInput{ThreadID: input.ThreadID, CommandID: input.OperationID, MessageID: uuid.NewString(), CreatedAt: chatNow(), Mode: c.ChatSendDirect}
	send.Content = strings.TrimSpace(content)
	send.Document = core.TrimChatDocument(content, send.Content, document)
	send.ComposerDraft = &struct {
		Text     string          `json:"text"`
		Document json.RawMessage `json:"document,omitempty"`
	}{}
	send.ComposerDraft.Text, send.ComposerDraft.Document = core.FoldChatPastes(content, document)
	return send
}

// returnToComposer ends a rewind with its message as the Composer's draft.
func (service *ChatService) returnToComposer(rewind *chatRewind) error {
	id := rewind.thread.ID
	text, document := core.FoldChatPastes(rewind.message.Content, withoutChatPlan(rewind.message.Document))
	text, _, _ = core.ChatUserContent(text)
	if err := service.storage.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
		thread.Draft, thread.DraftDocument = text, document
		thread.DraftRevision++
		return service.storage.takeBackLocked(thread, write, rewind)
	}); err != nil {
		return err
	}
	service.navigationCompletions.Delete(id)
	_, err := service.publish(id)
	return err
}
