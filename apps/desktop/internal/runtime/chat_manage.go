package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
)

// Manage commits archive and deletion together with the owning tab state.
func (s *ChatService) Manage(ctx context.Context, input c.ChatManageInput) (*c.ChatManageResult, error) {
	return s.manage(ctx, input, false)
}

// Archived deletion checks the current state under the same lock as restore.
func (s *ChatService) manage(ctx context.Context, input c.ChatManageInput, archivedOnly bool) (*c.ChatManageResult, error) {
	mirror, gone := false, ""
	switch input.Action {
	case c.ChatMirrorArchive:
		mirror, gone, input.Action = true, "archived", "archive"
	case c.ChatMirrorRemove:
		mirror, gone, input.Action = true, "missing", "remove"
	}
	if input.ThreadID == "" || !slices.Contains([]string{"rename", "archive", "restore", "remove"}, input.Action) {
		return nil, errors.New("invalid Chat management input")
	}
	title := strings.TrimSpace(input.Title)
	if input.Action == "rename" && (title == "" || len(utf16.Encode([]rune(title))) > 160) {
		return nil, errors.New("invalid Chat title")
	}
	if input.Action == "archive" || input.Action == "remove" {
		s.releaseIdleProvider(input.ThreadID)
	}
	s.mu.Lock()
	if !mirror && (input.Action == "archive" || input.Action == "restore") {
		if err := s.syncChatArchive(ctx, input.ThreadID, input.Action == "archive"); err != nil {
			s.mu.Unlock()
			return nil, err
		}
	}
	var removed []string
	var discardedSides []chatNativeSession
	result, err := func() (*c.ChatManageResult, error) {
		// A navigation mirrors the current Provider state. It must never send
		// thread/archive to a session restored by another client, nor remove a
		// Chat whose deleted session has come back.
		if mirror {
			access, err := s.inspectChatSessionAccess(ctx, input.ThreadID)
			if err != nil {
				return nil, err
			}
			if access.Status != gone {
				snapshot, err := s.storage.ReadChatSnapshot(input.ThreadID, 1, nil)
				if err != nil {
					return nil, err
				}
				return &c.ChatManageResult{Thread: snapshot.Thread}, nil
			}
		}
		s.sessions.mu.Lock()
		defer s.sessions.mu.Unlock()
		snapshot, err := s.storage.ReadChatSnapshot(input.ThreadID, 1, nil)
		if err != nil {
			return nil, err
		}
		thread := snapshot.Thread
		// Removal discards an unsettled archive with the Chat.
		if mirror && input.Action == "archive" && len(thread.ArchiveOperation) != 0 && string(thread.ArchiveOperation) != "null" {
			return nil, sshPromptError("CHAT_ARCHIVE_PENDING", "Retry the pending archive operation first.")
		}
		if archivedOnly && (thread.ArchivedAt == nil || (len(thread.ArchiveOperation) != 0 && string(thread.ArchiveOperation) != "null")) {
			return nil, sshPromptError("CHAT_DELETE_NOT_ARCHIVED", "Only settled archived conversations can be deleted.")
		}
		if thread.WorktreeID != "standalone" {
			if err := AssertLocalWorktree(s.storage, thread.WorktreeID); err != nil {
				return nil, err
			}
		}
		archive := input.Action == "archive"
		if (archive || input.Action == "restore") && (thread.ArchivedAt != nil) == archive {
			return &c.ChatManageResult{Thread: thread}, nil
		}
		if archive && thread.MessageCount == 0 && thread.Rewinds == 0 && thread.ParentThreadID == nil {
			return nil, sshPromptError("CHAT_ARCHIVE_EMPTY", "An empty conversation cannot be archived.")
		}
		if thread.BranchOperationID != "" {
			return nil, sshPromptError("CHAT_THREAD_BUSY", "Finish changing conversation versions first.")
		}
		if input.Action != "rename" && (s.live[thread.ID] != nil || thread.Status == "running" || thread.ActiveTurnID != nil || (archive && slices.ContainsFunc(snapshot.PendingInteractions, func(a c.ChatActivity) bool { return a.Status == "pending" }))) {
			return nil, sshPromptError("CHAT_ARCHIVE_BUSY", "Finish the active task before changing this conversation.")
		}
		if input.Action == "rename" && thread.ArchivedAt != nil {
			return nil, sshPromptError("CHAT_ARCHIVED", "Restore the Chat before renaming it.")
		}
		members, err := chatBranchMembers(s.storage, thread)
		if err != nil {
			return nil, err
		}
		// Side chats live and go with their parent. An archived parent keeps
		// them for its restore; a removed parent removes them.
		var sides []c.ChatThread
		if input.Action == "archive" || input.Action == "remove" {
			s.storage.mu.Lock()
			sides, err = s.storage.sideChatsOfLocked(members)
			s.storage.mu.Unlock()
			if err != nil {
				return nil, err
			}
			for _, side := range sides {
				if s.live[side.ID] != nil || side.ActiveTurnID != nil || side.Status == "running" {
					return nil, sshPromptError("CHAT_ARCHIVE_BUSY", "Finish the side chat's active task before changing this conversation.")
				}
			}
		}
		for _, candidate := range members[1:] {
			if input.Action != "rename" && (s.live[candidate.ID] != nil || candidate.ActiveTurnID != nil || candidate.Status == "running" || candidate.BranchOperationID != "") {
				return nil, sshPromptError("CHAT_ARCHIVE_BUSY", "Finish the active task before removing this conversation.")
			}
		}
		owners := map[string]bool{}
		for _, member := range members {
			owners[member.ID] = true
		}
		var next *c.ChatView
		var changedViews []*c.ChatView
		// An archived or removed Chat takes its own view with it.
		doomed := []string{}
		if archive || input.Action == "remove" {
			views, err := s.sessions.viewsLocked(thread.WorktreeID)
			if err != nil {
				return nil, err
			}
			current, err := s.sessions.getWorktreeLocked(thread.WorktreeID)
			if err != nil {
				return nil, err
			}
			for _, view := range views {
				if slices.ContainsFunc(view.Tabs, func(item c.ViewTab) bool { tab, ok := item.(*c.ChatTab); return ok && owners[tab.ThreadID] }) {
					doomed = append(doomed, view.ViewID)
					continue
				}
				updated, err := s.sessions.viewAfterChatRemovalLocked(view, owners, input.Action == "remove")
				if err != nil {
					return nil, err
				}
				if updated != nil {
					changedViews = append(changedViews, updated)
					if view.ViewID == current.ViewID {
						next = updated
					}
				}
			}
		}
		now := chatNow()
		store := s.storage
		store.mu.Lock()
		err = store.transaction(func() error {
			if archivedOnly {
				for _, member := range members {
					current, err := store.chatThreadLocked(member.ID)
					if err != nil {
						return err
					}
					if current.ArchivedAt == nil || (len(current.ArchiveOperation) > 0 && string(current.ArchiveOperation) != "null") {
						return sshPromptError("CHAT_DELETE_NOT_ARCHIVED", "Only settled archived conversations can be deleted.")
					}
				}
			}
			if input.Action == "remove" {
				// A removed side chat's forked session belongs to no other Chat.
				doomedSides := append(slices.Clone(sides), slices.DeleteFunc(slices.Clone(members), func(t c.ChatThread) bool { return !t.IsSideChat() })...)
				for _, side := range doomedSides {
					native, err := store.readChatNativeSessionLocked(side.ID)
					if err != nil {
						return err
					}
					if native != nil {
						discardedSides = append(discardedSides, *native)
					}
				}
				for _, side := range sides {
					if _, err := store.conn.ExecContext(ctx, `DELETE FROM chat_threads WHERE thread_id=?`, side.ID); err != nil {
						return err
					}
					removed = append(removed, side.ID)
				}
			}
			for _, member := range chatRemovalOrder(members, input.Action) {
				switch input.Action {
				case "rename":
					member.Title, member.ManualTitle = title, true
					var automatic nativeChatTitleState
					if json.Unmarshal(member.TitleRead, &automatic) == nil {
						automatic.Status, automatic.Consumed = "completed", true
						member.TitleRead, _ = json.Marshal(automatic)
					}
				case "archive":
					member.ArchivedAt = &now
					member.ArchiveOperation = nil
					if member.MessageQueue != nil && len(member.MessageQueue.Items) > 0 {
						member.MessageQueue.Paused = true
						member.MessageQueue.Reason = "archived"
					}
				case "restore":
					member.ArchivedAt = nil
					member.ArchiveOperation = nil
				case "remove":
					// Detach children whose records survive the parent removal.
					if _, err := store.conn.ExecContext(ctx, `UPDATE chat_threads SET snapshot_json=json_set(snapshot_json,'$.parentThreadId',NULL,'$.createdBy','user') WHERE json_extract(snapshot_json,'$.createdBy')='agent' AND json_extract(snapshot_json,'$.parentThreadId')=?`, member.ID); err != nil {
						return err
					}
					if !archivedOnly {
						if _, err := store.conn.ExecContext(ctx, `UPDATE chat_threads SET snapshot_json=json_set(snapshot_json,'$.parentThreadId',NULL) WHERE json_extract(snapshot_json,'$.parentThreadId')=?`, member.ID); err != nil {
							return err
						}
					}
					if err := store.rehomeChatThreadsLocked(ctx, member.ID); err != nil {
						return err
					}
					if _, err := store.conn.ExecContext(ctx, `DELETE FROM chat_threads WHERE thread_id=?`, member.ID); err != nil {
						return err
					}
					removed = append(removed, member.ID)
					continue
				}
				if _, err := store.writeChatThreadLocked(&member); err != nil {
					return err
				}
				if member.ID == thread.ID {
					thread = member
				}
			}
			// The parent owns the list. Advance its revision in the same
			// transaction so an earlier read cannot resurrect a removed row.
			if thread.IsSideChat() && input.Action != "rename" {
				if _, err := store.advanceChatRevisionLocked(ctx, *thread.ParentThreadID, 0); err != nil {
					return err
				}
			}
			if err := store.deleteChatViewsLocked(ctx, doomed); err != nil {
				return err
			}
			for _, view := range changedViews {
				if err := store.writeChatViewLocked(ctx, view, now); err != nil {
					return err
				}
			}
			return nil
		})
		store.mu.Unlock()
		if err != nil {
			return nil, err
		}
		if input.Action != "restore" {
			for _, member := range members {
				if task := s.titles[member.ID]; task != nil {
					task.cancel()
				}
			}
		}
		for _, view := range changedViews {
			s.sessions.commitPersistedLocked(view)
		}
		if len(doomed) > 0 {
			s.sessions.forgetViewsLocked(doomed, true)
		}
		if len(doomed) > 0 || next != nil {
			next, err = s.sessions.getWorktreeLocked(thread.WorktreeID)
			if err != nil {
				return nil, err
			}
		}
		result := &c.ChatManageResult{Thread: thread, ChatView: next}
		if archive {
			for _, group := range [][]c.ChatThread{members, sides} {
				for _, closed := range group {
					result.ClosedThreadIDs = append(result.ClosedThreadIDs, closed.ID)
				}
			}
		} else if input.Action == "remove" {
			result.ClosedThreadIDs = removed
		}
		return result, nil
	}()
	s.mu.Unlock()
	s.sessions.drainNotifications()
	if err != nil {
		return nil, err
	}
	if parent := result.Thread.ParentThreadID; (input.Action == "archive" || input.Action == "remove") && result.Thread.CreatedBy == "agent" && parent != nil {
		// The parent's Turn may have waited only for this child.
		defer func() {
			s.mu.Lock()
			s.continueAgentTurnLocked(*parent)
			s.mu.Unlock()
		}()
	}
	// A mirror the current Provider state no longer calls for changed nothing.
	if mirror && result.Thread.ArchivedAt == nil && len(removed) == 0 {
		return result, nil
	}
	if input.Action == "remove" {
		for _, id := range removed {
			if data, openErr := os.OpenRoot(filepath.Dir(s.storage.path)); openErr == nil {
				_ = data.RemoveAll(chatAttachmentPath(id))
				_ = data.Close()
			}
			s.navigationCompletions.Delete(id)
			s.sideSummaries.Delete(id)
			if s.navigationRemove != nil {
				s.navigationRemove(result.Thread.WorktreeID, id)
			}
		}
		if len(discardedSides) > 0 {
			go s.discardSideChatSessions(discardedSides)
		}
		if err := s.releaseChatFolder(result.Thread.WorktreeID); err != nil {
			log.Printf("Retire Chat folder: %v", err)
		}
		if parent := result.Thread.ParentThreadID; result.Thread.IsSideChat() {
			// The parent lists its side chats; one of them is gone.
			_, _ = s.publish(*parent)
		}
	} else {
		if input.Action == "archive" {
			s.navigationCompletions.Delete(input.ThreadID)
		}
		_, _ = s.publish(input.ThreadID)
	}
	return result, nil
}

