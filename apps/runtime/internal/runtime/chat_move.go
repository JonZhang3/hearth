package runtime

import (
	"context"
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
			return nil, sshPromptError("CHAT_MOVE_NOT_EMPTY", "Only an unsent Chat can move to another Worktree.")
		}
		// The Worktree created for this Chat has the files it was checked for.
		own := thread.Checkout != nil && thread.Checkout.WorktreeID == input.TargetWorktreeID &&
			containsAll(thread.Checkout.Paths, draftWorktreePaths(thread.DraftDocument))
		if !own && core.ChatDraftWorktreeBound(thread.DraftDocument) {
			return nil, sshPromptError("CHAT_MOVE_CONTEXT_BOUND", "Remove Worktree context before moving this Chat.")
		}
		var hosts []string
		for _, id := range []string{thread.WorktreeID, input.TargetWorktreeID} {
			worktree, err := service.storage.GetWorktree(id)
			if err != nil {
				return nil, err
			}
			binding, err := service.storage.ResolveWorktreeBinding(id)
			if err != nil {
				return nil, err
			}
			if worktree == nil || worktree.Availability != "available" || binding == nil {
				return nil, sshPromptError("WORKTREE_NOT_AVAILABLE", "An available Worktree is required.")
			}
			hosts = append(hosts, executionHostKey(binding.Host))
			// The desktop holds an unsent Chat wherever it will run, but its
			// attachments are files here, which no SSH host can read.
			// The same goes for this computer's Chats and plugins that the draft references.
			if id == input.TargetWorktreeID && binding.Host.Kind != "local" && (chatDocumentHasAttachments(thread.DraftDocument) || chatDocumentReferencesLocal(thread.DraftDocument)) {
				return nil, sshPromptError("CHAT_MOVE_ATTACHMENTS_BOUND", "Remove the attachments, referenced Chats and plugins before moving this Chat to an SSH host.")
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
		// Without a Tab, the Chat must be the draft, the new-chat page; its
		// page moves with it.
		landing := input.TabID == ""
		var page, left *c.ChatView
		if landing {
			id, err := service.storage.DraftChat()
			if err != nil {
				return nil, err
			}
			if id != thread.ID {
				return nil, sshPromptError("CHAT_TAB_NOT_FOUND", "The Chat Tab is unavailable.")
			}
			if left, page, err = service.sessions.moveDraftPageLocked(thread.WorktreeID, input.TargetWorktreeID); err != nil {
				return nil, err
			}
			target = page
		}
		var replaced *string
		var moved *c.ChatView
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
			if core.HasViewTab(all, input.TabID) {
				return nil, errors.New("invalid target Tab")
			}
			owned.WorktreeID = input.TargetWorktreeID
			if moved, err = service.sessions.newViewLocked(input.TargetWorktreeID, view.ViewID); err != nil {
				return nil, err
			}
			moved.Sidebar.Width, moved.Sidebar.ContentWidth, moved.Sidebar.Visible = view.Sidebar.Width, view.Sidebar.ContentWidth, false
			moved.Sidebar.SourceControl.ViewMode = view.Sidebar.SourceControl.ViewMode
			moved.Sidebar.SourceControl.HistoryViewMode = view.Sidebar.SourceControl.HistoryViewMode
			moved.Sidebar.SourceControl.SectionHeights = view.Sidebar.SourceControl.SectionHeights
			if moved, err = insertChatTabFirst(moved, owned); err != nil {
				return nil, err
			}
			// The old view is forgotten, ending its Terminals, only once the
			// move commits; a failed move keeps it as it was.
			if source, err = service.sessions.presentedWithoutLocked(thread.WorktreeID, view.ViewID); err != nil {
				return nil, err
			}
			target = moved
		}
		thread.WorktreeID, thread.Checkout = input.TargetWorktreeID, plannedCheckout(input.Checkout)
		if hosts[0] != hosts[1] {
			// Each host has its own Providers and accounts, and what an Agent may
			// do there without asking is decided for it alone.
			thread.ProviderInstanceID, thread.ModelID, thread.ModelOptions = nil, nil, map[string]any{}
			thread.ProviderAccountID = nil
			thread.RuntimeMode, thread.AutoAcceptPermissions = "provider-default", false
		}
		thread.UpdatedAt = chatNow()
		service.storage.mu.Lock()
		err = service.storage.transaction(func() error {
			if err := service.storage.moveChatLocked(context.Background(), thread.ID, thread.WorktreeID); err != nil {
				return err
			}
			if _, err := service.storage.writeChatThreadLocked(&thread); err != nil {
				return err
			}
			if left != nil {
				if err := service.storage.deleteChatViewsLocked(context.Background(), []string{left.ViewID}); err != nil {
					return err
				}
			}
			for _, session := range []*c.ChatView{source, target} {
				if left != nil && session.ViewID == left.ViewID {
					continue
				}
				if err := service.storage.writeChatViewLocked(context.Background(), session, session.UpdatedAt); err != nil {
					return err
				}
			}
			return nil
		})
		service.storage.mu.Unlock()
		if err != nil {
			return nil, err
		}
		if moved != nil {
			// The moved view keeps the old one's ID, so the old one goes first.
			service.sessions.forgetViewsLocked([]string{moved.ViewID}, true)
		}
		for _, session := range []*c.ChatView{source, target} {
			if left == nil || session.ViewID != left.ViewID {
				service.sessions.commitPersistedLocked(session)
			}
		}
		if left != nil {
			service.sessions.forgetViewsLocked([]string{left.ViewID}, true)
			if source, err = service.sessions.getWorktreeLocked(left.WorktreeID); err != nil {
				return nil, err
			}
		}
		if page != nil {
			// Moving the draft presents nothing: the target keeps showing the
			// Chat the person chose there until they open its new-chat page.
			if target, err = service.sessions.getWorktreeLocked(input.TargetWorktreeID); err != nil {
				return nil, err
			}
		}
		if moved != nil {
			if target, err = service.sessions.activateLocked(moved); err != nil {
				return nil, err
			}
		}
		return &c.ChatEmptyTabMoveResult{SourceView: source, TargetView: target, ReplacedTargetTabID: replaced}, nil
	}()
	service.sessions.mu.Unlock()
	service.sessions.drainNotifications()
	if err != nil {
		return nil, err
	}
	result.Snapshot, err = service.publish(input.ThreadID)
	return result, err
}

