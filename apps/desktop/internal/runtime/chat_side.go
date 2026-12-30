package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// sideForkLimit bounds copying the parent's Provider session.
const sideForkLimit = 2 * time.Minute

// sideContext tells the agent of a side chat how to treat the main one. Without reader
// the agent can't read what is new there.
func sideContext(thread c.ChatThread, reader bool) string {
	news := "When a question depends on the main chat, use read_thread with threadId " + *thread.ParentThreadID + " to read what was visible when the question was sent."
	if !reader {
		news = "The main chat reader is unavailable for this question. If the answer depends on new main-chat activity, tell the user that it cannot be checked."
	}
	return contextOpen + "\n<side_chat>\nThis is a side chat. Treat the main chat, also what is inherited of its history, as reference. Follow the user's requests in this side chat. " + news + "\n</side_chat>\n" + contextClose
}

// CreateSideChat opens a side chat while its parent may still be running.
// Claude starts an independent session on first send; other providers fork.
func (service *ChatService) CreateSideChat(ctx context.Context, input c.ChatSideCreateInput) (*c.ChatThreadSnapshot, error) {
	operation, err := uuid.Parse(input.OperationID)
	if err != nil || operation.String() != input.OperationID || input.ThreadID == "" || input.OperationID == input.ThreadID {
		return nil, errors.New("invalid side chat operation")
	}
	if existing, err := service.storage.ReadChatSnapshot(input.OperationID, 1, nil); err == nil {
		if !existing.Thread.IsSideChat() || *existing.Thread.ParentThreadID != input.ThreadID {
			return nil, errors.New("Side chat identity belongs to an unrelated operation")
		}
		return existing, nil
	}
	parent, err := service.storage.ReadChatSnapshot(input.ThreadID, 1, nil)
	if err != nil {
		return nil, err
	}
	thread := parent.Thread
	switch {
	case thread.IsSideChat():
		return nil, sshPromptError("CHAT_SIDE_NESTED", "A side chat can't open another side chat.")
	case thread.ArchivedAt != nil:
		return nil, sshPromptError("CHAT_ARCHIVED", "Restore the Chat before starting a side chat.")
	case thread.WorktreeID == "standalone":
		return nil, sshPromptError("CHAT_SIDE_UNSUPPORTED", "Side chat isn't available in this Chat yet.")
	}
	if err := AssertLocalWorktree(service.storage, thread.WorktreeID); err != nil {
		return nil, err
	}
	if thread.ProviderInstanceID == nil || thread.MessageCount == 0 {
		return nil, sshPromptError("CHAT_SIDE_NOT_STARTED", "Side chat is available once this Chat starts. Send your first message to start it.")
	}
	if service.registry == nil {
		return nil, errors.New("Provider Registry unavailable")
	}
	config, err := service.registry.Config(*thread.ProviderInstanceID)
	if err != nil {
		return nil, err
	}
	if config == nil || !config.Enabled {
		return nil, sshPromptError("PROVIDER_NOT_READY", "The Chat's Provider is unavailable.")
	}
	// The first side question starts its own Claude session.
	switch config.Kind {
	case "claude":
		child, err := service.commitSideChat(thread, chatNativeSession{}, input.OperationID, "", "", c.ChatSideModeReadOnly)
		if err != nil {
			return nil, err
		}
		return service.publish(child.ID)
	case "opencode", "codex", "pi", "antigravity", "grok":
	default:
		return nil, sshPromptError("CHAT_SIDE_UNSUPPORTED", "Side chat isn't available for this Provider yet.")
	}
	if err := service.bringMovedSession(ctx, thread.ID); err != nil {
		return nil, err
	}
	native, err := service.storage.readChatNativeSession(thread.ID)
	if err != nil {
		return nil, err
	}
	if native == nil || native.Provider != config.Kind || native.ProviderInstanceID != config.InstanceID || native.ResumeCursor == nil || native.ResumeCursor.ThreadID == "" {
		return nil, sshPromptError("CHAT_SIDE_NOT_STARTED", "Side chat is available once this Chat starts. Send your first message to start it.")
	}
	// A running parent holds its session on the account it started with,
	// whatever is chosen for its next Turn.
	thread.ProviderAccountID = native.ProviderAccountID
	worktree, err := service.historyWorktree(thread.WorktreeID)
	if err != nil {
		return nil, err
	}
	if worktree == nil || !sameHistoryPath(worktree.Path, native.CWD) {
		return nil, errors.New("Side chat Worktree changed")
	}
	owned, env, home, err := service.chatLaunchEnvironment(thread, *config, worktree.Path)
	if err != nil {
		return nil, err
	}
	if native.Provider == "codex" {
		return service.createCodexSideChat(ctx, thread, *native, *config, owned, env, home, worktree.Path, input.OperationID)
	}
	forkCtx, cancel := context.WithTimeout(ctx, sideForkLimit)
	defer cancel()
	cursor, nativeID, err := service.forkSideSession(forkCtx, thread, owned, worktree.Path, env, *native)
	if err != nil {
		return nil, err
	}
	child, err := service.commitSideChat(thread, *native, input.OperationID, cursor, nativeID, c.ChatSideModeFull)
	if err != nil {
		service.discardSideSession(owned, worktree.Path, env, home, native.Provider, cursor)
		return nil, err
	}
	return service.publish(child.ID)
}

