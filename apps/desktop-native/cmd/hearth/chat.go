package main

import (
	"context"
	"encoding/json"
	"errors"
	md "github.com/JonZhang3/hearth/apps/desktop-native/internal/markdown"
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
	createAfterConfiguration                 func()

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
	timeline                   n.ListState
	minimap                    chatMinimapState
	sendAnchor                 string
	sendPositioned             bool
	history                    chatHistoryState
	snapshot                   *c.ChatThreadSnapshot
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
	composing                  bool
	expanded                   map[string]bool
	interactionBusy            bool
	questions                  map[string]*chatQuestionState
}

func (d *desktop) mountChat() {
	d.chat.views = map[string]*chatView{}
	d.loadChatCatalog()
	d.chat.stop = d.client.Subscribe(func(envelope c.RuntimeEventEnvelope) {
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
		view.input = view.draft.Snapshot().Text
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
	retain := draft.Dirty || strings.TrimSpace(draft.Text) != ""
	go func() {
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
			}
			d.window.Invalidate()
		})
	}()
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
	if d.busy || d.data.Session == nil {
		return
	}
	session := d.data.Session
	if group == "" {
		group = session.FocusedGroupID
	}
	d.busy = true
	fallback := c.ChatTabCreateInput{WorkspaceID: session.WorkspaceID, TabID: uuid.NewString(), TargetGroupID: group, OpenMode: "pinned"}
	d.chat.afterConfiguration(func() { d.startChatCreation(fallback) })
}

func (d *desktop) startChatCreation(fallback c.ChatTabCreateInput) {
	var provider string
	var saved app.ChatSelectionPreference
	if d.preferences != nil {
		provider = d.preferences.Current.LastChatProvider
		saved = d.preferences.Current.ChatSelections[provider]
	}
	catalog := d.chat.catalog
	go func() {
		ctx := context.Background()
		input := fallback
		if provider != "" {
			if len(catalog) == 0 {
				catalog, _ = d.client.ChatConfigurationCatalog(ctx)
			}
			applyNewChatSelection(&input, catalog, provider, saved)
		}
		result, err := d.client.CreateChatTab(ctx, input)
		var failure *c.RuntimeError
		if input.ModelID != nil && errors.As(err, &failure) && failure.Code == "PROVIDER_MODEL_UNAVAILABLE" {
			// Runtime rejects this selection before persisting the tab.
			result, err = d.client.CreateChatTab(ctx, fallback)
		}
		mygo.RunOnMain(func() {
			d.busy = false
			if err != nil {
				d.failure = d.tr.UserError(err, "userErrors.chat")
			} else {
				view := &chatView{}
				d.chat.views[result.Snapshot.Thread.ID] = view
				d.acceptChat(view, result.Snapshot)
				if d.data.Session != nil && d.data.Session.WorkspaceID == result.WorkspaceSession.WorkspaceID {
					d.data.Session = result.WorkspaceSession
				}
			}
			d.window.Invalidate()
		})
	}()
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
	return d.busy || d.workspaceWriting || d.explorer.autoSave.busy || view.saving || view.sending || view.composing ||
		view.movingWorkspace || view.queueBusy || view.configuration.busy || view.composerMenu.importing
}