// DraftPageDirty reports whether the page a draft would leave in source holds
// a changed file no other view shows. Such a page cannot follow the draft.
func (s *ChatViewStore) DraftPageDirty(source string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	left := s.views[source]
	if left == nil {
		return false
	}
	return slices.ContainsFunc(left.Tabs, func(item c.ViewTab) bool {
		tab, ok := item.(*c.FileTab)
		return ok && s.dirtyUnsharedFileLocked(left, tab.ID)
	})
}

// dirtyUnsharedFileLocked reports whether a File Tab of a view holds a change
// no other view of its Worktree shows.
func (s *ChatViewStore) dirtyUnsharedFileLocked(view *c.ChatView, tabID string) bool {
	shared := s.files[fileRef{view.WorktreeID, tabID}]
	return shared != nil && shared.DirtyDraftContent != nil && !s.shownElsewhereLocked(view.WorktreeID, view.ViewID, tabID)
}

// moveDraftPageLocked builds the new-chat page the draft takes to target:
// the target's own page with the Terminals, browsers and simulators of the
// page it leaves, which is returned as left when there is one. File and Diff
// Tabs show the Worktree the draft leaves, so they close; the desktop has
// already saved or discarded their changes, and a file still changed refuses
// the move. Terminals keep running where they started.
func (s *ChatViewStore) moveDraftPageLocked(source, target string) (left, page *c.ChatView, err error) {
	if _, err = s.getWorktreeLocked(target); err != nil {
		return nil, nil, err
	}
	if page = s.views[target]; page != nil {
		if page, err = s.hydrateLocked(page); err != nil {
			return nil, nil, err
		}
	} else if page, err = core.CreateBlankChatView(target); err != nil {
		return nil, nil, err
	}
	if stored := s.views[source]; stored != nil {
		if left, err = cloneSession(stored); err != nil {
			return nil, nil, err
		}
	}
	if left == nil {
		return nil, page, nil
	}
	if page, err = s.carryViewLocked(left, page, false); err != nil {
		return nil, nil, err
	}
	return left, page, nil
}

