package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
)

// MoveEmptyTab is the sole migration boundary allowed to change Thread Worktree
// ownership. Both snapshots and the Thread are committed before adoption.
func (service *ChatService) MoveEmptyTab(input c.ChatEmptyTabMoveInput) (*c.ChatEmptyTabMoveResult, error) {
	service.mu.Lock()
	defer service.mu.Unlock()
	service.sessions.mu.Lock()
	result, err := func() (*c.ChatEmptyTabMoveResult, error) {
		snapshot, err := service.storage.ReadChatSnapshot(input.ThreadID, 25, nil)
		if err != nil {
			return nil, err
		}
		thread := snapshot.Thread
		if thread.WorktreeID == input.TargetWorktreeID {
			return nil, sshPromptError("CHAT_MOVE_TARGET_UNCHANGED", "The Chat already belongs to the selected Worktree.")
		}
		if thread.MessageCount != 0 || thread.ConfigurationLocked || thread.Status != "idle" || thread.ActiveTurnID != nil || thread.LatestTurn != nil || len(snapshot.Messages) > 0 || snapshot.HasConversationActivity() || thread.ArchivedAt != nil || len(thread.ArchiveOperation) > 0 && string(thread.ArchiveOperation) != "null" || len(thread.ComposerSubmissions) > 0 || thread.MessageQueue != nil && len(thread.MessageQueue.Items) > 0 {
			return nil, sshPromptError("CHAT_MOVE_NOT_EMPTY", "Only an unsent local Chat can move to another Worktree.")
		}
		if core.ChatDraftWorktreeBound(thread.DraftDocument) {
			return nil, sshPromptError("CHAT_MOVE_CONTEXT_BOUND", "Remove Worktree context before moving this Chat.")
		}
		for _, id := range []string{thread.WorktreeID, input.TargetWorktreeID} {
			worktree, err := service.storage.GetWorktree(id)
			if err != nil {
				return nil, err
			}
			binding, err := service.storage.ResolveWorktreeBinding(id)
			if err != nil {
				return nil, err
			}
			if worktree == nil || worktree.Availability != "available" || binding == nil || binding.Host.Kind != "local" {
				return nil, sshPromptError("WORKTREE_NOT_AVAILABLE", "An available local Worktree is required.")
			}
		}
		if native, err := service.storage.readChatNativeSession(thread.ID); err != nil {
			return nil, err
		} else if native != nil {
			return nil, sshPromptError("CHAT_MOVE_NOT_EMPTY", "A Provider-owned Chat cannot change Worktree.")
		}
		source, err := service.sessions.getWorktreeLocked(thread.WorktreeID)
		if err != nil {
			return nil, err
		}
		target, err := service.sessions.getWorktreeLocked(input.TargetWorktreeID)
		if err != nil {
			return nil, err
		}
		// Without a Tab, the Chat must be the source Worktree's new-chat page;
		// it moves as the target's page so its draft follows the choice.
		landing := input.TabID == ""
		if landing {
			id, err := service.storage.LandingChat(thread.WorktreeID)
			if err != nil {
				return nil, err
			}
			if id != thread.ID {
				return nil, sshPromptError("CHAT_TAB_NOT_FOUND", "The Chat Tab is unavailable.")
			}
		}
		var replaced *string
		var moved *c.WorktreeSession
		if !landing {
			// An unsent Chat's view moves with it. Files it opened beside the
			// Chat stay with the source Worktree; its Terminals run there, so
			// they end with the old view.
			view, err := service.sessions.viewForThreadLocked(thread.WorktreeID, thread.ID)
			if err != nil {
				return nil, err
			}
			var owned *c.ChatTab
			if view != nil {
				for _, tab := range view.Tabs {
					if chat, ok := tab.(*c.ChatTab); ok && chat.ID == input.TabID && chat.ThreadID == thread.ID && chat.WorktreeID == thread.WorktreeID && chat.Status == "ready" {
						copy := *chat
						owned = &copy
					}
				}
			}
			if owned == nil {
				return nil, sshPromptError("CHAT_TAB_NOT_FOUND", "The Chat Tab is unavailable.")
			}
			all, err := service.sessions.aggregateLocked(input.TargetWorktreeID)
			if err != nil {
				return nil, err
			}
			if slices.ContainsFunc(all.Tabs, func(tab c.WorktreeTab) bool { return tab.TabIdentity().ID == input.TabID }) {
				return nil, errors.New("invalid target Tab")
			}
			owned.WorktreeID = input.TargetWorktreeID
			if moved, err = service.sessions.newViewLocked(input.TargetWorktreeID, view.ViewID); err != nil {
				return nil, err
			}
			moved.Sidebar.Width, moved.Sidebar.Visible = view.Sidebar.Width, false
			moved.Sidebar.SourceControl.ViewMode = view.Sidebar.SourceControl.ViewMode
			moved.Sidebar.SourceControl.HistoryViewMode = view.Sidebar.SourceControl.HistoryViewMode
			moved.Sidebar.SourceControl.SectionHeights = view.Sidebar.SourceControl.SectionHeights
			if moved, err = insertChatTabFirst(moved, owned); err != nil {
				return nil, err
			}
			service.sessions.forgetViewsLocked([]string{view.ViewID}, true)
			if source, err = service.sessions.getWorktreeLocked(thread.WorktreeID); err != nil {
				return nil, err
			}
			target = moved
		}
		thread.WorktreeID = input.TargetWorktreeID
		thread.UpdatedAt = chatNow()
		service.storage.mu.Lock()
		err = service.storage.transaction(func() error {
			raw, err := json.Marshal(thread)
			if err != nil {
				return err
			}
			if _, err = service.storage.conn.ExecContext(context.Background(), `UPDATE chat_threads SET worktree_id=?,snapshot_json=?,updated_at=? WHERE thread_id=?`, thread.WorktreeID, string(raw), thread.UpdatedAt, thread.ID); err != nil {
				return err
			}
			if _, err = service.storage.writeChatThreadLocked(&thread, "thread.worktree-moved"); err != nil {
				return err
			}
			if landing {
				// The target's previous unsent page is no longer reserved and is
				// pruned like any closed empty Chat.
				if _, err = service.storage.conn.ExecContext(context.Background(), `DELETE FROM chat_landing WHERE thread_id=?`, thread.ID); err != nil {
					return err
				}
				if _, err = service.storage.conn.ExecContext(context.Background(), `INSERT INTO chat_landing(worktree_id,thread_id) VALUES(?,?) ON CONFLICT(worktree_id) DO UPDATE SET thread_id=excluded.thread_id`, thread.WorktreeID, thread.ID); err != nil {
					return err
				}
			}
			for _, session := range []*c.WorktreeSession{source, target} {
				if err := service.storage.writeWorktreeSessionLocked(context.Background(), session, session.UpdatedAt); err != nil {
					return err
				}
			}
			return nil
		})
		service.storage.mu.Unlock()
		if err != nil {
			return nil, err
		}
		for _, session := range []*c.WorktreeSession{source, target} {
			service.sessions.commitPersistedLocked(session)
		}
		if moved != nil {
			if target, err = service.sessions.activateLocked(moved); err != nil {
				return nil, err
			}
		}
		return &c.ChatEmptyTabMoveResult{SourceWorktreeSession: source, TargetWorktreeSession: target, ReplacedTargetTabID: replaced}, nil
	}()
	service.sessions.mu.Unlock()
	service.sessions.drainNotifications()
	if err != nil {
		return nil, err
	}
	result.Snapshot, err = service.publish(input.ThreadID)
	return result, err
}