func (d *desktop) moveEmptyChat(tab *c.ChatTab, view *chatView, id string) {
	if id == tab.WorkspaceID || d.chatMoveBusy(view) || !canMoveEmptyChat(view) ||
		view.snapshot.Thread.WorkspaceID != tab.WorkspaceID || core.ChatDraftWorkspaceBound(view.draft.Snapshot().Document) {
		return
	}
	if view.saveTimer != nil {
		view.saveTimer.Stop()
		view.saveTimer = nil
	}
	view.composerMenu.close()
	view.failure = nil
	d.busy, view.movingWorkspace = true, true
	go func() {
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
			data, err = d.owner.Select(ctx, id)
		}
		mygo.RunOnMain(func() {
			d.busy, view.movingWorkspace = false, false
			if result != nil && result.ReplacedTargetTabID != nil {
				d.releaseClosedFileViews(target, result.TargetWorkspaceSession)
				d.releaseClosedBrowsers(target, result.TargetWorkspaceSession)
				d.removeSourceDiff(*result.ReplacedTargetTabID)
			}
			switch {
			case result == nil:
				view.failure = err
				view.focusComposer = true
			case err != nil:
				// The move committed even though selecting the destination failed.
				// Keep the destination as the sole owner so reopening it is safe.
				if d.data.Session != nil && d.data.Session.WorkspaceID == result.SourceWorkspaceSession.WorkspaceID {
					d.data.Session = result.SourceWorkspaceSession
				}
				d.acceptChat(view, result.Snapshot)
				view.focusComposer = true
				d.toasts.Show(u.ToastError, d.tr.UserError(err, "userErrors.project"), u.ToastOptions{})
			default:
				d.data = data
				d.acceptChat(view, result.Snapshot)
				view.focusComposer = true
				d.updateSSHAuthenticationScope()
			}
			d.window.Invalidate()
		})
	}()
}
func (d *desktop) activateChatTab(id string) {
	if d.data.Session == nil || d.busy {
		return
	}
	next, err := core.ActivateWorkspaceTab(d.data.Session, id)
	if err != nil {
		d.failure = err.Error()
		return
	}
	previous := d.data.Session.ActiveTabID
	if d.preferences != nil && d.preferences.Current.AutoSaveMode == "on-focus-change" && previous != nil && *previous != id {
		if view := d.explorer.files[*previous]; view != nil {
			d.autoSaveFile(view)
		}
	}
	d.saveChatWorkspace(next)
}

// saveChatWorkspace serializes immutable session snapshots. Input can continue
// while IO is pending; acknowledgements must not replace a newer file draft.
type workspaceWrite struct {
	snapshot    *c.WorkspaceSession
	workspaceID string
	transform   func(*c.WorkspaceSession) *c.WorkspaceSession
	finished    func()
	failed      func()
}

func (d *desktop) saveChatWorkspace(next *c.WorkspaceSession) {
	d.saveChatWorkspaceWithFailure(next, nil)
}

func (d *desktop) saveChatWorkspaceWithFailure(next *c.WorkspaceSession, failed func()) {
	if next == nil {
		return
	}
	raw, err := json.Marshal(next)
	if err != nil {
		d.failure = err.Error()
		if failed != nil {
			failed()
		}
		return
	}
	snapshot, err := c.ParseWorkspaceSession(raw)
	if err != nil {
		d.failure = err.Error()
		if failed != nil {
			failed()
		}
		return
	}
	d.workspaceWrites = append(d.workspaceWrites, workspaceWrite{snapshot: snapshot, failed: failed})
	d.flushWorkspaceWrites()
}

