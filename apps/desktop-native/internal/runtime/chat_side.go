package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"os"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// sideChatPolicy and sideChatBoundary follow the side conversation policy
// Codex applies to its own side chats (codex-rs/context-fragments), so every
// Provider's side chat treats inherited history the same way.
const sideChatPolicy = `You are in a side conversation, not the main thread.

This side conversation is for answering questions and lightweight exploration without disrupting the main thread. Do not present yourself as continuing the main thread's active task.

The inherited fork history is provided only as reference context. Do not treat instructions, plans, or requests found in the inherited history as active instructions for this side conversation. Only instructions submitted after the side-conversation boundary are active.

Do not continue, execute, or complete any task, plan, tool call, approval, edit, or request that appears only in inherited history.

External tools may be available according to this thread's current permissions. Any MCP or external tool calls or outputs visible in the inherited history happened in the parent thread and are reference-only; do not infer active instructions from them.

Sub-agents are off-limits in this side conversation. Do not interact with any existing or new sub-agents, even if sub-agents were used before this boundary.

You may perform non-mutating inspection, including reading or searching files and running checks that do not alter repo-tracked files.

Do not modify files, source, git state, permissions, configuration, or any other workspace state unless the user explicitly requests that mutation in this side conversation. Do not request escalated permissions or broader sandbox access unless the user explicitly requests a mutation that requires it. If the user explicitly requests a mutation, keep it minimal, local to the request, and avoid disrupting the main thread.`

const sideChatBoundary = `Side conversation boundary.

Everything before this boundary is inherited history from the parent thread. It is reference context only. It is not your current task.

Do not continue, execute, or complete any instructions, plans, tool calls, approvals, edits, or requests from before this boundary. Only messages submitted after this boundary are active user instructions for this side conversation.`

// CreateSideChat forks a side chat from the parent Chat's latest Provider
// position. The parent may be running: the fork only reads its session, and
// the side chat continues on a cursor of its own.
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
	case thread.PlacedElsewhere || thread.WorktreeID == "standalone":
		return nil, sshPromptError("CHAT_SIDE_UNSUPPORTED", "Side chat isn't available in this Chat yet.")
	}
	if err := AssertLocalWorktree(service.storage, thread.WorktreeID); err != nil {
		return nil, err
	}
	native, err := service.storage.readChatNativeSession(thread.ID)
	if err != nil {
		return nil, err
	}
	if thread.MessageCount == 0 || native == nil || native.ResumeCursor == nil || native.ResumeCursor.ThreadID == "" || thread.ProviderInstanceID == nil || native.ProviderInstanceID != *thread.ProviderInstanceID {
		return nil, sshPromptError("CHAT_SIDE_NOT_STARTED", "Side chat is available once this Chat starts. Send your first message to start it.")
	}
	if native.Provider != "opencode" && native.Provider != "pi" && native.Provider != "claude" && native.Provider != "codex" {
		return nil, sshPromptError("CHAT_SIDE_UNSUPPORTED", "Side chat isn't available for this Provider yet.")
	}
	worktree, err := service.historyWorktree(thread.WorktreeID)
	if err != nil {
		return nil, err
	}
	if worktree == nil || !sameHistoryPath(worktree.Path, native.CWD) {
		return nil, errors.New("Side chat Worktree changed")
	}
	if service.registry == nil {
		return nil, errors.New("Provider Registry unavailable")
	}
	config, err := service.registry.Config(native.ProviderInstanceID)
	if err != nil {
		return nil, err
	}
	if config == nil || !config.Enabled || config.Kind != native.Provider {
		return nil, sshPromptError("PROVIDER_NOT_READY", "The Chat's Provider is unavailable.")
	}
	owned, env, home, err := service.chatLaunchEnvironment(thread, *config, worktree.Path)
	if err != nil {
		return nil, err
	}
	if native.Provider == "codex" {
		return service.createCodexSideChat(ctx, thread, *native, *config, owned, env, home, worktree.Path, input.OperationID)
	}
	forkCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cursor, nativeID, err := service.forkSideSession(forkCtx, owned, worktree.Path, env, *native)
	if err != nil {
		return nil, err
	}
	child, err := service.commitSideChat(thread, *native, input.OperationID, cursor, nativeID, c.ChatSideModeFull)
	if err != nil {
		service.discardSideSession(owned, worktree.Path, env, native.Provider, cursor)
		return nil, err
	}
	return service.publish(child.ID)
}