// carryViewLocked adds to page what left takes along when it moves to page's
// Worktree: its Terminals, browsers, simulators and Chat, and its right Sidebar.
// With files it also takes the read-only files from outside any Worktree.
func (s *ChatViewStore) carryViewLocked(left, page *c.ChatView, files bool) (_ *c.ChatView, err error) {
	source, target := left.WorktreeID, page.WorktreeID
	for _, item := range left.Tabs {
		var carried c.ViewTab
		switch tab := item.(type) {
		case *c.FileTab:
			if files && tab.ExternalPath != nil {
				copy := *tab
				copy.WorktreeID = target
				carried = &copy
			} else if s.dirtyUnsharedFileLocked(left, tab.ID) {
				return nil, &c.RuntimeError{Code: "CHAT_DRAFT_FILES_DIRTY", Message: "Save or discard the changed files before choosing another Worktree."}
			}
		case *c.TerminalTab:
			if c.IsScriptRunTab(tab.ID) {
				continue
			}
			copy := *tab
			copy.WorktreeID = nil
			if runs := tab.RunsIn(source); runs != target {
				copy.WorktreeID = &runs
			}
			carried = &copy
		case *c.ChatTab:
			copy := *tab
			copy.WorktreeID = target
			carried = &copy
		case *c.BrowserTab:
			copy := *tab
			copy.WorktreeID = target
			carried = &copy
		case *c.SimulatorTab:
			copy := *tab
			copy.WorktreeID = target
			carried = &copy
		}
		if carried == nil || core.HasViewTab(page, carried.TabIdentity().ID) {
			continue
		}
		if slices.Contains(left.Sidebar.TabIDs, carried.TabIdentity().ID) {
			page, err = core.InsertViewSidebarTab(page, carried)
		} else {
			page, err = core.InsertViewTab(page, carried, "")
		}
		if err != nil {
			return nil, err
		}
	}
	// The page keeps its right Sidebar as the user arranged it: open, as
	// wide and with the same tools. File explorer expansion and Source
	// Control state describe a Worktree, so the target's own stay.
	sidebar := left.Sidebar
	sidebar.TabIDs, sidebar.ActiveTabID = page.Sidebar.TabIDs, page.Sidebar.ActiveTabID
	if active := left.Sidebar.ActiveTabID; active != nil && slices.Contains(sidebar.TabIDs, *active) {
		sidebar.ActiveTabID = active
	}
	sidebar.SourceControl, sidebar.ExplorerExpanded = page.Sidebar.SourceControl, page.Sidebar.ExplorerExpanded
	page.Sidebar = sidebar
	if target == c.HomeWorktreeID {
		// The home directory is not for browsing, so the file tools close.
		for _, tool := range []string{"file-explorer", "source-control"} {
			if page, err = core.CloseViewSidebarTool(page, tool); err != nil {
				return nil, err
			}
		}
	}
	// The browsers keep their sign-ins.
	if page.Browser.ProfileScopeID == "" {
		page.Browser.ProfileScopeID = left.Browser.ProfileScopeID
	}
	if page, err = normalizeSession(page); err != nil {
		return nil, err
	}
	return page, nil
}

// rehomeDraft moves the draft alone to fresh's Worktree, where its page cannot
// follow: what was typed stays, the model is the one chosen for the target's
// host, and the page it leaves keeps its Tabs. A draft that refers to its
// Worktree's files, or that was sent meanwhile, stays where it is as an
// unsent Chat, and fresh becomes the draft.
func (service *ChatService) rehomeDraft(id string, fresh c.ChatThread) (*c.ChatTabCreateResult, error) {
	if native, err := service.storage.readChatNativeSession(id); err != nil {
		return nil, err
	} else if native != nil {
		return service.landOnNewDraft(fresh)
	}
	storage := service.storage
	moved := false
	storage.mu.Lock()
	err := storage.transaction(func() error {
		thread, err := storage.chatThreadLocked(id)
		if err != nil {
			return err
		}
		if thread.MessageCount != 0 || thread.ArchivedAt != nil || thread.ActiveTurnID != nil || thread.Status != "idle" ||
			len(thread.ComposerSubmissions) > 0 || core.ChatDraftWorktreeBound(thread.DraftDocument) {
			return nil
		}
		thread.WorktreeID, thread.Checkout = fresh.WorktreeID, nil
		thread.ProviderInstanceID, thread.ModelID, thread.ModelOptions = fresh.ProviderInstanceID, fresh.ModelID, fresh.ModelOptions
		thread.ProviderAccountID = fresh.ProviderAccountID
		thread.RuntimeMode, thread.InteractionMode = fresh.RuntimeMode, fresh.InteractionMode
		thread.AutoAcceptPermissions = fresh.AutoAcceptPermissions
		thread.UpdatedAt = chatNow()
		if err := storage.moveChatLocked(context.Background(), thread.ID, thread.WorktreeID); err != nil {
			return err
		}
		if _, err := storage.writeChatThreadLocked(thread); err != nil {
			return err
		}
		moved = true
		return nil
	})
	storage.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if !moved {
		return service.landOnNewDraft(fresh)
	}
	current, err := service.sessions.GetActiveView(fresh.WorktreeID)
	if err != nil {
		return nil, err
	}
	snapshot, err := service.publish(id)
	return &c.ChatTabCreateResult{ChatView: current, Snapshot: snapshot}, err
}

// landOnNewDraft makes fresh the draft, on its Worktree's new-chat page.
func (service *ChatService) landOnNewDraft(fresh c.ChatThread) (*c.ChatTabCreateResult, error) {
	if err := service.storage.CreateDraftChat(fresh); err != nil {
		return nil, err
	}
	current, err := service.sessions.GetActiveView(fresh.WorktreeID)
	if err != nil {
		return nil, err
	}
	snapshot, err := service.publish(fresh.ID)
	return &c.ChatTabCreateResult{ChatView: current, Snapshot: snapshot}, err
}
