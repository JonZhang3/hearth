package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
)

// MoveEmptyTab is the sole migration boundary allowed to change Thread Workspace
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
		if thread.WorkspaceID == input.TargetWorkspaceID {
			return nil, sshPromptError("CHAT_MOVE_TARGET_UNCHANGED", "The Chat already belongs to the selected Workspace.")
		}
		if thread.MessageCount != 0 || thread.ConfigurationLocked || thread.Status != "idle" || thread.ActiveTurnID != nil || thread.LatestTurn != nil || len(snapshot.Messages) > 0 || len(snapshot.Activities) > 0 || thread.ArchivedAt != nil || len(thread.ArchiveOperation) > 0 && string(thread.ArchiveOperation) != "null" || len(thread.ComposerSubmissions) > 0 || thread.MessageQueue != nil && len(thread.MessageQueue.Items) > 0 {
			return nil, sshPromptError("CHAT_MOVE_NOT_EMPTY", "Only an unsent local Chat can move to another Workspace.")
		}
		if core.ChatDraftWorkspaceBound(thread.DraftDocument) {
			return nil, sshPromptError("CHAT_MOVE_CONTEXT_BOUND", "Remove Workspace context before moving this Chat.")
		}
		for _, id := range []string{thread.WorkspaceID, input.TargetWorkspaceID} {
			workspace, err := service.storage.GetWorkspace(id)
			if err != nil {
				return nil, err
			}
			binding, err := service.storage.ResolveWorkspaceBinding(id)
			if err != nil {
				return nil, err
			}
			if workspace == nil || workspace.Availability != "available" || binding == nil || binding.Host.Kind != "local" {
				return nil, sshPromptError("WORKSPACE_NOT_AVAILABLE", "An available local Workspace is required.")
			}
		}
		if native, err := service.storage.readChatNativeSession(thread.ID); err != nil {
			return nil, err
		} else if native != nil {
			return nil, sshPromptError("CHAT_MOVE_NOT_EMPTY", "A Provider-owned Chat cannot change Workspace.")
		}
		source, err := service.sessions.getWorkspaceLocked(thread.WorkspaceID)
		if err != nil {
			return nil, err
		}
		target, err := service.sessions.getWorkspaceLocked(input.TargetWorkspaceID)
		if err != nil {
			return nil, err
		}
		var owned *c.ChatTab
		for _, tab := range source.Tabs {
			if chat, ok := tab.(*c.ChatTab); ok && chat.ID == input.TabID && chat.ThreadID == thread.ID && chat.WorkspaceID == thread.WorkspaceID && chat.Status == "ready" {
				copy := *chat
				owned = &copy
			}
		}
		if owned == nil {
			return nil, sshPromptError("CHAT_TAB_NOT_FOUND", "The Chat Tab is unavailable.")
		}
		if !slices.ContainsFunc(target.TabGroups, func(group c.WorkspaceTabGroup) bool { return group.ID == input.TargetGroupID }) || slices.ContainsFunc(target.Tabs, func(tab c.WorkspaceTab) bool { return tab.TabIdentity().ID == input.TabID }) {
			return nil, errors.New("invalid target Tab Group")
		}
		sourceWasPreview := slices.ContainsFunc(source.TabGroups, func(group c.WorkspaceTabGroup) bool {
			return group.PreviewTabID != nil && *group.PreviewTabID == input.TabID
		})
		// Paste tabs edit the Chat-owned draft and can be reopened from its cards.
		for _, tab := range source.Tabs {
			if paste, ok := tab.(*c.PastedTextTab); ok && paste.ThreadID == thread.ID {
				source, err = core.RemoveWorkspaceTabFromSession(source, paste.ID)
				if err != nil {
					return nil, err
				}
			}
		}
		source, err = core.RemoveWorkspaceTabFromSession(source, input.TabID)
		if err != nil {
			return nil, err
		}
		owned.WorkspaceID = input.TargetWorkspaceID
		var replaced *string
		if sourceWasPreview {
			index := slices.IndexFunc(target.TabGroups, func(group c.WorkspaceTabGroup) bool { return group.ID == input.TargetGroupID })
			replaced = target.TabGroups[index].PreviewTabID
			if replaced != nil && slices.ContainsFunc(target.Tabs, func(tab c.WorkspaceTab) bool {
				file, ok := tab.(*c.FileTab)
				return ok && file.ID == *replaced
			}) {
				// The editor may still have a draft that has not reached Runtime.
				target, err = core.PinWorkspaceTab(target, *replaced)
				if err != nil {
					return nil, err
				}
				replaced = nil
			}
			target, err = core.InsertWorkspacePreviewTab(target, owned, input.TargetGroupID)
		} else {
			target, err = core.InsertWorkspaceTab(target, owned, input.TargetGroupID)
		}
		if err != nil {
			return nil, err
		}
		thread.WorkspaceID = input.TargetWorkspaceID
		thread.UpdatedAt = chatNow()
		service.storage.mu.Lock()
		err = service.storage.transaction(func() error {
			raw, err := json.Marshal(thread)
			if err != nil {
				return err
			}
			if _, err = service.storage.conn.ExecContext(context.Background(), `UPDATE chat_threads SET workspace_id=?,snapshot_json=?,updated_at=? WHERE thread_id=?`, thread.WorkspaceID, string(raw), thread.UpdatedAt, thread.ID); err != nil {
				return err
			}
			if _, err = service.storage.writeChatThreadLocked(&thread, "thread.workspace-moved"); err != nil {
				return err
			}
			for _, session := range []*c.WorkspaceSession{source, target} {
				raw, err := json.Marshal(session)
				if err != nil {
					return err
				}
				if _, err = service.storage.conn.ExecContext(context.Background(), `INSERT INTO workspace_sessions(workspace_id,schema_version,snapshot_json,updated_at) VALUES(?,?,?,?) ON CONFLICT(workspace_id) DO UPDATE SET schema_version=excluded.schema_version,snapshot_json=excluded.snapshot_json,updated_at=excluded.updated_at`, session.WorkspaceID, session.SchemaVersion, string(raw), session.UpdatedAt); err != nil {
					return err
				}
			}
			return nil
		})
		service.storage.mu.Unlock()
		if err != nil {
			return nil, err
		}
		for _, session := range []*c.WorkspaceSession{source, target} {
			service.sessions.cacheLocked(session)
			service.sessions.clearDirtyLocked(session.WorkspaceID)
			service.sessions.notifications = append(service.sessions.notifications, session)
		}
		return &c.ChatEmptyTabMoveResult{SourceWorkspaceSession: source, TargetWorkspaceSession: target, ReplacedTargetTabID: replaced}, nil
	}()
	service.sessions.mu.Unlock()
	service.sessions.drainNotifications()
	if err != nil {
		return nil, err
	}
	result.Snapshot, err = service.publish(input.ThreadID)
	return result, err
}