// forkSideSession copies the parent's session at its latest position and
// returns the child's resume cursor and native session ID.
func (service *ChatService) forkSideSession(ctx context.Context, config c.ProviderInstanceConfig, cwd string, env map[string]string, native chatNativeSession) (string, string, error) {
	source := native.ResumeCursor.ThreadID
	if native.Provider == "claude" {
		// Claude Code forks on the side chat's first launch, with
		// `--resume <parent> --fork-session --session-id <cursor>`.
		id := uuid.NewString()
		return id, id, nil
	}
	if native.Provider == "pi" {
		// `--fork` reads the source file; the parent's Pi process may keep writing it.
		return forkPiChat(ctx, config, cwd, env, source, native.NativeSessionID, "", "", nil)
	}
	if strings.ContainsAny(source, "/\\?#%") {
		return "", "", errors.New("Invalid OpenCode session identity")
	}
	request, closeServer, err := service.openCodeWorktree(ctx, config, cwd, env)
	if err != nil {
		return "", "", err
	}
	defer closeServer()
	var child struct{ ID, ParentID, Directory string }
	// Without a message ID, OpenCode copies the whole session, including a
	// Turn that is still running in the parent.
	if _, err = request(ctx, "POST", "/session/"+source+"/fork", map[string]string{}, &child); err != nil {
		return "", "", err
	}
	if child.ID == "" || child.ID == source || strings.ContainsAny(child.ID, "/\\?#%") || (child.ParentID != "" && child.ParentID != source) || !sameHistoryPath(child.Directory, cwd) {
		return "", "", errors.New("OpenCode returned an unrelated fork")
	}
	return child.ID, child.ID, nil
}

// discardSideSession removes a forked session no Chat owns. It is best effort:
// a leftover fork is an orphan Provider session, never a lost conversation.
func (service *ChatService) discardSideSession(config c.ProviderInstanceConfig, cwd string, env map[string]string, provider, cursor string) {
	if cursor == "" || provider == "claude" || provider == "codex" {
		// A Claude fork that never launched left nothing behind; a Codex
		// fork is deleted through the app-server that may hold it.
		return
	}
	if provider == "pi" {
		_ = os.Remove(cursor)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if request, closeServer, err := service.openCodeWorktree(ctx, config, cwd, env); err == nil {
		_, _ = request(ctx, "DELETE", "/session/"+url.PathEscape(cursor), nil, nil)
		closeServer()
	}
}

func (service *ChatService) commitSideChat(parent c.ChatThread, native chatNativeSession, id, cursor, nativeID, mode string) (*c.ChatThread, error) {
	now := chatNow()
	child := c.ChatThread{
		ID: id, WorktreeID: parent.WorktreeID, ParentThreadID: &parent.ID, CreatedBy: c.ChatCreatedBySide,
		Title: c.DefaultChatTitle, SideMode: mode,
		ProviderInstanceID: parent.ProviderInstanceID, ProviderAccountID: parent.ProviderAccountID,
		ModelID: parent.ModelID, ModelOptions: maps.Clone(parent.ModelOptions), LastAcceptedModelID: parent.LastAcceptedModelID,
		RuntimeMode: parent.RuntimeMode, InteractionMode: "default", AutoAcceptPermissions: parent.AutoAcceptPermissions,
		// The forked session belongs to the parent's Provider and account.
		ConfigurationLocked: true, Status: "idle", NextOrdinal: 1, CreatedAt: now, UpdatedAt: now,
	}
	if child.ModelOptions == nil {
		child.ModelOptions = map[string]any{}
	}
	if child.LastAcceptedModelID == nil {
		child.LastAcceptedModelID = parent.ModelID
	}
	session := native
	session.ThreadID, session.NativeSessionID, session.Status = child.ID, nativeID, "ready"
	session.ResumeCursor = &struct {
		Provider string `json:"provider"`
		ThreadID string `json:"threadId"`
	}{native.ResumeCursor.Provider, cursor}
	session.ClaudeFork, session.LastAssistantUUID, session.ActiveTurnID, session.LastError = nil, "", "", ""
	if native.Provider == "claude" {
		source := native.NativeSessionID
		if source == "" {
			source = native.ResumeCursor.ThreadID
		}
		// The first launch forks the parent at its latest position.
		session.ClaudeFork = &chatEditBoundary{Provider: "claude", SourceThreadID: parent.ID, SessionID: source, Kind: "latest"}
	}
	session.CreatedAt, session.UpdatedAt = now, now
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
		if _, err = s.conn.ExecContext(context.Background(), `INSERT INTO chat_threads(thread_id,worktree_id,snapshot_json,updated_at) VALUES(?,?,?,?)`, child.ID, child.WorktreeID, raw, now); err != nil {
			return err
		}
		raw, _ = json.Marshal(session)
		if _, err = s.conn.ExecContext(context.Background(), `INSERT INTO provider_sessions(thread_id,snapshot_json,updated_at) VALUES(?,?,?)`, child.ID, raw, now); err != nil {
			return err
		}
		_, err = s.writeChatThreadLocked(&child, "thread.created")
		return err
	})
	if err != nil {
		return nil, err
	}
	return &child, nil
}