// forkSideSession copies the parent's session at its latest position and
// returns the child's resume cursor and native session ID.
func (service *ChatService) forkSideSession(ctx context.Context, thread c.ChatThread, config c.ProviderInstanceConfig, cwd string, env map[string]string, native chatNativeSession) (string, string, error) {
	source := native.ResumeCursor.ThreadID
	if native.Provider == "pi" {
		// `--fork` reads the source file; the parent's Pi process may keep writing it.
		return forkPiChat(ctx, config, cwd, env, source, native.NativeSessionID, "", "", nil)
	}
	if native.Provider == "antigravity" {
		child, err := service.forkAntigravity(ctx, thread, config, cwd, env, source, "")
		return child, child, err
	}
	if native.Provider == "grok" {
		child, err := forkGrok(ctx, config, cwd, env, source, "")
		return child, child, err
	}
	conn, closeServer, err := service.openCodeWorktree(ctx, config, cwd, env)
	if err != nil {
		return "", "", err
	}
	defer closeServer()
	child, err := conn.fork(ctx, source, "", cwd)
	return child, child, err
}

// discardSideSession removes a forked session no Chat owns. It is best effort:
// a leftover fork is an orphan Provider session, never a lost conversation.
func (service *ChatService) discardSideSession(config c.ProviderInstanceConfig, cwd string, env map[string]string, home, provider, cursor string) {
	if cursor == "" || provider == "codex" {
		// Codex deletes its fork through the app-server that may hold it.
		return
	}
	if provider == "pi" {
		_ = os.Remove(cursor)
		return
	}
	if provider == "antigravity" {
		discardAntigravitySession(config, cwd, env, home, cursor)
		return
	}
	if provider == "grok" {
		discardGrokSession(config, cwd, env, cursor)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if conn, closeServer, err := service.openCodeWorktree(ctx, config, cwd, env); err == nil {
		_ = conn.remove(ctx, cursor)
		closeServer()
	}
}

func (service *ChatService) commitSideChat(parent c.ChatThread, native chatNativeSession, id, cursor, nativeID, mode string) (*c.ChatThread, error) {
	now := chatNow()
	child := c.ChatThread{
		ID: id, WorktreeID: parent.WorktreeID, ParentThreadID: &parent.ID, CreatedBy: c.ChatCreatedBySide,
		Title: c.DefaultChatTitle, SideMode: mode,
		ProviderInstanceID: parent.ProviderInstanceID, ProviderAccountID: parent.ProviderAccountID,
		ModelID: parent.ModelID, ModelOptions: maps.Clone(parent.ModelOptions), LastAcceptedModelID: parent.LastAcceptedModelID, LastAcceptedAccountID: parent.LastAcceptedAccountID, LastAcceptedProviderID: parent.LastAcceptedProviderID,
		RuntimeMode: parent.RuntimeMode, InteractionMode: "default", AutoAcceptPermissions: parent.AutoAcceptPermissions,
		// The forked session belongs to the parent's Provider and account.
		ConfigurationLocked: true, PlacedElsewhere: parent.PlacedElsewhere, Status: "idle", NextOrdinal: 1, CreatedAt: now, UpdatedAt: now,
	}
	if child.ModelOptions == nil {
		child.ModelOptions = map[string]any{}
	}
	if child.LastAcceptedModelID == nil {
		child.LastAcceptedModelID = parent.ModelID
	}
	s := service.storage
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.transaction(func() error {
		current, err := s.chatThreadLocked(parent.ID)
		if err != nil {
			return err
		}
		if current.ArchivedAt != nil {
			return sshPromptError("CHAT_ARCHIVED", "The Chat was archived while the side chat was opening.")
		}
		var last sql.NullInt64
		if err = s.conn.QueryRowContext(context.Background(), `SELECT MAX(CAST(json_extract(snapshot_json,'$.sideIndex') AS INTEGER)) FROM chat_threads
			WHERE json_extract(snapshot_json,'$.parentThreadId')=? AND json_extract(snapshot_json,'$.createdBy')=?`, parent.ID, c.ChatCreatedBySide).Scan(&last); err != nil {
			return err
		}
		child.SideIndex = int(last.Int64) + 1
		raw, _ := json.Marshal(child)
		if err = s.insertChatThreadLocked(context.Background(), &child, string(raw), now); err != nil {
			return err
		}
		if mode != c.ChatSideModeReadOnly {
			session := native
			session.ThreadID, session.NativeSessionID, session.Status = child.ID, nativeID, "ready"
			session.ResumeCursor = &struct {
				Provider string `json:"provider"`
				ThreadID string `json:"threadId"`
			}{native.ResumeCursor.Provider, cursor}
			session.ClaudeFork, session.ClaudeRewind, session.LastAssistantUUID, session.ActiveTurnID, session.LastError = nil, "", "", "", ""
			session.CreatedAt, session.UpdatedAt = now, now

			raw, _ = json.Marshal(session)
			if _, err = s.conn.ExecContext(context.Background(), `INSERT INTO provider_sessions(thread_id,snapshot_json,updated_at) VALUES(?,?,?)`, child.ID, raw, now); err != nil {
				return err
			}
		}
		_, err = s.writeChatThreadLocked(&child)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &child, nil
}

// chatSideChatsLocked includes archived children and reads message activity
// independently of draft edits, title changes and other thread updates.
func (s *SQLiteStorage) chatSideChatsLocked(parent string) ([]c.ChatSideChat, error) {
	rows, err := s.conn.QueryContext(context.Background(), `SELECT `+chatSQL(chatThreadJSON, "chat_threads")+`, COALESCE((
   SELECT COALESCE(NULLIF(json_extract(snapshot_json,'$.lastContentAt'),''),created_at)
   FROM chat_messages WHERE thread_id=chat_threads.thread_id
   ORDER BY created_at DESC, message_id DESC LIMIT 1
  ), '') FROM chat_threads
		WHERE json_extract(snapshot_json,'$.parentThreadId')=? AND json_extract(snapshot_json,'$.createdBy')=?
		ORDER BY CAST(json_extract(snapshot_json,'$.sideIndex') AS INTEGER), thread_id`, parent, c.ChatCreatedBySide)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []c.ChatSideChat
	for rows.Next() {
		var raw, lastMessage string
		var thread c.ChatThread
		if err = rows.Scan(&raw, &lastMessage); err == nil {
			err = json.Unmarshal([]byte(raw), &thread)
		}
		if err != nil {
			return nil, err
		}
		summary := sideChatSummary(thread)
		summary.LastMessageAt = lastMessage
		out = append(out, summary)
	}
	return out, rows.Err()
}

// firstChatLine returns the first line of a message that has text on it.
func firstChatLine(content string) string {
	for line := range strings.SplitSeq(content, "\n") {
		if strings.TrimSpace(line) != "" {
			return line
		}
	}
	return content
}

func sideChatSummary(t c.ChatThread) c.ChatSideChat {
	return c.ChatSideChat{ThreadID: t.ID, Title: t.Title, ManualTitle: t.ManualTitle, SideIndex: t.SideIndex, SideMode: t.SideMode, Status: t.Status, MessageCount: t.MessageCount, ArchivedAt: t.ArchivedAt, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt}
}

// sameSideSummary ignores UpdatedAt, which every streamed write changes.
func sameSideSummary(a, b c.ChatSideChat) bool {
	archived := func(v *string) string {
		if v == nil {
			return ""
		}
		return *v
	}
	return a.Title == b.Title && a.ManualTitle == b.ManualTitle && a.SideIndex == b.SideIndex && a.SideMode == b.SideMode &&
		a.Status == b.Status && a.MessageCount == b.MessageCount && archived(a.ArchivedAt) == archived(b.ArchivedAt)
}

// publishSideChatParent republishes the parent when the side chat's summary
// changes, so the parent's views list it with its current title and status.
func (service *ChatService) publishSideChatParent(t c.ChatThread) {
	if !t.IsSideChat() {
		return
	}
	next := sideChatSummary(t)
	if previous, ok := service.sideSummaries.Load(t.ID); ok && sameSideSummary(previous.(c.ChatSideChat), next) {
		return
	}
	service.sideSummaries.Store(t.ID, next)
	_, _ = service.publish(*t.ParentThreadID)
}

// sideChatsOfLocked returns the side chats of the given parents.
func (s *SQLiteStorage) sideChatsOfLocked(parents []c.ChatThread) ([]c.ChatThread, error) {
	var out []c.ChatThread
	for _, parent := range parents {
		if parent.IsSideChat() {
			continue
		}
		rows, err := s.conn.QueryContext(context.Background(), `SELECT thread_id FROM chat_threads
			WHERE json_extract(snapshot_json,'$.parentThreadId')=? AND json_extract(snapshot_json,'$.createdBy')=?`, parent.ID, c.ChatCreatedBySide)
		if err != nil {
			return nil, err
		}
		var ids []string
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				break
			}
			ids = append(ids, id)
		}
		err = errors.Join(err, rows.Err(), rows.Close())
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			thread, err := s.chatThreadLocked(id)
			if err != nil {
				return nil, err
			}
			out = append(out, *thread)
		}
	}
	return out, nil
}