// viewAfterChatRemovalLocked resets the selected child while retaining its parent's Tab.
func (s *ChatViewStore) viewAfterChatRemovalLocked(view *c.ChatView, owners map[string]bool, permanent bool) (*c.ChatView, error) {
	var remove []string
	var reset []int
	for i, item := range view.Tabs {
		switch tab := item.(type) {
		case *c.SideChatTab:
			if owners[tab.ParentThreadID] {
				remove = append(remove, tab.ID)
			} else if owners[tab.ThreadID] {
				reset = append(reset, i)
			}
		case *c.SubagentTab:
			if owners[tab.ParentThreadID] {
				remove = append(remove, tab.ID)
			}
		}
	}
	forgetVisit := false
	if permanent {
		for id := range owners {
			if _, ok := view.SideChatOpenedAt[id]; ok {
				forgetVisit = true
				break
			}
		}
	}
	if len(remove) == 0 && len(reset) == 0 && !forgetVisit {
		return nil, nil
	}
	next, err := s.hydrateLocked(view)
	if err != nil {
		return nil, err
	}
	if forgetVisit {
		for id := range owners {
			delete(next.SideChatOpenedAt, id)
		}
	}
	for _, i := range reset {
		next.Tabs[i].(*c.SideChatTab).ThreadID = ""
	}
	for _, id := range remove {
		next, err = core.RemoveViewTab(next, id)
		if err != nil {
			return nil, err
		}
	}
	return next, nil
}