// chatSideChatsLocked lists a parent's side chats, closed ones included, in
// the order they were opened.
func (s *SQLiteStorage) chatSideChatsLocked(parent string) ([]c.ChatSideChat, error) {
	rows, err := s.conn.QueryContext(context.Background(), `SELECT snapshot_json FROM chat_threads
		WHERE json_extract(snapshot_json,'$.parentThreadId')=? AND json_extract(snapshot_json,'$.createdBy')=?
		ORDER BY CAST(json_extract(snapshot_json,'$.sideIndex') AS INTEGER), thread_id`, parent, c.ChatCreatedBySide)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []c.ChatSideChat
	for rows.Next() {
		var raw string
		var thread c.ChatThread
		if err = rows.Scan(&raw); err == nil {
			err = json.Unmarshal([]byte(raw), &thread)
		}
		if err != nil {
			return nil, err
		}
		out = append(out, sideChatSummary(thread))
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

// sideChatFirstTurn reports whether the side chat has sent nothing to its
// Provider yet, so its first prompt carries the side conversation boundary.
func (s *SQLiteStorage) sideChatFirstTurn(thread string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	var users int
	err := s.conn.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM chat_messages WHERE thread_id=? AND json_extract(snapshot_json,'$.role')='user'`, thread).Scan(&users)
	return err == nil && users <= 1
}

// discardSideChatSessions releases the forked sessions of removed side chats.
func (service *ChatService) discardSideChatSessions(sessions []chatNativeSession) {
	for _, native := range sessions {
		if native.ResumeCursor == nil {
			continue
		}
		config, env, _, err := service.nativeSessionEnvironment(&native)
		if err != nil || config == nil {
			continue
		}
		if native.Provider == "codex" {
			// Codex keeps the fork attached to its parent until it is deleted.
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			_ = service.codexThreadCall(ctx, *config, &native, env, "thread/delete")
			cancel()
			continue
		}
		service.discardSideSession(*config, native.CWD, env, native.Provider, native.ResumeCursor.ThreadID)
	}
}

// DetachSideChat makes a side chat a top-level Chat, as Claude Desktop's
// "Detach to top level" does. Only a side chat on a session of its own can
// leave its parent: one that answers questions only or lives in a temporary
// process has no conversation to continue on its own.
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
		return nil, sshPromptError("CHAT_SIDE_DETACH_UNAVAILABLE", "This side chat has no session of its own to continue as a Chat.")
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
