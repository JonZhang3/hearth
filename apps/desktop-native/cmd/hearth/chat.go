package main

import (
	"context"
	"encoding/json"
	"errors"
	md "github.com/JonZhang3/hearth/apps/desktop-native/internal/markdown"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

type chatWorkspaceState struct {
	selectionSequence, lastSelectionSequence uint64
	providerSelectionSequence                map[string]uint64
	pendingConfigurations                    int
	createAfterConfiguration                 []func()

	catalog         []c.ChatConfigurationProvider
	catalogLoading  bool
	catalogFailure  error
	parser          md.Parser
	websites        map[string]*chatWebsiteResource
	linkDirectories map[[2]string]*chatDirectoryInfo
	views           map[string]*chatView
	stop            func()
	closing         bool
	createMenu      u.ContextMenuState
	close           *chatCloseState
	closeQueue      []*chatCloseState
}
type chatCloseState struct {
	open, busy, unavailable bool
	dialog                  u.DialogState
	tab                     *c.ChatTab
	failure                 error
}
type chatView struct {
	sessionAccess              string
	sessionAccessPending       bool
	workspaceID                string
	workspaceTitle             workspaceTitleState
	planBusy                   bool
	planExpanded               map[string]bool
	planStreaming              map[string]bool
	taskOpen                   map[string]bool
	messageEdit                messageEditState
	attachmentPreview          chatAttachmentPreview
	configuration              chatConfigurationState
	composerMenu               chatComposerMenuState
	composerRich               chatComposerRich
	messageCopied              map[string]time.Time
	bubbles                    map[string]*u.MessageBubbleState
	markdown                   map[string]*chatMarkdownState
	markdownInteraction        map[string]chatMarkdownInteraction
	markdownMedia              *chatMarkdownMedia
	markdownNearby             map[string]chatMarkdownNearby
	markdownWindow             chatMarkdownWindow
	markdownFrame              time.Time
	markdownRow                int
	timeline                   n.ListState
	minimap                    chatMinimapState
	pendingMessage             *c.ChatMessage
	sendAnchor                 string
	sendPositioned             bool
	history                    chatHistoryState
	snapshot                   *c.ChatThreadSnapshot
	presentation               composerDraftPresentation
	draft                      *app.ChatDraftOwner
	input                      string
	failure                    error
	loading, sending, saving   bool
	movingWorkspace            bool
	saveTimer                  *time.Timer
	detailsHidden, detailsOpen bool
	detailsWide                bool
	detailsPopover             u.MorphPopoverState
	wantedSequence             int64
	recovering                 bool
	stopping                   bool
	queueBusy                  bool
	focusComposer              bool
	consumingBrowserReference  bool
	composing                  bool
	expanded                   map[string]bool
	interactionBusy            bool
	questions                  map[string]*chatQuestionState
}

func (d *desktop) mountChat() {
	d.chat.views = map[string]*chatView{}
	d.loadChatCatalog()
	d.chat.stop = d.client.Subscribe(func(envelope c.RuntimeEventEnvelope) {
		switch envelope.Event.Type {
		case "provider.skills.changed", "plugins.changed", "provider.changed":
			mygo.RunOnMain(func() {
				changed := false
				for _, view := range d.chat.views {
					if event := envelope.Event.ProviderChanged; event != nil && event.ProviderInstanceID != view.composerMenu.skillProvider {
						continue
					}
					if view.composerMenu.opened && view.composerMenu.trigger != '@' {
						d.loadComposerSkills(view)
						changed = true
					}
				}
				if changed && d.window != nil {
					d.window.Invalidate()
				}
			})
		}
		event := envelope.Event.ChatUpdated
		if event == nil {
			return
		}
		mygo.RunOnMain(func() {
			d.refreshSourceTurnDiffs(event)
			view := d.chat.views[event.ThreadID]
			if view == nil {
				return
			}
			view.wantedSequence = max(view.wantedSequence, event.Sequence)
			if !d.acceptChatUpdate(view, event) {
				return
			}
			if d.window != nil {
				d.window.Invalidate()
			}
			if event.Invalidate {
				d.loadChat(event.ThreadID, view)
			}
		})
	})
}

// acceptChatUpdate applies the committed Thread state before invalidation reads,
// matching the original Store. An in-flight older refresh cannot restore a
// completed Turn to running or erase its final message.
func (d *desktop) acceptChatUpdate(view *chatView, event *c.ChatUpdatedEvent) bool {
	if view.snapshot != nil && view.snapshot.SnapshotSequence > event.Sequence {
		return false
	}
	next := c.ChatThreadSnapshot{}
	if view.snapshot != nil {
		next = *view.snapshot
	}
	next.Thread = event.Thread
	next.Messages = event.Messages
	next.Activities = event.Activities
	next.PendingInteractions = event.PendingInteractions
	next.ActivePlan = event.ActivePlan
	next.SnapshotSequence = event.Sequence
	d.acceptChat(view, &next)
	return true
}

func (d *desktop) acceptChat(view *chatView, snapshot *c.ChatThreadSnapshot) {
	if snapshot == nil || view.snapshot != nil && snapshot.SnapshotSequence < view.snapshot.SnapshotSequence {
		return
	}
	if d.notifications.chats != nil {
		if _, exists := d.notifications.chats.Lookup(snapshot.Thread.ID); !exists {
			d.notifications.chats.UpdateTranscript(c.ChatUpdatedEvent{ThreadID: snapshot.Thread.ID, WorkspaceID: snapshot.Thread.WorkspaceID, Sequence: snapshot.SnapshotSequence, Thread: snapshot.Thread, Messages: snapshot.Messages, Activities: snapshot.Activities, PendingInteractions: snapshot.PendingInteractions})
		}
	}
	if view.snapshot != nil && view.snapshot.Thread.Status == "running" && snapshot.Thread.Status != "running" {
		view.sessionAccess = ""
	}
	d.restorePlanSourceTab(view.snapshot, snapshot)
	view.history.retainRolledRows(view.snapshot, snapshot)
	view.snapshot = snapshot
	if pending := view.pendingMessage; pending != nil {
		for _, submission := range snapshot.Thread.ComposerSubmissions {
			if submission.MessageID == pending.ID {
				view.pendingMessage = nil
				if submission.WasQueued && view.sendAnchor == pending.ID {
					view.sendAnchor = ""
				}
				break
			}
		}
	}
	view.workspaceID = snapshot.Thread.WorkspaceID
	if snapshot.Capabilities["remoteHistory"] {
		return
	}
	if !view.messageEdit.saving && !view.messageEdit.busy && view.messageEdit.draft.MessageID == "" {
		_ = json.Unmarshal(snapshot.Thread.EditDraft, &view.messageEdit.draft)
	}
	if view.draft == nil {
		view.draft = app.NewChatDraftOwner(d.client, snapshot.Thread)
	} else {
		view.draft.Accept(snapshot.Thread)
	}
	if !view.sending && !view.composing {
		view.input = view.presentedDraft().snapshot.Text
	}
	if !view.sending && !view.recovering {
		for _, submission := range snapshot.Thread.ComposerSubmissions {
			if submission.Recovery == "pending" {
				d.recoverChatSubmission(view, submission)
				break
			}
		}
	}
}

func (d *desktop) recoverChatSubmission(view *chatView, submission c.ChatComposerSubmission) {
	view.recovering = true
	draft := view.draft.Snapshot()
	retain := draft.Dirty || strings.TrimSpace(draft.Text) != "" || hasComposerAttachments(draft.Document)
	d.runCloseWork(func() {
		snapshot, err := d.client.RestoreChatSubmission(context.Background(), submission.ThreadID, submission.CommandID, draft.Revision, retain)
		mygo.RunOnMain(func() {
			view.recovering = false
			if err != nil {
				view.failure = err
			} else {
				if view.snapshot == nil {
					view.failure = nil
				}
				d.acceptChat(view, snapshot)
				if !retain {
					d.focusRecoveredChat(view)
				}
			}
			d.window.Invalidate()
		})
	})
}
func (d *desktop) focusRecoveredChat(view *chatView) {
	if d.data == nil || d.data.Session == nil {
		return
	}
	session := d.presentedWorkspaceSession()
	if session == nil || session.ActiveTabID == nil {
		return
	}
	for _, tab := range session.Tabs {
		if chat, ok := tab.(*c.ChatTab); ok && chat.ID == *session.ActiveTabID && chat.ThreadID == view.snapshot.Thread.ID {
			view.focusComposer = true
			return
		}
	}
}
func (d *desktop) loadChat(id string, view *chatView) {
	if view.loading {
		return
	}
	view.loading = true
	workspace := view.workspaceID
	go func() {
		snapshot, err := d.client.ReadWorkspaceChat(context.Background(), workspace, id)
		mygo.RunOnMain(func() {
			if d.chat.views[id] != view {
				return
			}
			view.loading = false
			if err != nil {
				view.failure = err
			} else {
				d.acceptChat(view, snapshot)
				if snapshot.SnapshotSequence < view.wantedSequence {
					d.loadChat(id, view)
				}
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}
func (d *desktop) createChat() {
	d.createChatInGroup("")
}

func (d *desktop) createChatInGroup(group string) {
	if d.data.Session == nil || d.workspaceUnavailable(d.data.Session.WorkspaceID) {
		return
	}
	session := d.data.Session
	if group == "" {
		group = session.FocusedGroupID
	}
	fallback := c.ChatTabCreateInput{WorkspaceID: session.WorkspaceID, TabID: uuid.NewString(), TargetGroupID: group, OpenMode: "pinned"}
	type selection struct {
		provider string
		saved    app.ChatSelectionPreference
		catalog  []c.ChatConfigurationProvider
	}
	ready := make(chan selection, 1)
	d.chat.afterConfiguration(func() {
		pick := selection{catalog: d.chat.catalog}
		if d.preferences != nil {
			pick.provider = d.preferences.Current.LastChatProvider
			pick.saved = d.preferences.Current.ChatSelections[pick.provider]
		}
		ready <- pick
	})
	var result *c.ChatTabCreateResult
	d.enqueueWorkspaceOperation(session.WorkspaceID, func(ctx context.Context) (*c.WorkspaceSession, error) {
		pick := <-ready
		input := fallback
		latest, err := d.client.GetWorkspaceSession(ctx, input.WorkspaceID)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(latest.TabGroups, func(group c.WorkspaceTabGroup) bool { return group.ID == input.TargetGroupID }) {
			input.TargetGroupID = latest.FocusedGroupID
		}
		defaultInput := input
		if pick.provider != "" {
			if len(pick.catalog) == 0 {
				pick.catalog, _ = d.client.ChatConfigurationCatalog(ctx)
			}
			applyNewChatSelection(&input, pick.catalog, pick.provider, pick.saved)
		}
		result, err = d.client.CreateChatTab(ctx, input)
		var failure *c.RuntimeError
		if input.ModelID != nil && errors.As(err, &failure) && failure.Code == "PROVIDER_MODEL_UNAVAILABLE" {
			// Runtime rejects this selection before persisting the tab.
			result, err = d.client.CreateChatTab(ctx, defaultInput)
		}
		if err != nil {
			return nil, err
		}
		return result.WorkspaceSession, nil
	}, func(err error) {
		if err != nil {
			d.reportWorkspaceError(err, "userErrors.chat")
			return
		}
		view := &chatView{}
		d.chat.views[result.Snapshot.Thread.ID] = view
		d.acceptChat(view, result.Snapshot)
	})
}

func canMoveEmptyChat(view *chatView) bool {
	if view.snapshot == nil || view.draft == nil || view.snapshot.Capabilities["remoteHistory"] {
		return false
	}
	s := view.snapshot
	t := s.Thread
	return t.MessageCount == 0 && !t.ConfigurationLocked && t.Status == "idle" && t.ActiveTurnID == nil && t.LatestTurn == nil &&
		t.ArchivedAt == nil && (len(t.ArchiveOperation) == 0 || string(t.ArchiveOperation) == "null") &&
		len(s.Messages) == 0 && len(s.Activities) == 0 && len(t.ComposerSubmissions) == 0 &&
		(t.MessageQueue == nil || len(t.MessageQueue.Items) == 0)
}

func (d *desktop) chatMoveBusy(view *chatView) bool {
	return d.sidebarNavigating || d.workspaceUnavailable(view.workspaceID) || d.workspaceWritePending(view.workspaceID) || d.explorer.autoSave.busy || view.saving || view.sending || view.composing ||
		view.movingWorkspace || view.queueBusy || view.configuration.busy || view.composerMenu.importing
}

func (d *desktop) moveEmptyChat(tab *c.ChatTab, view *chatView, id string) {
	if id == tab.WorkspaceID || d.chatMoveBusy(view) || d.workspaceUnavailable(id) || d.workspaceWritePending(id) || !canMoveEmptyChat(view) ||
		view.snapshot.Thread.WorkspaceID != tab.WorkspaceID || view.presentedDraft().workspaceBound {
		return
	}
	if view.saveTimer != nil {
		view.saveTimer.Stop()
		view.saveTimer = nil
	}
	view.composerMenu.close()
	view.failure = nil
	d.movingChatWorkspaces = map[string]bool{tab.WorkspaceID: true, id: true}
	current := d.beginWorkspaceNavigation()
	view.movingWorkspace = true
	d.runCloseWork(func() {
		ctx := context.Background()
		err := view.draft.Flush(ctx)
		var result *c.ChatEmptyTabMoveResult
		var target *c.WorkspaceSession
		var data *app.ActivatedProjects
		if err == nil {
			target, err = d.client.GetWorkspaceSession(ctx, id)
			if err == nil {
				result, err = d.client.MoveEmptyChat(ctx, c.ChatEmptyTabMoveInput{ThreadID: tab.ThreadID, TabID: tab.ID, TargetWorkspaceID: id, TargetGroupID: target.FocusedGroupID})
			}
		}
		if err == nil {
			data, err = d.owner.SelectWhileCurrent(ctx, id, current)
		}
		mygo.RunOnMain(func() {
			d.movingChatWorkspaces = nil
			view.movingWorkspace = false
			d.finishChatMoveNavigation(current, target, result, data)
			view.focusComposer = true
			if result == nil {
				view.failure = err
			} else {
				d.acceptChat(view, result.Snapshot)
				if err != nil && current() {
					d.reportWorkspaceError(err, "userErrors.project")
				}
			}
			d.window.Invalidate()
		})
	})
}

func (d *desktop) finishChatMoveNavigation(current func() bool, previousTarget *c.WorkspaceSession, result *c.ChatEmptyTabMoveResult, data *app.ActivatedProjects) {
	if result != nil {
		// Both sessions committed together, even if destination activation failed.
		d.publishWorkspaceSession(nil, result.SourceWorkspaceSession)
		d.publishWorkspaceSession(previousTarget, result.TargetWorkspaceSession)
	}
	if current() {
		d.sidebarNavigating = false
		d.applyNavigation(data)
	}
}

func (d *desktop) activateChatTab(id string) {
	if d.data.Session == nil || d.workspaceUnavailable(d.data.Session.WorkspaceID) {
		return
	}
	previous := d.data.Session.ActiveTabID
	if d.preferences != nil && d.preferences.Current.AutoSaveMode == "on-focus-change" && previous != nil && *previous != id {
		if view := d.explorer.files[*previous]; view != nil {
			d.autoSaveFile(view)
		}
	}
	workspace := d.data.Session.WorkspaceID
	if !workspaceHasTab(d.presentedWorkspaceSession(), id) {
		return
	}
	if d.workspaceTabSelection == nil {
		d.workspaceTabSelection = make(map[string]*string)
	}
	intent := &id
	d.workspaceTabSelection[workspace] = intent
	d.enqueueWorkspaceOperation(workspace, func(ctx context.Context) (*c.WorkspaceSession, error) {
		return d.persistWorkspaceChange(ctx, workspace, func(current *c.WorkspaceSession) (*c.WorkspaceSession, error) {
			if !workspaceHasTab(current, id) {
				return current, nil
			}
			return core.ActivateWorkspaceTab(current, id)
		})
	}, func(err error) {
		if d.workspaceTabSelection[workspace] == intent {
			delete(d.workspaceTabSelection, workspace)
		}
		if err != nil {
			d.reportWorkspaceError(err, "userErrors.chat")
		}
	})
}

func workspaceHasTab(session *c.WorkspaceSession, id string) bool {
	return session != nil && slices.ContainsFunc(session.Tabs, func(tab c.WorkspaceTab) bool { return tab.TabIdentity().ID == id })
}

func (d *desktop) mergeCurrentFileDrafts(next *c.WorkspaceSession) {
	if next == nil {
		return
	}
	for i, item := range next.Tabs {
		file, ok := item.(*c.FileTab)
		if !ok || file.ExternalPath != nil {
			continue
		}
		if v := d.explorer.files[file.ID]; v != nil && v.draftRevision > 0 && v.draft.WorkspaceID == next.WorkspaceID {
			copy := *file
			copy.DirtyDraftContent = v.draft.DirtyDraftContent
			copy.DiskBaseline = v.draft.DiskBaseline
			next.Tabs[i] = &copy
		}
	}
}
func (d *desktop) closeChatTab(id string) {
	if d.data.Session == nil || d.workspaceUnavailable(d.data.Session.WorkspaceID) {
		return
	}
	d.mergeCurrentFileDrafts(d.data.Session)
	for _, tab := range d.data.Session.Tabs {
		if tab.TabIdentity().ID == id {
			if file, ok := tab.(*c.FileTab); ok {
				d.closeFileTab(file)
				return
			}
			if _, ok := tab.(*c.TerminalTab); ok {
				d.closeTerminalTab(d.data.Session.WorkspaceID, id, false)
				return
			}
			if chat, ok := tab.(*c.ChatTab); ok {
				d.inspectChatClose(chat)
				return
			}
			if browser, ok := tab.(*c.BrowserTab); ok {
				d.closeBrowserTab(browser)
				return
			}
		}
	}
	d.removeWorkspaceTab(d.data.Session.WorkspaceID, id)
}

type workspaceTabTarget struct{ workspace, tab string }

// presentedWorkspaceSession hides only optimistic Chat closes. The durable
// session remains the source of truth for rebasing other changes and rollback.
func (d *desktop) presentedWorkspaceSession() *c.WorkspaceSession {
	if d.data == nil {
		return nil
	}
	session := d.data.Session
	if session == nil || len(d.closingChats) == 0 && d.workspaceTabSelection[session.WorkspaceID] == nil {
		return session
	}
	for _, tab := range session.Tabs {
		id := tab.TabIdentity().ID
		if d.closingChats[workspaceTabTarget{session.WorkspaceID, id}] {
			if next, err := core.RemoveWorkspaceTabFromSession(session, id); err == nil {
				session = next
			}
		}
	}
	if selected := d.workspaceTabSelection[session.WorkspaceID]; selected != nil && workspaceHasTab(session, *selected) {
		if next, err := core.ActivateWorkspaceTab(session, *selected); err == nil {
			session = next
		}
	}
	return session
}

func (d *desktop) chatCloseConfirmationPending(id string) bool {
	if state := d.chat.close; state != nil && (state.open || state.busy) && state.tab.ID == id {
		return true
	}
	return slices.ContainsFunc(d.chat.closeQueue, func(state *chatCloseState) bool { return state.tab.ID == id })
}

func (d *desktop) inspectChatClose(tab *c.ChatTab) {
	target := workspaceTabTarget{tab.WorkspaceID, tab.ID}
	if _, closing := d.closingChats[target]; closing || d.workspaceUnavailable(tab.WorkspaceID) || d.chatCloseConfirmationPending(tab.ID) ||
		d.sidebarChatActions.changing["chat:"+tab.ThreadID] || d.sidebarChatActions.pending["chat:"+tab.ThreadID] != nil {
		return
	}
	optimistic := false
	if view := d.chat.views[tab.ThreadID]; view != nil {
		optimistic = !view.messageEdit.busy && view.snapshot != nil && view.snapshot.Thread.Status != "running"
	}
	if d.closingChats == nil {
		d.closingChats = make(map[workspaceTabTarget]bool)
	}
	d.closingChats[target] = optimistic
	var confirmation *chatCloseState
	d.enqueueWorkspaceOperation(target.workspace, func(ctx context.Context) (*c.WorkspaceSession, error) {
		session, err := d.client.GetWorkspaceSession(ctx, target.workspace)
		if err != nil {
			return nil, err
		}
		next, prompt, err := inspectWorkspaceChatClose(ctx, session, target.tab, d.client.ReadWorkspaceChat, func(ctx context.Context, threadID string) error {
			var draft *app.ChatDraftOwner
			mygo.RunOnMain(func() {
				if view := d.chat.views[threadID]; view != nil {
					draft = view.draft
				}
			})
			if draft != nil {
				return draft.Flush(ctx)
			}
			return nil
		})
		confirmation = prompt
		if err != nil || next == nil {
			return nil, err
		}
		return d.client.UpdateWorkspaceSession(ctx, next)
	}, func(err error) {
		delete(d.closingChats, target)
		if confirmation != nil {
			d.chat.closeQueue = append(d.chat.closeQueue, confirmation)
		} else if err != nil {
			d.reportWorkspaceError(err, "userErrors.chat")
		}
	})
}

// A queued edit can bind the same tab to a new Thread. Resolve the committed
// binding before checking status, flushing the draft, or offering to stop.
func inspectWorkspaceChatClose(ctx context.Context, session *c.WorkspaceSession, tabID string,
	read func(context.Context, string, string) (*c.ChatThreadSnapshot, error),
	flushDraft func(context.Context, string) error,
) (*c.WorkspaceSession, *chatCloseState, error) {
	for _, item := range session.Tabs {
		tab, ok := item.(*c.ChatTab)
		if !ok || tab.ID != tabID || tab.WorkspaceID != session.WorkspaceID {
			continue
		}
		snapshot, err := read(ctx, tab.WorkspaceID, tab.ThreadID)
		if err == nil && snapshot.Thread.Status == "running" && !snapshot.Capabilities["remoteHistory"] {
			return nil, &chatCloseState{open: true, tab: tab}, nil
		}
		if err == nil {
			err = flushDraft(ctx, tab.ThreadID)
		}
		if err != nil {
			return nil, &chatCloseState{open: true, unavailable: true, tab: tab}, err
		}
		next, err := core.RemoveWorkspaceTabFromSession(session, tab.ID)
		return next, nil, err
	}
	return nil, nil, nil
}

func (d *desktop) removeWorkspaceTab(workspace, id string) {
	d.reconcileWorkspaceSession(workspace, func(previous *c.WorkspaceSession) *c.WorkspaceSession {
		next, err := core.RemoveWorkspaceTabFromSession(previous, id)
		if err != nil {
			return previous
		}
		return next
	}, nil)
}

func (d *desktop) chatDialogs(ctx *n.Context) {
	d.theme.ContextMenuExit(ctx, &d.chat.createMenu)
	s := d.chat.close
	for !d.settings.open && (s == nil || !s.open && !s.busy) && len(d.chat.closeQueue) != 0 {
		next := d.chat.closeQueue[0]
		d.chat.closeQueue = slices.Delete(d.chat.closeQueue, 0, 1)
		if current := d.data.Session; current == nil || current.WorkspaceID != next.tab.WorkspaceID || workspaceHasTab(current, next.tab.ID) {
			d.chat.close, s = next, next
		}
	}
	if s == nil {
		return
	}
	tr, t := d.tr, d.theme
	title, description, action := tr.ChatCloseTitle(), tr.ChatCloseDescription(), tr.ChatStopAndClose()
	if s.unavailable {
		title, description, action = tr.ChatCloseUnavailableTitle(), tr.ChatCloseUnavailableDescription(), tr.ChatCloseUnavailableAction()
	}
	t.DialogContent(ctx, &s.dialog, &s.open, u.DialogOptions{Title: title, Description: description, CloseLabel: tr.CommonClose(), AllowDismiss: func(u.DialogDismissReason) bool { return !s.busy }}, func(n.Element) {
		t.DialogHeader(ctx).Children(func() {
			t.DialogTitle(ctx, title)
			t.DialogDescription(ctx, description)
			if current := d.data.Session; (current == nil || current.WorkspaceID != s.tab.WorkspaceID) && s.tab.Title != "" {
				t.DialogDescription(ctx, s.tab.Title)
			}
		})
		if s.failure != nil {
			t.FieldError(ctx, tr.UserError(s.failure, "userErrors.chat"))
		}
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: s.busy}).Clicked() {
				s.open = false
			}
			if t.Button(ctx, u.ButtonOptions{Label: action, Variant: u.ButtonDestructive, Disabled: s.busy}).Clicked() {
				s.busy = true
				var draft *app.ChatDraftOwner
				if view := d.chat.views[s.tab.ThreadID]; view != nil {
					draft = view.draft
				}
				d.enqueueWorkspaceOperation(s.tab.WorkspaceID, func(ctx context.Context) (*c.WorkspaceSession, error) {
					return d.persistWorkspaceChange(ctx, s.tab.WorkspaceID, func(current *c.WorkspaceSession) (*c.WorkspaceSession, error) {
						if !slices.ContainsFunc(current.Tabs, func(item c.WorkspaceTab) bool {
							tab, ok := item.(*c.ChatTab)
							return ok && tab.ID == s.tab.ID && tab.ThreadID == s.tab.ThreadID
						}) {
							return current, nil
						}
						if err := d.client.InterruptChat(ctx, s.tab.ThreadID); err != nil {
							return nil, err
						}
						if draft != nil {
							if err := draft.Flush(ctx); err != nil {
								return nil, err
							}
						}
						return core.RemoveWorkspaceTabFromSession(current, s.tab.ID)
					})
				}, func(err error) {
					s.busy, s.failure = false, err
					if err == nil {
						s.open = false
					}
				})
			}
		})
	})
}
func (d *desktop) flushChat(view *chatView) {
	if view.saving || view.sending || view.movingWorkspace || view.draft == nil {
		return
	}
	view.saving = true
	d.runCloseWork(func() {
		err := view.draft.Flush(context.Background())
		mygo.RunOnMain(func() {
			view.saving = false
			view.failure = err
			if err != nil && d.quitRequest != nil {
				d.cancelApplicationClose(err)
				d.failure = d.tr.UserError(err, "userErrors.chat")
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	})
}
func (d *desktop) sendChat(view *chatView) {
	if view.draft == nil || composerSubmitBlocked(view) {
		return
	}
	draft := view.draft.Snapshot()
	body, document := composerSubmissionText(view.input, draft.Document)
	if core.ChatMessageTooLong(body) {
		d.showMessageTooLong()
		return
	}
	if strings.TrimSpace(body) == "" && !hasComposerContext(view) && !hasComposerAttachments(document) {
		return
	}
	view.draft.Set(view.input, draft.Document)
	view.sending = true
	messageID := uuid.NewString()
	thread := view.snapshot.Thread
	commandID := uuid.NewString()
	createdAt := time.Now().UTC().Format(time.RFC3339Nano)
	if thread.Status != "running" && thread.ActiveTurnID == nil && (thread.MessageQueue == nil || len(thread.MessageQueue.Items) == 0) {
		mode := thread.InteractionMode
		if cfg := view.configuration.inFlight; cfg != nil && cfg.InteractionMode != nil {
			mode = *cfg.InteractionMode
		}
		view.pendingMessage = &c.ChatMessage{ID: messageID, ThreadID: thread.ID, Ordinal: thread.NextOrdinal, Role: "user", Source: "user", Stream: "assistant", Content: body, Document: document, InteractionMode: mode, Status: "pending", CreatedAt: createdAt, UpdatedAt: createdAt}
		view.sendAnchor, view.sendPositioned = messageID, false
	}
	view.failure = nil
	// A submit immediately after a configuration change belongs to that configuration.
	configurationSaved := view.configuration.saved
	generation := view.draft.HoldSubmission()
	threadID := thread.ID
	d.window.Invalidate()
	d.runCloseWork(func() {
		var err error
		if configurationSaved != nil {
			err = <-configurationSaved
		}
		if err == nil {
			err = view.draft.Flush(context.Background())
		}
		var accepted bool
		var fresh *c.ChatThreadSnapshot
		if err == nil {
			draft := view.draft.Snapshot()
			input := c.ChatSendInput{CommandID: commandID, ThreadID: threadID, MessageID: messageID, Content: body, Document: document, CreatedAt: createdAt, AllowQueue: true, ExpectedDraftRevision: &draft.Revision}
			input.ComposerDraft = &struct {
				Text     string          `json:"text"`
				Document json.RawMessage `json:"document,omitempty"`
			}{Text: draft.Text, Document: draft.Document}
			result, sendErr := d.client.StartChatTurn(context.Background(), input)
			err = sendErr
			accepted = err == nil && result.Disposition != "rejected"
			if accepted {
				fresh = result.Snapshot
			}
			if fresh == nil {
				if snapshot, readErr := d.client.ReadChat(context.Background(), threadID); readErr == nil {
					fresh = snapshot
				}
			}
		}
		mygo.RunOnMain(func() {
			if current := view.snapshot; current != nil && (fresh == nil || current.SnapshotSequence > fresh.SnapshotSequence) {
				fresh = current
			}
			if fresh != nil {
				for _, submission := range fresh.Thread.ComposerSubmissions {
					if submission.CommandID == commandID {
						accepted = true
						err = nil
						if submission.WasQueued && view.sendAnchor == messageID {
							view.sendAnchor = ""
						}
						break
					}
				}
			}
			var thread *c.ChatThread
			if fresh != nil {
				thread = &fresh.Thread
			}
			if !accepted && view.sendAnchor == messageID {
				view.sendAnchor = ""
			}
			view.draft.FinishSubmission(generation, thread, accepted)
			view.pendingMessage = nil
			view.sending = false
			view.input = view.presentedDraft().snapshot.Text
			if fresh != nil {
				d.acceptChat(view, fresh)
			}
			d.flushChatConfiguration(view)
			if !accepted {
				d.focusRecoveredChat(view)
				if err == nil {
					err = errors.New("Chat submission rejected")
				}
				d.reportWorkspaceError(err, "userErrors.chat")
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	})
}

func (d *desktop) flushChatsBeforeClose() bool {
	if d.chat.closing {
		return true
	}
	owners := []*app.ChatDraftOwner{}
	for _, view := range d.chat.views {
		if view.saveTimer != nil {
			view.saveTimer.Stop()
		}
		if view.draft != nil && view.draft.Snapshot().Dirty {
			owners = append(owners, view.draft)
		}
	}
	if len(owners) == 0 {
		return false
	}
	d.chat.closing = true
	go func() {
		var failure error
		for _, owner := range owners {
			failure = errors.Join(failure, owner.Flush(context.Background()))
		}
		mygo.RunOnMain(func() {
			d.chat.closing = false
			if failure != nil {
				d.cancelApplicationClose(failure)
				d.failure = d.tr.UserError(failure, "userErrors.chat")
				d.window.Invalidate()
				return
			}
			d.resumeApplicationClose()
		})
	}()
	return true
}

func (d *desktop) chatContent(ctx *n.Context, tab *c.ChatTab) {
	view := d.chat.views[tab.ThreadID]
	if view == nil {
		view = &chatView{workspaceID: tab.WorkspaceID}
		d.chat.views[tab.ThreadID] = view
		d.loadChat(tab.ThreadID, view)
	}
	t, tr := d.theme, d.tr
	if view.snapshot == nil {
		n.Column(ctx).Fill().Center().Gap(8).Children(func() {
			if view.failure == nil || view.loading {
				t.Spinner(ctx, tr.ChatLoading())
				n.Text(ctx, tr.ChatLoading()).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
				return
			}
			t.FieldError(ctx, tr.UserError(view.failure, "userErrors.chat"))
			if t.Button(ctx, u.ButtonOptions{Label: tr.ChatRetryEarlier(), Variant: u.ButtonGhost}).Clicked() {
				d.loadChat(tab.ThreadID, view)
			}
		})
		return
	}
	frame := n.Box(ctx).Key(tab.ThreadID).Fill().MinWidth(0).MinHeight(0).Background(t.Tokens.Color("background"))
	wide := frame.LayoutBounds().W >= 800
	if wide != view.detailsWide {
		view.detailsWide = wide
		view.detailsOpen = false
		ctx.AnimationFrame()
	}
	frame.Children(func() {
		detailsWidth := d.chatDetailsInlineWidth(frame, view, tab.WorkspaceID)
		composerHeight := n.Local(frame, "composer-height", func() float32 { return 0 })
		readOnly := view.snapshot.Capabilities["remoteHistory"]
		if !readOnly && view.sessionAccess != "occupied" && view.pendingMessage == nil && len(view.snapshot.Messages) == 0 && view.snapshot.Thread.Status != "running" {
			n.Column(ctx).Absolute().Top(0).Left(0).Right(detailsWidth).Bottom(*composerHeight).
				MinHeight(0).Center().Gap(24).Children(func() {
				d.logo.Render(ctx, 72)
				var selectWorkspace func(string)
				var reason string
				if canMoveEmptyChat(view) {
					selectWorkspace = func(id string) { d.moveEmptyChat(tab, view, id) }
					if view.presentedDraft().workspaceBound {
						reason = d.tr.ChatWorkspaceMoveBlocked()
					}
				}
				d.workspaceTitlePicker(ctx, &view.workspaceTitle, selectWorkspace, reason != "" || d.chatMoveBusy(view), reason)
			})
		} else {
			d.chatTimeline(ctx, view, detailsWidth, *composerHeight)
		}
		background := t.Tokens.Color("background")
		lane := n.Column(ctx).Key("composer-lane").Absolute().Left(0).Right(detailsWidth).Bottom(0).
			Padding(40, 20, 16, 20).AlignItems(n.Center).PassThrough().
			LinearGradient(n.LinearGradient{Angle: 180, Stops: []n.GradientStop{
				{At: 0, Color: background.Alpha(0)}, {At: .35, Color: background.Alpha(.95)}, {At: 1, Color: background},
			}})
		lane.Draw(func(_ *n.Painter, bounds n.Rect) {
			// Reserve the laid-out overlay height inside the scroll content,
			// including when an approval, banner or draft changes that height.
			if *composerHeight != bounds.H {
				*composerHeight = bounds.H
				d.window.Invalidate()
			}
		})
		lane.Children(func() {
			n.Column(ctx).FillWidth().MaxWidth(768).Children(func() {
				if view.failure != nil {
					t.FieldError(ctx, tr.UserError(view.failure, "userErrors.chat"))
				}
				if readOnly {
					n.Text(ctx, tr.ChatAgentsReadOnly()).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
					return
				}
				if view.sessionAccess == "" && !view.sessionAccessPending && view.snapshot.Thread.MessageCount > 0 && view.snapshot.Thread.Status != "running" {
					d.inspectChatSessionAccess(view)
				}
				if view.sessionAccess == "occupied" {
					d.chatWriterNotice(ctx.Key("writer-notice"), view)
					return
				}
				if view.sessionAccess == "account_missing" {
					d.chatMissingAccountNotice(ctx.Key("session-access"), view)
				}
				active := mainWorkspaceActiveTab(d.presentedWorkspaceSession())
				d.chatComposerSurface(ctx, view, active != nil && *active == tab.ID && view.sessionAccess != "account_missing")
			})
		})
		d.chatDetailsInline(ctx, view, tab.WorkspaceID, detailsWidth)
		d.chatAttachmentLightbox(ctx, view)
	})
}
