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
	// A removed Worktree, or a local one whose checkout is gone, keeps its
	// Chats readable but not runnable.
	execution, err := worktreeTranscriptExecution(service.storage, worktree)
	if err != nil {
		return nil, err
	}
	if worktree == nil || worktree.Availability != "available" && execution == "" {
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
	if execution != "" && snapshot.Thread.Status != "running" {
		snapshot.Execution = execution
	}
	return service.openChatSnapshotLocked(input, snapshot)
}

// openChatSnapshotLocked presents a Chat's view of its Worktree, creating it
// the first time the Chat is opened. The Worktree's new-chat page becomes the
// view of the Chat it started, keeping whatever was opened beside it.
func (service *ChatService) openChatSnapshotLocked(input c.ChatTabOpenInput, snapshot *c.ChatThreadSnapshot) (*c.ChatTabCreateResult, error) {
	sessions := service.sessions
	active, err := sessions.getWorktreeLocked(input.WorktreeID)
	if err != nil {
		return nil, err
	}
	view, err := sessions.viewForThreadLocked(input.WorktreeID, input.ThreadID)
	if err != nil {
		return nil, err
	}
	if view != nil {
		current, err := sessions.hydrateLocked(view)
		if err != nil {
			return nil, err
		}
		next := current
		if chat := readyChatTabForThread(current, input.ThreadID); chat != nil {
			if next, err = core.ActivateViewTab(next, chat.ID); err == nil {
				next, err = core.PinViewTab(next, chat.ID)
			}
		}
		if err != nil {
			return nil, err
		}
		if next != current {
			if _, err = sessions.updateLocked(next); err != nil {
				return nil, err
			}
		}
		saved, err := sessions.activateLocked(sessions.views[view.ViewID])
		if err != nil {
			return nil, err
		}
		return &c.ChatTabCreateResult{ChatView: saved, Snapshot: snapshot}, nil
	}
	all, err := sessions.aggregateLocked(input.WorktreeID)
	if err != nil {
		return nil, err
	}
	if core.HasViewTab(all, input.TabID) {
		return nil, errors.New("Tab identity already exists")
	}
	tab := &c.ChatTab{ViewTabBase: c.ViewTabBase{ID: input.TabID, Kind: "chat", Title: snapshot.Thread.Title, Status: "ready", CreatedAt: chatNow()}, WorktreeID: input.WorktreeID, ThreadID: input.ThreadID}
	landing, err := service.storage.DraftChat()
	if err != nil {
		return nil, err
	}
	var next *c.ChatView
	if active.IsBlankView() && landing == input.ThreadID {
		next = active
		// The browser profile belongs to this view even when its routing ID changes.
		next.ViewID = input.ThreadID
		sessions.forgetViewsLocked([]string{input.WorktreeID}, false)
	} else if left := sessions.views[input.ThreadID]; left != nil {
		// Closing a Chat once left its view behind with the other Tabs.
		if next, err = sessions.hydrateLocked(left); err != nil {
			return nil, err
		}
	} else if next, err = sessions.newViewLocked(input.WorktreeID, input.ThreadID); err != nil {
		return nil, err
	}
	if next, err = insertChatTabFirst(next, tab); err != nil {
		return nil, err
	}
	sessions.putViewLocked(next)
	saved, err := sessions.activateLocked(next)
	if err != nil {
		return nil, err
	}
	return &c.ChatTabCreateResult{ChatView: saved, Snapshot: snapshot}, nil
}

// insertChatTabFirst places a Chat's Tab first in its view's focused group.
func insertChatTabFirst(view *c.ChatView, tab *c.ChatTab) (*c.ChatView, error) {
	next, err := core.InsertViewTab(view, tab, "")
	if err != nil {
		return nil, err
	}
	for _, group := range next.TabGroups {
		if group.ID == next.FocusedGroupID && len(group.TabIDs) > 1 {
			order := append([]string{tab.ID}, slices.DeleteFunc(slices.Clone(group.TabIDs), func(id string) bool { return id == tab.ID })...)
			return core.ReorderViewGroupTabs(next, group.ID, order, "")
		}
	}
	return next, nil
}

// worktreeTranscriptExecution names why a Worktree's Chats can only be read:
// it was removed, or it is local and its checkout is gone. An SSH Worktree
// that is unavailable while its host is offline is not read this way.
func worktreeTranscriptExecution(storage *SQLiteStorage, worktree *c.Worktree) (c.ChatExecution, error) {
	if worktree == nil {
		return "", nil
	}
	switch worktree.Availability {
	case "removed":
		return c.ChatExecutionWorktreeRemoved, nil
	case "unavailable":
		binding, err := storage.ResolveWorktreeBinding(worktree.ID)
		if err != nil || binding == nil || binding.Host.Kind != "local" {
			return "", err
		}
		return c.ChatExecutionWorktreeMissing, nil
	}
	return "", nil
}