func (s *ChatService) Archived(ctx context.Context) (c.ArchivedChatListResult, error) {
	var result c.ArchivedChatListResult
	result.Items = []c.ArchivedChat{}
	result.Failures = []c.ArchivedChatHostFailure{}
	providers, err := s.storage.ListProviders()
	if err != nil {
		return result, err
	}
	identities := make(map[string]c.ProviderInstanceConfig, len(providers))
	for _, provider := range providers {
		identities[provider.InstanceID] = provider
	}
	store := s.storage
	store.mu.Lock()
	defer store.mu.Unlock()
	rows, err := store.conn.QueryContext(ctx, `SELECT `+chatSQL(chatThreadJSON, "thread")+`, COALESCE(p.id,chat.worktree_id), COALESCE(p.name,''),
		COALESCE(w.branch,w.path,'')
		FROM chat_threads thread JOIN chats chat ON chat.id=thread.chat_id LEFT JOIN worktrees w ON w.id=chat.worktree_id
		LEFT JOIN projects p ON p.id=w.project_id
		LEFT JOIN project_host_bindings b ON b.id=w.binding_id
		WHERE json_extract(thread.snapshot_json,'$.archivedAt') IS NOT NULL
		AND COALESCE(json_extract(thread.snapshot_json,'$.branch.active'),1)=1
		AND b.ssh_target_id IS NULL
		AND p.removed_at IS NULL
		ORDER BY json_extract(thread.snapshot_json,'$.archivedAt') DESC, thread.thread_id`)
	if err != nil {
		return result, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var item c.ArchivedChat
		var raw string
		if err = rows.Scan(&raw, &item.ProjectID, &item.ProjectName, &item.WorktreeName); err != nil {
			return result, err
		}
		if err = json.Unmarshal([]byte(raw), &item.Thread); err != nil {
			return result, err
		}
		if id := item.Thread.ProviderInstanceID; id != nil {
			item.ProviderName = *id
			if provider, ok := identities[*id]; ok {
				item.ProviderName, item.ProviderKind = provider.DisplayName, &provider.Kind
			}
		}
		result.Items = append(result.Items, item)
	}
	return result, rows.Err()
}