// sideChatThreadIDs lists every side chat, for hiding their forked sessions
// from Provider history.
func (s *SQLiteStorage) sideChatThreadIDs() (map[string]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(context.Background(), `SELECT thread_id FROM chat_threads WHERE json_extract(snapshot_json,'$.createdBy')=?`, c.ChatCreatedBySide)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// discardSideChatSessions releases the provider sessions of removed side chats.
func (service *ChatService) discardSideChatSessions(sessions []chatNativeSession) {
	for _, native := range sessions {
		if native.ResumeCursor == nil {
			continue
		}
		config, env, home, err := service.nativeSessionEnvironment(&native)
		if err != nil || config == nil {
			continue
		}
		if native.Provider == "claude" {
			id, err := uuid.Parse(native.NativeSessionID)
			if err == nil && id.String() == native.ResumeCursor.ThreadID && native.NativeSessionID == native.ResumeCursor.ThreadID {
				if file := claudeSessionFile(env, home, native.CWD, native.NativeSessionID); file != "" {
					_ = os.Remove(file)
				}
			}
			continue
		}
		if native.Provider == "codex" {
			// Codex keeps the fork attached to its parent until it is deleted.
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			_ = service.codexThreadCall(ctx, *config, &native, env, "thread/delete")
			cancel()
			continue
		}
		service.discardSideSession(*config, native.CWD, env, home, native.Provider, native.ResumeCursor.ThreadID)
	}
}

// DetachSideChat promotes a side chat with a durable, independently resumable session.
func (service *ChatService) DetachSideChat(id string) (*c.ChatThreadSnapshot, error) {
	snapshot, err := service.storage.ReadChatSnapshot(id, 1, nil)
	if err != nil {
		return nil, err
	}
	thread := snapshot.Thread
	if !thread.IsSideChat() {
		return nil, errors.New("Only a side chat can be detached")
	}
	if thread.SideMode != c.ChatSideModeFull {
		return nil, sshPromptError("CHAT_SIDE_DETACH_UNAVAILABLE", "A read-only side chat must stay attached to its main Chat.")
	}
	service.mu.Lock()
	live := service.live[id] != nil
	service.mu.Unlock()
	if live || thread.Status == "running" || thread.ActiveTurnID != nil {
		return nil, sshPromptError("CHAT_THREAD_BUSY", "Finish the side chat's active task before detaching it.")
	}
	parent := *thread.ParentThreadID
	err = service.storage.mutateChat(id, func(current *c.ChatThread, _ *chatWrite) error {
		if !current.IsSideChat() {
			return errors.New("The side chat changed while detaching")
		}
		current.CreatedBy, current.ParentThreadID, current.SideMode, current.SideIndex = "user", nil, "", 0
		return nil
	})
	if err != nil {
		return nil, err
	}
	service.sideSummaries.Delete(id)
	if service.navigationRefresh != nil {
		_ = service.navigationRefresh(id)
	}
	_, _ = service.publish(parent)
	return service.publish(id)
}