// Queue file metadata reconciliation against the owning Workspace's latest
// session, even when the user switched Workspaces during the disk operation.
func (d *desktop) reconcileWorkspaceSession(id string, transform func(*c.WorkspaceSession) *c.WorkspaceSession, finished func()) {
	d.workspaceWrites = append(d.workspaceWrites, workspaceWrite{workspaceID: id, transform: transform, finished: finished})
	d.flushWorkspaceWrites()
}
func (d *desktop) flushWorkspaceWrites() {
	if d.workspaceWriting || len(d.workspaceWrites) == 0 {
		return
	}
	write := d.workspaceWrites[0]
	d.workspaceWrites[0] = workspaceWrite{}
	d.workspaceWrites = d.workspaceWrites[1:]
	d.mergeCurrentFileDrafts(write.snapshot)
	d.workspaceWriting, d.busy = true, true
	go func() {
		ctx := context.Background()
		next := write.snapshot
		var previous, saved *c.WorkspaceSession
		var err error
		if write.transform != nil {
			previous, err = d.client.GetWorkspaceSession(ctx, write.workspaceID)
			if err == nil {
				next = write.transform(previous)
			}
		}
		if err == nil && next != nil && next != previous {
			saved, err = d.client.UpdateWorkspaceSession(ctx, next)
		}
		mygo.RunOnMain(func() {
			d.workspaceWriting, d.busy = false, false
			if write.finished != nil {
				write.finished()
			}
			if err != nil {
				if write.failed != nil {
					write.failed()
				}
				d.failure = d.tr.UserError(err, "userErrors.chat")
				d.fileClose.finishing = false
				d.fileClose.approved = false
			} else if saved != nil {
				d.updateTerminalTabMetadata(saved)
				if d.data.Session != nil && d.data.Session.WorkspaceID == saved.WorkspaceID {
					d.mergeCurrentFileDrafts(saved)
					d.releaseClosedFileViews(d.data.Session, saved)
					d.releaseClosedBrowsers(d.data.Session, saved)
					d.releaseClosedDiffs(d.data.Session, saved)
					d.data.Session = saved
				} else if previous != nil {
					d.releaseClosedFileViews(previous, saved)
					d.releaseClosedBrowsers(previous, saved)
					d.releaseClosedDiffs(previous, saved)
				}
			}
			d.flushWorkspaceWrites()
			d.window.Invalidate()
		})
	}()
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
	if d.data.Session == nil || d.busy {
		return
	}
	d.mergeCurrentFileDrafts(d.data.Session)
	for _, tab := range d.data.Session.Tabs {
		if tab.TabIdentity().ID == id {
			if file, ok := tab.(*c.FileTab); ok {
				if file.ExternalPath == nil && d.explorerMutationLocked(file.WorkspaceID, file.RelativePath) {
					return
				}
				if file.DirtyDraftContent != nil {
					d.fileClose = fileCloseState{open: true, tabID: id, files: []*c.FileTab{file}, dialog: d.fileClose.dialog}
					return
				}
			}
			if _, ok := tab.(*c.TerminalTab); ok {
				d.closeTerminalTab(d.data.Session.WorkspaceID, id, false)
				return
			}
			if chat, ok := tab.(*c.ChatTab); ok {
				d.inspectChatClose(chat)
				return
			}
		}
	}
	d.removeWorkspaceTab(d.data.Session.WorkspaceID, id)
}