// DeleteArchived settles each unique Chat independently and reports retryable failures.
func (s *ChatService) DeleteArchived(ctx context.Context, input c.ArchivedChatDeleteInput) c.ArchivedChatDeleteResult {
	result := c.ArchivedChatDeleteResult{Deleted: []string{}, Failures: []c.ArchivedChatDeleteFailure{}}
	seen := map[string]bool{}
	for _, id := range input.ThreadIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		if _, err := s.manage(ctx, c.ChatManageInput{Action: "remove", ThreadID: id}, true); err != nil {
			result.Failures = append(result.Failures, c.ArchivedChatDeleteFailure{ThreadID: id, Message: err.Error()})
		} else {
			result.Deleted = append(result.Deleted, id)
		}
	}
	return result
}

type chatArchiveOperation struct {
	Archived   bool `json:"archived"`
	NativeDone bool `json:"nativeDone"`
}

// The Chat lock serializes execution against provider archive. Do not hold the
// worktree lock while talking to the provider; the commit reads its latest tabs.
func (s *ChatService) syncChatArchive(ctx context.Context, id string, archived bool) error {
	snapshot, err := s.storage.ReadChatSnapshot(id, 1, nil)
	if err != nil {
		return err
	}
	thread := snapshot.Thread
	if thread.WorktreeID != "standalone" {
		if err := AssertLocalWorktree(s.storage, thread.WorktreeID); err != nil {
			return err
		}
	}
	if archived && thread.MessageCount == 0 && thread.Rewinds == 0 && thread.ParentThreadID == nil {
		return sshPromptError("CHAT_ARCHIVE_EMPTY", "An empty conversation cannot be archived.")
	}
	if s.live[id] != nil || thread.ActiveTurnID != nil || thread.Status == "running" || thread.BranchOperationID != "" ||
		archived && slices.ContainsFunc(snapshot.PendingInteractions, func(a c.ChatActivity) bool { return a.Status == "pending" }) {
		return sshPromptError("CHAT_ARCHIVE_BUSY", "Finish the active task before changing this conversation.")
	}
	var op chatArchiveOperation
	pending := len(thread.ArchiveOperation) > 0 && string(thread.ArchiveOperation) != "null"
	if pending {
		if err := json.Unmarshal(thread.ArchiveOperation, &op); err != nil {
			return err
		}
		if op.Archived != archived {
			return sshPromptError("CHAT_ARCHIVE_PENDING", "Retry the pending archive operation first.")
		}
		if op.NativeDone {
			return nil
		}
	} else if (thread.ArchivedAt != nil) == archived {
		return nil
	}
	native, err := s.storage.readChatNativeSession(id)
	if err != nil || native == nil || native.ResumeCursor == nil {
		return err
	}
	if native.Status == "starting" {
		return sshPromptError("CHAT_ARCHIVE_BUSY", "Finish the active task before changing this conversation.")
	}
	// Claude Code and Pi have no provider-side archive operation.
	if native.Provider != "codex" && native.Provider != "opencode" {
		return nil
	}
	cfg, env, home, err := s.nativeSessionEnvironment(native)
	if err != nil {
		return err
	}
	write := func(value *chatArchiveOperation) error {
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		return s.storage.mutateChat(id, func(t *c.ChatThread, _ *chatWrite) error {
			t.ArchiveOperation = raw
			return nil
		})
	}
	op.Archived = archived
	if !pending {
		if err := write(&op); err != nil {
			return err
		}
	}
	method := "thread/unarchive"
	if archived {
		method = "thread/archive"
	}
	call, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if native.Provider == "opencode" {
		var conn openCodeConnection
		var closeServer func()
		conn, closeServer, err = s.openCodeWorktree(call, *cfg, native.CWD, env)
		if err == nil {
			defer closeServer()
			err = conn.archive(call, native.ResumeCursor.ThreadID, archived)
		}
	} else if rollout, status := locateCodexRollout(call, codexHome(env, home), native.ResumeCursor.ThreadID); status == "missing" ||
		archived && status == "archived" || !archived && rollout != "" {
		// Another Codex client already reached the requested state or deleted the
		// thread; Codex would reject the request because no matching rollout exists.
	} else {
		err = s.codexThreadCall(call, *cfg, native, env, method)
		if chatWriterConflict(err) {
			err = sshPromptError("CHAT_ARCHIVE_SESSION_OCCUPIED", "Another Codex client is still using this conversation. Quit that client and try again.")
		}
	}
	if err != nil {
		return errors.Join(err, write(nil))
	}
	op.NativeDone = true
	return write(&op)
}

