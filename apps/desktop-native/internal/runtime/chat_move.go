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
		if thread.MessageCount != 0 || thread.ConfigurationLocked || thread.Status != "idle" || thread.ActiveTurnID != nil || thread.LatestTurn != nil || len(snapshot.Messages) > 0 || len(snapshot.Activities) > 0 || thread.ArchivedAt != nil || len(thread.ArchiveOperation) > 0 && string(thread.ArchiveOperation) != "null" || len(thread.ComposerSubmissions) > 0 || thread.MessageQueue != nil && len(thread.MessageQueue.Items) > 0 {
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
		var owned *c.ChatTab
		for _, tab := range source.Tabs {
			if chat, ok := tab.(*c.ChatTab); ok && chat.ID == input.TabID && chat.ThreadID == thread.ID && chat.WorktreeID == thread.WorktreeID && chat.Status == "ready" {
				copy := *chat
				owned = &copy
			}
		}
		if owned == nil {
			return nil, sshPromptError("CHAT_TAB_NOT_FOUND", "The Chat Tab is unavailable.")
		}
		if !slices.ContainsFunc(target.TabGroups, func(group c.WorktreeTabGroup) bool { return group.ID == input.TargetGroupID }) || slices.ContainsFunc(target.Tabs, func(tab c.WorktreeTab) bool { return tab.TabIdentity().ID == input.TabID }) {
			return nil, errors.New("invalid target Tab Group")
		}
		sourceWasPreview := slices.ContainsFunc(source.TabGroups, func(group c.WorktreeTabGroup) bool {
			return group.PreviewTabID != nil && *group.PreviewTabID == input.TabID
		})
		// Paste tabs edit the Chat-owned draft and can be reopened from its cards.
		for _, tab := range source.Tabs {
			if paste, ok := tab.(*c.PastedTextTab); ok && paste.ThreadID == thread.ID {
				source, err = core.RemoveWorktreeTabFromSession(source, paste.ID)
				if err != nil {
					return nil, err
				}
			}
		}
		source, err = core.RemoveWorktreeTabFromSession(source, input.TabID)
		if err != nil {
			return nil, err
		}
		owned.WorktreeID = input.TargetWorktreeID
		var replaced *string
		if sourceWasPreview {
			index := slices.IndexFunc(target.TabGroups, func(group c.WorktreeTabGroup) bool { return group.ID == input.TargetGroupID })
			replaced = target.TabGroups[index].PreviewTabID
			if replaced != nil && slices.ContainsFunc(target.Tabs, func(tab c.WorktreeTab) bool {
				file, ok := tab.(*c.FileTab)
				return ok && file.ID == *replaced
			}) {
				// The editor may still have a draft that has not reached Runtime.
				target, err = core.PinWorktreeTab(target, *replaced)
				if err != nil {
					return nil, err
				}
				replaced = nil
			}
			target, err = core.InsertWorktreePreviewTab(target, owned, input.TargetGroupID)
		} else {
			target, err = core.InsertWorktreeTab(target, owned, input.TargetGroupID)
		}
		if err != nil {
			return nil, err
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
