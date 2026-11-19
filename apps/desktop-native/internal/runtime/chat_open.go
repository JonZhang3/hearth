package runtime

import (
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"slices"
)

// OpenTab validates durable Thread ownership before changing a Workspace. A
// notification/history target cannot rebind a tab or revive an archived Thread.
func (service *ChatService) OpenTab(input c.ChatTabOpenInput) (*c.ChatTabCreateResult, error) {
	if input.ThreadID == "" || input.WorkspaceID == "" || input.TabID == "" || input.TargetGroupID == "" {
		return nil, errors.New("Chat requires Thread, Workspace, Tab and group identities")
	}
	if input.OpenMode != "preview" && input.OpenMode != "pinned" {
		return nil, errors.New("invalid Chat open mode")
	}
	workspace, err := service.storage.GetWorkspace(input.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if workspace == nil || workspace.Availability != "available" {
		return nil, sshPromptError("WORKSPACE_NOT_AVAILABLE", "The selected Workspace is unavailable.")
	}
	service.sessions.mu.Lock()
	defer service.sessions.drainNotifications()
	defer service.sessions.mu.Unlock()
	snapshot, err := service.storage.ReadChatSnapshot(input.ThreadID, 25, nil)
	if err != nil {
		return nil, err
	}
	var branch struct {
		RootThreadID string `json:"rootThreadId"`
		Active       bool   `json:"active"`
	}
	if json.Unmarshal(snapshot.Thread.Branch, &branch) == nil && branch.RootThreadID != "" && !branch.Active {
		threads, listErr := service.storage.ListChatThreads(snapshot.Thread.WorkspaceID)
		if listErr != nil {
			return nil, listErr
		}
		for _, thread := range threads {
			var candidate struct {
				RootThreadID string `json:"rootThreadId"`
				Active       bool   `json:"active"`
			}
			if json.Unmarshal(thread.Branch, &candidate) == nil && candidate.RootThreadID == branch.RootThreadID && candidate.Active {
				snapshot, err = service.storage.ReadChatSnapshot(thread.ID, 25, nil)
				if err != nil {
					return nil, err
				}
				input.ThreadID = thread.ID
				break
			}
		}
	}
	if snapshot.Thread.WorkspaceID != input.WorkspaceID || snapshot.Thread.ArchivedAt != nil {
		return nil, errors.New("Chat is no longer available in this Workspace")
	}
	return service.openChatSnapshotLocked(input, snapshot)
}

func (service *ChatService) openChatSnapshotLocked(input c.ChatTabOpenInput, snapshot *c.ChatThreadSnapshot) (*c.ChatTabCreateResult, error) {
	current, err := service.sessions.getWorkspaceLocked(input.WorkspaceID)
	if err != nil {
		return nil, err
	}
	var next *c.WorkspaceSession
	for _, candidate := range current.Tabs {
		if chat, ok := candidate.(*c.ChatTab); ok && chat.ThreadID == input.ThreadID && chat.Status == "ready" {
			if input.OpenMode == "pinned" {
				pinned, err := core.PinWorkspaceTab(current, chat.ID)
				if err != nil {
					return nil, err
				}
				if pinned != current {
					current, err = service.sessions.updateLocked(pinned)
					if err != nil {
						return nil, err
					}
				}
			}
			return &c.ChatTabCreateResult{WorkspaceSession: current, Snapshot: snapshot}, nil
		}
		if candidate.TabIdentity().ID == input.TabID {
			return nil, errors.New("Tab identity already exists")
		}
	}
	if !slices.ContainsFunc(current.TabGroups, func(group c.WorkspaceTabGroup) bool { return group.ID == input.TargetGroupID }) {
		return nil, sshPromptError("WORKSPACE_TAB_GROUP_NOT_FOUND", "The selected Tab Group is unavailable.")
	}
	if next == nil && err == nil {
		tab := &c.ChatTab{WorkspaceTabBase: c.WorkspaceTabBase{ID: input.TabID, Kind: "chat", Title: snapshot.Thread.Title, Status: "ready", CreatedAt: chatNow()}, WorkspaceID: input.WorkspaceID, ThreadID: input.ThreadID}
		if input.OpenMode == "preview" {
			next, err = core.InsertWorkspacePreviewTab(current, tab, input.TargetGroupID)
		} else {
			next, err = core.InsertWorkspaceTab(current, tab, input.TargetGroupID)
		}
	}
	if err != nil {
		return nil, err
	}
	saved, err := service.sessions.updateLocked(next)
	if err != nil {
		return nil, err
	}
	return &c.ChatTabCreateResult{WorkspaceSession: saved, Snapshot: snapshot}, nil
}