// nativeSessionEnvironment resolves the enabled Provider configuration, owned
// account, launch environment and user home that own a Chat's native session.
func (s *ChatService) nativeSessionEnvironment(native *chatNativeSession) (*c.ProviderInstanceConfig, map[string]string, string, error) {
	var err error
	var cfg *c.ProviderInstanceConfig
	if s.registry != nil {
		cfg, err = s.registry.Config(native.ProviderInstanceID)
	} else {
		var configs []c.ProviderInstanceConfig
		configs, err = s.storage.ListProviders()
		for _, config := range configs {
			if config.InstanceID == native.ProviderInstanceID {
				cfg = &config
				break
			}
		}
	}
	if err != nil {
		return nil, nil, "", err
	}
	if cfg == nil || cfg.Kind != native.Provider || native.ResumeCursor.Provider != native.Provider || !cfg.Enabled {
		return nil, nil, "", sshPromptError("PROVIDER_NOT_READY", "The conversation's Provider is not available.")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, nil, "", err
	}
	var overrides map[string]*string
	if len(native.ProviderAccountID) > 0 && string(native.ProviderAccountID) != "null" {
		var id *string
		if s.accounts == nil || json.Unmarshal(native.ProviderAccountID, &id) != nil || id == nil {
			return nil, nil, "", sshPromptError("PROVIDER_NOT_READY", "The conversation's Provider account is not available.")
		}
		owned, err := s.accounts.Resolve(*cfg, &id)
		if err != nil {
			return nil, nil, "", err
		}
		if owned.AccountID == nil || *owned.AccountID != *id {
			return nil, nil, "", sshPromptError("PROVIDER_NOT_READY", "The conversation's Provider account is not available.")
		}
		cfg, overrides = &owned.Config, owned.EnvironmentOverrides
	}
	env, err := BuildProviderEnvironment(*cfg, environmentMap(), overrides, home, native.CWD)
	if err != nil {
		return nil, nil, "", err
	}
	return cfg, env, home, nil
}