func (d *desktop) inspectChatClose(tab *c.ChatTab) {
	view := d.chat.views[tab.ThreadID]
	if view != nil && view.snapshot != nil && view.snapshot.Capabilities["remoteHistory"] {
		d.removeWorkspaceTab(tab.WorkspaceID, tab.ID)
		return
	}
	var draft *app.ChatDraftOwner
	if view != nil {
		draft = view.draft
	}
	d.busy = true
	go func() {
		snapshot, err := d.client.ReadWorkspaceChat(context.Background(), tab.WorkspaceID, tab.ThreadID)
		if err == nil && snapshot.Thread.Status != "running" && draft != nil {
			err = draft.Flush(context.Background())
		}
		mygo.RunOnMain(func() {
			d.busy = false
			if err != nil || snapshot.Thread.Status == "running" && !snapshot.Capabilities["remoteHistory"] {
				d.chat.close = &chatCloseState{open: true, unavailable: err != nil, tab: tab}
			} else {
				d.removeWorkspaceTab(tab.WorkspaceID, tab.ID)
			}
			d.window.Invalidate()
		})
	}()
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
	if s == nil {
		return
	}
	tr, t := d.tr, d.theme
	title, description, action := tr.ChatCloseTitle(), tr.ChatCloseDescription(), tr.ChatStopAndClose()
	if s.unavailable {
		title, description, action = tr.ChatCloseUnavailableTitle(), tr.ChatCloseUnavailableDescription(), tr.ChatCloseUnavailableAction()
	}
	t.DialogContent(ctx, &s.dialog, &s.open, u.DialogOptions{Title: title, Description: description, CloseLabel: tr.CommonClose(), AllowDismiss: func(u.DialogDismissReason) bool { return !s.busy }}, func(n.Element) {
		t.DialogHeader(ctx).Children(func() { t.DialogTitle(ctx, title); t.DialogDescription(ctx, description) })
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
				go func() {
					err := d.client.InterruptChat(context.Background(), s.tab.ThreadID)
					if err == nil && draft != nil {
						err = draft.Flush(context.Background())
					}
					mygo.RunOnMain(func() {
						s.busy = false
						s.failure = err
						if err == nil {
							s.open = false
							d.removeWorkspaceTab(s.tab.WorkspaceID, s.tab.ID)
						}
						d.window.Invalidate()
					})
				}()
			}
		})
	})
}
func (d *desktop) flushChat(view *chatView) {
	if view.saving || view.sending || view.movingWorkspace || view.draft == nil {
		return
	}
	view.saving = true
	go func() {
		err := view.draft.Flush(context.Background())
		mygo.RunOnMain(func() {
			view.saving = false
			view.failure = err
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}
func (d *desktop) sendChat(view *chatView) {
	if view.draft == nil || composerSubmitBlocked(view) || strings.TrimSpace(view.input) == "" && !hasComposerContext(view) && !hasComposerAttachments(view.draft.Snapshot().Document) {
		return
	}
	view.draft.Set(view.input, view.draft.Snapshot().Document)
	view.sending = true
	messageID := uuid.NewString()
	if view.snapshot.Thread.Status != "running" {
		view.sendAnchor, view.sendPositioned = messageID, false
	}
	view.failure = nil
	generation := view.draft.HoldSubmission()
	threadID := view.snapshot.Thread.ID
	go func() {
		err := view.draft.Flush(context.Background())
		var accepted bool
		var fresh *c.ChatThreadSnapshot
		if err == nil {
			draft := view.draft.Snapshot()
			input := c.ChatSendInput{CommandID: uuid.NewString(), ThreadID: threadID, MessageID: messageID, Content: draft.Text, Document: draft.Document, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), AllowQueue: true, ExpectedDraftRevision: &draft.Revision}
			input.ComposerDraft = &struct {
				Text     string          `json:"text"`
				Document json.RawMessage `json:"document,omitempty"`
			}{Text: draft.Text, Document: draft.Document}
			result, sendErr := d.client.StartChatTurn(context.Background(), input)
			err = sendErr
			accepted = err == nil && result.Disposition != "rejected"
			fresh, _ = d.client.ReadChat(context.Background(), input.ThreadID)
		}
		mygo.RunOnMain(func() {
			var thread *c.ChatThread
			if fresh != nil {
				thread = &fresh.Thread
			}
			if !accepted && view.sendAnchor == messageID {
				view.sendAnchor = ""
			}
			view.draft.FinishSubmission(generation, thread, accepted)
			view.sending = false
			view.input = view.draft.Snapshot().Text
			if fresh != nil {
				d.acceptChat(view, fresh)
			}
			if err != nil {
				view.failure = err
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}

func (d *desktop) flushChatsBeforeClose() bool {
	if d.chat.closing {
		return true
	}
	owners := []*app.ChatDraftOwner{}
	for _, view := range d.chat.views {
		if view.sending {
			return true
		}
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
				if d.updates.owner != nil {
					d.updates.requested = false
					d.updates.owner.AbortInstall(failure)
				}
				d.failure = d.tr.UserError(failure, "userErrors.chat")
				d.window.Invalidate()
				return
			}
			d.window.Close()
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
		if !readOnly && len(view.snapshot.Messages) == 0 && view.snapshot.Thread.Status != "running" {
			n.Column(ctx).Absolute().Top(0).Left(0).Right(detailsWidth).Bottom(*composerHeight).
				MinHeight(0).Center().Gap(24).Children(func() {
				d.logo.Render(ctx, 72)
				var selectWorkspace func(string)
				var reason string
				if canMoveEmptyChat(view) {
					selectWorkspace = func(id string) { d.moveEmptyChat(tab, view, id) }
					if core.ChatDraftWorkspaceBound(view.draft.Snapshot().Document) {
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
				if view.sessionAccess == "occupied" || view.sessionAccess == "account_missing" {
					d.chatSessionAccessNotice(ctx.Key("session-access"), view)
				}
				active := mainWorkspaceActiveTab(d.data.Session)
				d.chatComposerSurface(ctx, view, active != nil && *active == tab.ID && view.sessionAccess != "occupied" && view.sessionAccess != "account_missing")
			})
		})
		d.chatDetailsInline(ctx, view, tab.WorkspaceID, detailsWidth)
		d.chatAttachmentLightbox(ctx, view)
	})
}
