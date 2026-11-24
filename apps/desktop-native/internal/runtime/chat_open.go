package runtime

import (
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"slices"
)

// OpenTab validates durable Thread ownership before changing a Worktree. A
// notification/history target cannot rebind a tab or revive an archived Thread.
func (service *ChatService) OpenTab(input c.ChatTabOpenInput) (*c.ChatTabCreateResult, error) {
	if input.ThreadID == "" || input.WorktreeID == "" || input.TabID == "" || input.TargetGroupID == "" {
		return nil, errors.New("Chat requires Thread, Worktree, Tab and group identities")
	}
	if input.OpenMode != "preview" && input.OpenMode != "pinned" {
		return nil, errors.New("invalid Chat open mode")
	}
	worktree, err := service.storage.GetWorktree(input.WorktreeID)
	if err != nil {
		return nil, err
	}
	if worktree == nil || worktree.Availability != "available" {
		return nil, sshPromptError("WORKTREE_NOT_AVAILABLE", "The selected Worktree is unavailable.")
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
		threads, listErr := service.storage.ListChatThreads(snapshot.Thread.WorktreeID)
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
	if snapshot.Thread.WorktreeID != input.WorktreeID || snapshot.Thread.ArchivedAt != nil {
		return nil, errors.New("Chat is no longer available in this Worktree")
	}
	return service.openChatSnapshotLocked(input, snapshot)
}

func (service *ChatService) openChatSnapshotLocked(input c.ChatTabOpenInput, snapshot *c.ChatThreadSnapshot) (*c.ChatTabCreateResult, error) {
	current, err := service.sessions.getWorktreeLocked(input.WorktreeID)
	if err != nil {
		return nil, err
	}
	var next *c.WorktreeSession
	for _, candidate := range current.Tabs {
		if chat, ok := candidate.(*c.ChatTab); ok && chat.ThreadID == input.ThreadID && chat.Status == "ready" {
			if input.OpenMode == "pinned" {
				pinned, err := core.PinWorktreeTab(current, chat.ID)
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
			return &c.ChatTabCreateResult{WorktreeSession: current, Snapshot: snapshot}, nil
		}
		if candidate.TabIdentity().ID == input.TabID {
			return nil, errors.New("Tab identity already exists")
		}
	}
	if !slices.ContainsFunc(current.TabGroups, func(group c.WorktreeTabGroup) bool { return group.ID == input.TargetGroupID }) {
		return nil, sshPromptError("WORKTREE_TAB_GROUP_NOT_FOUND", "The selected Tab Group is unavailable.")
	}
	if next == nil && err == nil {
		tab := &c.ChatTab{WorktreeTabBase: c.WorktreeTabBase{ID: input.TabID, Kind: "chat", Title: snapshot.Thread.Title, Status: "ready", CreatedAt: chatNow()}, WorktreeID: input.WorktreeID, ThreadID: input.ThreadID}
		if input.OpenMode == "preview" {
			next, err = core.InsertWorktreePreviewTab(current, tab, input.TargetGroupID)
		} else {
			next, err = core.InsertWorktreeTab(current, tab, input.TargetGroupID)
		}
	}
	if err != nil {
		return nil, err
	}
	saved, err := service.sessions.updateLocked(next)
	if err != nil {
		return nil, err
	}
	return &c.ChatTabCreateResult{WorktreeSession: saved, Snapshot: snapshot}, nil
}