// codexThreadRequest runs one thread-scoped app-server request in a short-lived
// Codex process for the Worktree directory.
func codexThreadRequest(ctx context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, method, threadID string) error {
	entries := probeEnvironmentEntries(env)
	return providers.LaunchProviderProcess(cfg.BinaryPath, cwd, entries, func(binary string) error {
		client, err := codex.Start(binary, cwd, entries, nil)
		if err != nil {
			return err
		}
		defer client.Close()
		if err = client.Initialize(ctx); err != nil {
			return err
		}
		return client.Request(ctx, method, map[string]string{"threadId": threadID}, nil)
	})
}

// unarchiveProviderSession restores a Codex thread that another Codex client
// archived, leaving Hearth's own archive state unchanged. It is a no-op unless
// the rollout is still archived.
func (s *ChatService) unarchiveProviderSession(ctx context.Context, id string) (c.ChatSessionAccess, error) {
	s.releaseIdleProvider(id)
	// Check ownership under the Chat lock, then talk to Codex without it so a
	// slow Provider launch does not stall every other Chat. A send in between is
	// rejected by the archived-session check in runTurn.
	native, err := func() (*chatNativeSession, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		snapshot, err := s.storage.ReadChatSnapshot(id, 1, nil)
		if err != nil {
			return nil, err
		}
		thread := snapshot.Thread
		if thread.ArchivedAt != nil {
			return nil, sshPromptError("CHAT_ARCHIVED", "Restore the Chat before changing its Provider session.")
		}
		if err := AssertLocalWorktree(s.storage, thread.WorktreeID); err != nil {
			return nil, err
		}
		if s.live[id] != nil || thread.Status == "running" || thread.ActiveTurnID != nil {
			return nil, sshPromptError("CHAT_ARCHIVE_BUSY", "Finish the active task before changing this conversation.")
		}
		native, err := s.storage.readChatNativeSession(id)
		if err != nil {
			return nil, err
		}
		if native == nil || native.Provider != "codex" || native.ResumeCursor == nil {
			return nil, sshPromptError("PROVIDER_NOT_READY", "The conversation's Provider session cannot be restored.")
		}
		return native, nil
	}()
	if err != nil {
		return c.ChatSessionAccess{}, err
	}
	cfg, env, home, err := s.nativeSessionEnvironment(native)
	if err != nil {
		return c.ChatSessionAccess{}, err
	}
	call, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if _, status := locateCodexRollout(call, codexHome(env, home), native.ResumeCursor.ThreadID); status == "archived" {
		if err := s.codexThreadCall(call, *cfg, native, env, "thread/unarchive"); err != nil {
			return c.ChatSessionAccess{}, err
		}
	}
	return s.checkChatSessionAccess(ctx, id, false)
}

// chatBranchMembers is a Chat and the other versions of its conversation,
// which archiving, restoring or removing it changes together. The Chat
// comes first.
func chatBranchMembers(storage *SQLiteStorage, thread c.ChatThread) ([]c.ChatThread, error) {
	var branch struct {
		RootThreadID string `json:"rootThreadId"`
	}
	_ = json.Unmarshal(thread.Branch, &branch)
	members := []c.ChatThread{thread}
	if branch.RootThreadID == "" {
		return members, nil
	}
	all, err := storage.ListChatThreads(thread.WorktreeID)
	if err != nil {
		return nil, err
	}
	for _, candidate := range all {
		if candidate.ID == thread.ID {
			continue
		}
		var other struct {
			RootThreadID string `json:"rootThreadId"`
		}
		_ = json.Unmarshal(candidate.Branch, &other)
		if candidate.ID == branch.RootThreadID || other.RootThreadID == branch.RootThreadID {
			members = append(members, candidate)
		}
	}
	return members, nil
}

// chatRemovalOrder removes a Chat's own Thread last: removing it removes the
// Chat and every Thread still in it, before the other versions' Agent Threads
// could leave.
func chatRemovalOrder(members []c.ChatThread, action string) []c.ChatThread {
	if action != "remove" {
		return members
	}
	ordered := slices.Clone(members)
	slices.SortStableFunc(ordered, func(a, b c.ChatThread) int {
		return cmp.Compare(boolRank(versionBranch(a).Root == a.ID), boolRank(versionBranch(b).Root == b.ID))
	})
	return ordered
}

func boolRank(value bool) int {
	if value {
		return 1
	}
	return 0
}
