package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	md "github.com/JonZhang3/hearth/apps/desktop/internal/markdown"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

type chatAreaState struct {
	// Use the last Chat area width until the new frame is measured.
	frameWidth float32
	// unbound configures the Composer shown before any Project exists;
	// unboundDefault is the default Chat model from Settings it starts with.
	unbound                                         *chatView
	unboundDefault                                  *c.ModelSelection
	unboundDefaultsRequested, unboundDefaultsLoaded bool
	contextPicker                                   *chatContextPicker
	agentPanes                                      map[string]*agentPane
	// agentListFocus is the status group an Agents list scrolls to when it
	// next opens, by parent Chat; agentBusy holds Agents with an action pending.
	agentListFocus map[string]string
	forwarded      *forwardedWords // What a child's row asked to show; see takeForwarded.
	agentBusy      map[string]bool
	// sideOpening holds the parents whose side chat is being forked, so a
	// repeated request does not fork twice.
	sideOpening                              map[string]bool
	side                                     sideChatUI
	selectionSequence, lastSelectionSequence uint64
	providerSelectionSequence                map[string]uint64
	pendingConfigurations                    int
	createAfterConfiguration                 []func()

	composerBranches map[composerRepository]*composerBranchList
	composerBases    map[composerRepository]*composerBase

	catalog          []c.ChatConfigurationProvider
	catalogLoading   bool
	catalogLoaded    bool // a catalog has arrived at least once
	catalogFailure   error
	parser           md.Parser
	images           chatImageCache
	websites         map[string]*chatWebsiteResource
	references       map[string]chatReferenceState // by the Chat's Thread
	externalFolders  map[string][]string
	pathNavigation   uint64
	linkDirectories  map[[2]string]*chatDirectoryInfo
	views            map[string]*chatView
	mcpAuthRequired  map[chatMcpScope]map[string]c.McpAuthorizationResult
	mcpAuthDismissed map[string]map[string]bool // Chat ID to dismissed managed MCP IDs.
	// landing holds each Worktree's new-chat page; landingShown records the
	// active Tab the page was opened over, so activating any Tab dismisses it.
	landing      map[string]*chatLanding
	landingShown map[string]string
	// landingText waits to be put into the Composer of a new-chat page.
	landingText chatLandingText
	// leavingDraft continues taking the draft to another Worktree once its
	// page's files are closed.
	leavingDraft *draftLeave
	stop         func()
	closing      bool
	// draftLossTold lets Hearth quit without text that an unreachable host
	// cannot save, once the person was told.
	draftLossTold bool
}
type chatView struct {
	// unbound marks the Composer shown before any Project exists: it has no
	// Thread, and its configuration chooses what a new Chat starts with.
	unbound bool
	// clearing is set while the new Chat that takes this one's place is made ready.
	clearing bool
	// context is rebuilt by each Chat build for the Composer's Project and
	// Worktree pickers.
	context     chatComposerContext
	checkout    checkoutState
	projection  chatTimelineProjection
	turnChanges map[string]*chatTurnChangesState
	// agentRequests holds what this Chat's children ask, by Agent, each in a
	// view of its own whose agentRequest names the request.
	agentRequests map[string]*chatView
	agentRequest  string
	// agentsListState scrolls this Chat's Agents list.
	agentsListState n.ListState
	// agentTranscript marks a child Agent's read-only transcript, which has
	// no Chat of its own in the Runtime.
	agentTranscript              bool
	sessionAccess                string
	sessionAccessPending         bool
	afterSessionAccess           func()
	afterMirror                  func()
	sessionAccessGeneration      uint64
	sessionAccessCheckedAt       time.Time // Last completed inspection, to skip repeated tab activations.
	sessionAccessActive          bool      // The Chat was the focused tab at the last build.
	sessionAccessStale           bool      // A settled Turn needs a background re-check.
	worktreeID                   string
	worktreeTitle                worktreeTitleState
	planBusy                     bool
	planChoice                   planChoiceState
	planDisclosures              map[string]*chatPlanDisclosure
	taskOpen                     map[string]bool
	messageEdit                  messageEditState
	attachmentPreview            u.ImageLightboxState
	sentAnnotationOpen           map[string]string
	configuration                chatConfigurationState
	composerHeight               float32 // Last measured overlay height for this Chat.
	composerChrome, composerLine float32 // the Composer's height besides its text and attachments; its text's one line
	composerMenu                 chatComposerMenuState
	composerRich                 chatComposerRich
	suggestion                   chatSuggestionState
	composerTyped                bool                 // Text changed since Hearthling last looked.
	hearthlingCue                assets.HearthlingAct // What it reacts to in the next build.
	messageCopied                map[string]time.Time
	bubbles                      map[string]*u.MessageBubbleState
	sentTexts                    map[string]sentChatText
	lit                          chatLitMessages
	sentWords                    map[string]c.AgentUserMessages // Of children, by message; see userWords.
	markdown                     map[string]*chatMarkdownState
	markdownInteraction          map[string]chatMarkdownInteraction
	markdownMedia                *chatMarkdownMedia
	markdownImageSizes           map[chatMarkdownMediaKey]chatMarkdownImageSize
	markdownNearby               map[string]chatMarkdownNearby
	markdownWindow               chatMarkdownWindow
	markdownExtents              map[string]chatMarkdownExtent
	markdownPreparing            bool
	markdownFrame                time.Time
	markdownRow                  int
	markdownWarmup               chatMarkdownWarmup
	markdownLayout               chatTimelineMarkdownLayout
	reading                      n.ListReading
	timeline                     n.ListState
	minimap                      chatMinimapState
	pendingSendID                string
	flight                       *chatSendFlight
	sendTail                     chatSendTail
	composerBox                  n.Rect                    // the Composer as last laid out, in window DIPs
	composerText                 n.Rect                    // the Composer's text as last laid out
	messageColumn                n.Rect                    // the transcript's message column as last laid out
	composerGutter               float32                   // the Composer lane's side margin
	top                          float32                   // where the Chat begins, below the Tabs, in window DIPs
	sendRowExtra                 float32                   // what a sent message's row shows besides its copy, as last measured
	draftImages                  map[string]chatDraftImage // the Composer's picture cards by ID
	timelineTop                  float32                   // the transcript list's top edge as last laid out
	beforeSend                   *c.ChatThreadSnapshot
	scroll                       chatTimelineScroll
	newMessages                  chatNewMessages
	history                      chatHistoryState
	snapshot                     *c.ChatThreadSnapshot
	presentation                 composerDraftPresentation
	draft                        *app.ChatDraftOwner
	input                        string
	loadFailed                   bool
	loadEpoch                    uint64 // The connection of its host when it was last read.
	hostLost                     bool   // Its host is out of reach, so nothing can be sent.
	loading, sending, saving     bool
	resyncAfterLoad              bool
	opening                      bool // An open request will bring the first snapshot.
	composerHeld                 bool // While the Chat moves or takes a message back.
	saveTimer                    *time.Timer
	reloadTimer                  *time.Timer // Throttles full reloads while a Turn streams.
	prewarmedAt                  time.Time   // Last Provider warm-up request for this draft.
	sideChatsCollapsed           bool
	sideChatList                 n.ListState
	sideChatOrder                sideChatOrder
	detailsHidden, detailsWide   bool
	detailsLayoutReady           bool
	detailsCompactOpen           bool
	detailsTriggerFrame          time.Time
	// detailsGone records that the Provider session was archived or deleted;
	// detailsGoneHid records whether that hid an inline details card the user
	// had showing, so restoring the session brings it back.
	detailsGone, detailsGoneHid bool
	wantedSequence              int64
	recovering                  bool
	stopping                    bool
	queueBusy                   bool
	queueExpanded               bool
	focusComposer               bool
	composing                   bool
	expanded                    map[string]bool
	imageAspects                map[string]float32         // generated images' width over height, by activity ID
	toolOutputs                 map[string]*chatToolOutput // by stored activity ID
	expandedOwners              map[string][]string        // an open disclosure's enclosing disclosures
	disclosureScope             []string                   // the disclosures whose content is building
	interactionBusy             bool
	questions                   map[string]*chatQuestionState
}

func (d *desktop) mountChat() {
	d.chat.views = map[string]*chatView{}
	d.loadChatCatalog()
	d.chat.stop = d.subscribeWorkbenchEventBatches(isChatWindowEvent, d.applyChatEventBatch)
	d.loadPluginApprovals()
	d.loadPluginMarks()
	d.loadAgentAvatarOwners()
}

// acceptChatUpdate applies the committed Thread state before the view reloads.
// An older refresh cannot reopen a completed Turn or erase its final message.
func (d *desktop) acceptChatUpdate(view *chatView, event *c.ChatUpdatedEvent) bool {
	if view.snapshot != nil && (view.snapshot.Thread.ID != event.Thread.ID || view.snapshot.SnapshotSequence > event.Sequence || event.Sequence > 0 && view.snapshot.SnapshotSequence == event.Sequence) {
		return false
	}
	if event.BaseSequence != nil {
		next, ok := c.ApplyChatDelta(view.snapshot, event)
		if ok {
			d.acceptChat(view, next)
		}
		return ok
	}
	next := c.ChatThreadSnapshot{}
	if view.snapshot != nil {
		next = *view.snapshot
	}
	if event.Agents != nil {
		next.Agents = event.Agents
	}
	// Every update carries the parent's complete side chat list.
	next.SideChats = event.SideChats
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
	if snapshot == nil || view.snapshot != nil && (snapshot.Thread.ID != view.snapshot.Thread.ID || snapshot.SnapshotSequence < view.snapshot.SnapshotSequence) {
		return
	}
	if queue := snapshot.Thread.MessageQueue; queue == nil || len(queue.Items) == 0 {
		view.queueExpanded = false
	}
	if d.notifications.chats != nil {
		if _, exists := d.notifications.chats.Lookup(snapshot.Thread.ID); !exists {
			d.notifications.chats.UpdateTranscript(c.ChatUpdatedEvent{ThreadID: snapshot.Thread.ID, WorktreeID: snapshot.Thread.WorktreeID, Sequence: snapshot.SnapshotSequence, Thread: snapshot.Thread, Messages: snapshot.Messages, Activities: snapshot.Activities, PendingInteractions: snapshot.PendingInteractions})
		}
	}
	if view.snapshot != nil && view.snapshot.Thread.Status == "running" && snapshot.Thread.Status != "running" {
		view.recheckSessionAccessAfterTurn()
	}
	// Plans without a timeline error still report failure at their action surface.
	if view.snapshot != nil && view.snapshot.Thread.Status == "running" && snapshot.Thread.Status == "failed" && d.toasts != nil {
		if turn := snapshot.Thread.LatestTurn; turn != nil && !slices.ContainsFunc(snapshot.Activities, func(a c.ChatActivity) bool {
			return a.EventType == "turn.failed" && (chatTimelineEntry{activity: &a}).turnID() == turn.TurnID
		}) {
			for _, message := range snapshot.Messages {
				var doc struct{ SourcePlan *c.ChatPlanRequest }
				if message.Role == "user" && (chatTimelineEntry{message: &message}).turnID() == turn.TurnID && json.Unmarshal(message.Document, &doc) == nil && doc.SourcePlan != nil {
					d.toasts.Show(u.ToastError, d.tr.PlanUiImplementationFailed(), u.ToastOptions{})
					break
				}
			}
		}
	}
	// A queued submission gets its own entrance only when it joins the transcript.
	if previous := view.snapshot; previous != nil && previous.Thread.MessageQueue != nil && len(previous.Thread.MessageQueue.Items) != 0 {
		var dispatched *c.ChatMessage
		for i := range snapshot.Messages {
			msg := &snapshot.Messages[i]
			if msg.Role == "user" && msg.Source == "user" && (dispatched == nil || msg.Ordinal > dispatched.Ordinal) &&
				slices.ContainsFunc(previous.Thread.MessageQueue.Items, func(item c.ChatQueuedMessage) bool { return item.MessageID == msg.ID }) &&
				!slices.ContainsFunc(previous.Messages, func(old c.ChatMessage) bool { return old.ID == msg.ID }) {
				dispatched = msg
			}
		}
		if dispatched != nil && view.minimap.window == nil {
			view.beginSendScroll(dispatched.ID)
		}
	}
	generation := view.history.generation
	view.history.retainRolledRows(view.snapshot, snapshot)
	if generation != view.history.generation {
		view.leaveChatHistory()
		view.minimap.questions.index = nil
	}
	if len(snapshot.SideChats) > 0 {
		if d.chat.side.seen == nil {
			d.chat.side.seen = map[string]int{}
		}
		for _, side := range snapshot.SideChats {
			if _, seen := d.chat.side.seen[side.ThreadID]; !seen {
				d.chat.side.seen[side.ThreadID] = side.MessageCount
			}
		}
	}
	if view.snapshot == nil || !reflect.DeepEqual(view.snapshot.SideChats, snapshot.SideChats) {
		view.sideChatOrder = sideChatOrder{}
	}
	if previous := view.snapshot; previous != nil && !snapshot.Execution.TranscriptOnly() {
		d.releaseUnusedAnnotationDrawings(previous.Thread, snapshot.Thread)
	}
	view.snapshot = snapshot
	view.suggestion.follow(snapshot)
	if len(view.questions) > 0 {
		pending := snapshot.PendingInteractions
		if pending == nil && snapshot.Thread.Status == "running" {
			pending = snapshot.Activities
		}
		for id := range view.questions {
			if !slices.ContainsFunc(pending, func(a c.ChatActivity) bool { return a.ID == id && a.Kind == "user-input" && a.Status == "pending" }) {
				delete(view.questions, id)
			}
		}
	}
	view.settleSendTimeline(snapshot)
	view.worktreeID = snapshot.Thread.WorktreeID
	if snapshot.Execution.TranscriptOnly() {
		return
	}
	if edit := &view.messageEdit; !edit.saving && !edit.busy && edit.saveError == nil && !bytes.Equal(edit.base, snapshot.Thread.EditDraft) {
		var restored c.ChatMessageEditDraft
		if len(snapshot.Thread.EditDraft) == 0 || json.Unmarshal(snapshot.Thread.EditDraft, &restored) == nil {
			edit.base, edit.draft = snapshot.Thread.EditDraft, restored
		}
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
	retain := draft.Dirty || strings.TrimSpace(draft.Text) != "" || hasComposerAttachments(draft.Document) || len(view.presentedDraft().strip.Contexts) > 0
	d.runCloseWork(func() {
		snapshot, err := d.client.RestoreChatSubmission(context.Background(), submission.ThreadID, submission.CommandID, draft.Revision, retain)
		mygo.RunOnMain(func() {
			view.recovering = false
			if err != nil {
				d.showChatError(d.tr.ErrorTitlesRestoreMessage(), err)
			} else {
				d.acceptChat(view, snapshot)
				// The message returns to the Composer, or stays marked unsent when
				// newer text already fills it; either way one toast says why.
				if submission.Status == "failed" {
					d.showChatSendFailure(submission.CommandID, errors.New(submission.Error), chatSubmissionFailure(snapshot, submission.MessageID))
				}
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
	session := d.presentedChatView()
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

// showChatSendFailure reports a message the Provider never started, in words
// a user can act on rather than the Provider's raw error. failure is the one
// the Runtime recorded, if it did.
func (d *desktop) showChatSendFailure(id string, err error, failure *c.ChatActivity) {
	if d.toasts == nil {
		return
	}
	description := d.tr.UserError(err, "userErrors.chatSend")
	if failure != nil {
		switch failure.Payload["reason"] {
		case c.ChatFailureSignIn:
			description = d.tr.UserErrorsAuth()
		case c.ChatFailureProviderStart:
			description = d.tr.UserErrorsChatProviderLaunch()
		case c.ChatFailureUsageLimit, c.ChatFailureProviderBusy:
			description = chatFailureCause(d.tr, failure.Payload, time.Now())
		}
	}
	d.toasts.Show(u.ToastError, d.tr.ChatFailureUnsent(), u.ToastOptions{ID: id, Description: description})
}

// chatSubmissionFailure finds why the Turn of a message failed.
func chatSubmissionFailure(snapshot *c.ChatThreadSnapshot, messageID string) *c.ChatActivity {
	if snapshot == nil {
		return nil
	}
	for i := range snapshot.Messages {
		if snapshot.Messages[i].ID != messageID {
			continue
		}
		turn := (chatTimelineEntry{message: &snapshot.Messages[i]}).turnID()
		for j := range snapshot.Activities {
			if a := &snapshot.Activities[j]; a.EventType == "turn.failed" && (chatTimelineEntry{activity: a}).turnID() == turn {
				return a
			}
		}
	}
	return nil
}

// showChatError reports a Chat action that failed; no error means none did.
func (d *desktop) showChatError(title string, err error) {
	if err != nil {
		d.toastError(title, err, "userErrors.chat")
	}
}

func (d *desktop) loadChat(id string, view *chatView) {
	if view.loading {
		return
	}
	view.loading = true
	worktree := view.worktreeID
	view.loadEpoch = d.worktreeConnectionEpoch(worktree)
	if view.snapshot == nil && view.minimap.questions.sequence == 0 {
		d.readChatQuestions(view, id, worktree)
	}
	go func() {
		snapshot, err := d.client.ReadWorktreeChat(context.Background(), worktree, id)
		mygo.RunOnMain(func() {
			if d.chat.views[id] != view {
				return
			}
			previous := view.snapshot
			beforeSend, input := view.beforeSend, view.input
			loadFailed := view.loadFailed
			view.loading = false
			view.loadFailed = err != nil
			resync := view.resyncAfterLoad
			view.resyncAfterLoad = false
			if err != nil {
				// The Chat itself shows a host that is out of reach.
				if !d.sshOutOfReach(worktree) {
					d.showChatError(d.tr.ErrorTitlesOpenChat(), err)
				}
			} else {
				d.acceptChat(view, snapshot)
				if !resync && view.snapshot != nil && view.snapshot.SnapshotSequence < view.wantedSequence {
					d.reloadChat(id, view)
				}
			}
			localChanged := loadFailed != view.loadFailed || beforeSend != view.beforeSend || input != view.input
			if d.window != nil && (err != nil || d.chatUpdateNeedsFrame(id, previous, view.snapshot, localChanged)) {
				d.window.Invalidate()
			}
			if resync {
				d.loadChat(id, view)
			}
		})
	}()
}

// A transport gap must reread even when a snapshot from before the gap is still in flight.
func (d *desktop) resyncChat(id string, view *chatView) {
	if view.loading {
		view.resyncAfterLoad = true
		return
	}
	d.loadChat(id, view)
}

// chatStreamingReloadInterval bounds full reloads during a running Turn. Each
// update event already carries the transcript window; the reload only refreshes
// what the event omits (paging, versions, capabilities), so it can trail.
const chatStreamingReloadInterval = 400 * time.Millisecond

// reloadChat refreshes the full snapshot after an update event. A running Turn
// publishes on every Provider delta, so reloads coalesce on a short timer
// instead of running back to back; a settled Chat reloads immediately.
func (d *desktop) reloadChat(id string, view *chatView) {
	if view.snapshot == nil || view.snapshot.Thread.Status != "running" {
		if view.reloadTimer != nil {
			view.reloadTimer.Stop()
			view.reloadTimer = nil
		}
		d.loadChat(id, view)
		return
	}
	if view.reloadTimer != nil {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(chatStreamingReloadInterval, func() {
		mygo.RunOnMain(func() {
			if view.reloadTimer != timer {
				return
			}
			view.reloadTimer = nil
			if d.chat.views[id] == view {
				d.loadChat(id, view)
			}
		})
	})
	view.reloadTimer = timer
}

// createChat shows the presented Worktree's new-chat page. Its Chat gets a
// Tab, and a Sidebar row, only once its first message is sent.
func (d *desktop) createChat() {
	if session := d.presentedChatView(); session != nil {
		d.createChatInWorktree(session.WorktreeID)
	}
}

// canStartChat reports whether createChat has a Worktree to start in.
func (d *desktop) canStartChat() bool {
	session := d.presentedChatView()
	return session != nil && !d.worktreeBlocked(session.WorktreeID) && d.worktreeAvailable(d.newChatWorktree(session.WorktreeID))
}

// createChatWith starts a new Chat with text in its Composer.
func (d *desktop) createChatWith(text string) {
	session := d.presentedChatView()
	if session == nil {
		return
	}
	d.chat.landingText = chatLandingText{worktree: d.newChatWorktree(session.WorktreeID), text: text}
	d.createChat()
}

func (d *desktop) createChatInGroupWithResult(group string, created func(*c.ChatTabCreateResult, error)) {
	if d.data.Session == nil || d.worktreeBusy(d.data.Session.WorktreeID) {
		return
	}
	session := d.data.Session
	if group == "" {
		group = session.FocusedGroupID
	}
	fallback := c.ChatTabCreateInput{WorktreeID: session.WorktreeID, TabID: uuid.NewString(), TargetGroupID: group, OpenMode: "pinned"}
	type selection struct {
		provider string
		saved    app.ChatSelectionPreference
		catalog  []c.ChatConfigurationProvider
	}
	ready := make(chan selection, 1)
	d.chat.afterConfiguration(func() {
		pick := selection{catalog: d.chat.catalog}
		if d.preferences != nil && d.chatWorktreeIsLocal(session.WorktreeID) {
			pick.provider = d.preferences.Current.LastChatProvider
			pick.saved = d.preferences.Current.ChatSelections[pick.provider]
		}
		ready <- pick
	})
	var result *c.ChatTabCreateResult
	d.enqueueWorktreeOperation(session.WorktreeID, func(ctx context.Context) (*c.ChatView, error) {
		pick := <-ready
		input := fallback
		latest, err := d.client.GetChatView(ctx, input.WorktreeID)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(latest.TabGroups, func(group c.ViewTabGroup) bool { return group.ID == input.TargetGroupID }) {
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
		return result.ChatView, nil
	}, func(err error) {
		if err != nil {
			if created != nil {
				created(nil, err)
			} else {
				d.toastError(d.tr.ErrorTitlesCreateChat(), err, "userErrors.chat")
			}
			return
		}
		view := d.chat.views[result.Snapshot.Thread.ID]
		if view == nil {
			view = &chatView{}
		}
		d.chat.views[result.Snapshot.Thread.ID] = view
		d.acceptChat(view, result.Snapshot)
		if created != nil {
			created(result, nil)
		}
	})
}

func canMoveEmptyChat(view *chatView) bool {
	if view.snapshot == nil || view.draft == nil || chatOnHost(view.snapshot) {
		return false
	}
	s := view.snapshot
	t := s.Thread
	// Attaching a file hands an SSH Chat to its host, where it then stays.
	return s.Execution == "" && t.MessageCount == 0 && !t.ConfigurationLocked && t.Status == "idle" && t.ActiveTurnID == nil && t.LatestTurn == nil &&
		t.ArchivedAt == nil && (len(t.ArchiveOperation) == 0 || string(t.ArchiveOperation) == "null") &&
		len(s.Messages) == 0 && !s.HasConversationActivity() && len(t.ComposerSubmissions) == 0 &&
		(t.MessageQueue == nil || len(t.MessageQueue.Items) == 0)
}

func (d *desktop) chatMoveBusy(view *chatView) bool {
	return d.sidebarNavigating || d.worktreeBusy(view.worktreeID) || d.worktreeWritePending(view.worktreeID) || d.explorer.autoSave.busy || view.saving || view.sending || view.composing ||
		view.composerHeld || view.queueBusy || view.configuration.busy || view.composerMenu.importing || view.checkout.saving
}

// chatPresented reports whether the main area shows tab's Chat.
func (d *desktop) chatPresented(tab *c.ChatTab) bool {
	session := d.presentedChatView()
	if session == nil || session.WorktreeID != tab.WorktreeID {
		return false
	}
	if d.isChatLanding(tab) {
		return d.chatLandingVisible(session)
	}
	active := mainViewActiveTab(session)
	return active != nil && *active == tab.ID
}

// moveEmptyChat moves an unsent Chat to another Worktree, where fresh, when
// set, has it start in a new one. done, when set, learns whether the move
// committed. The window follows a Chat that it shows.
func (d *desktop) moveEmptyChat(tab *c.ChatTab, view *chatView, id string, fresh *c.ChatCheckout, done func(bool)) {
	if id == tab.WorktreeID || d.chatMoveBusy(view) || d.worktreeBusy(id) || d.worktreeWritePending(id) || !canMoveEmptyChat(view) ||
		view.snapshot.Thread.WorktreeID != tab.WorktreeID || view.presentedDraft().worktreeBound && id != view.checkout.created {
		if done != nil {
			done(false)
		}
		return
	}
	if view.saveTimer != nil {
		view.saveTimer.Stop()
		view.saveTimer = nil
	}
	view.composerMenu.close()
	landing := d.isChatLanding(tab)
	d.movingChatWorktrees = map[string]bool{tab.WorktreeID: true, id: true}
	current := func() bool { return false }
	if d.chatPresented(tab) {
		current = d.beginWorktreeNavigation()
	}
	view.composerHeld = true
	d.runCloseWork(func() {
		ctx := context.Background()
		err := view.draft.Flush(ctx)
		var result *c.ChatEmptyTabMoveResult
		var target *c.ChatView
		var data *app.ActivatedProjects
		if err == nil {
			target, err = d.client.GetChatView(ctx, id)
			if err == nil {
				input := c.ChatEmptyTabMoveInput{ThreadID: tab.ThreadID, TabID: tab.ID, TargetWorktreeID: id, TargetGroupID: target.FocusedGroupID, Checkout: fresh}
				if landing {
					input.TabID = ""
				}
				result, err = d.client.MoveEmptyChat(ctx, input)
			}
		}
		if err == nil && landing && current() {
			// The person follows the draft to the target's new-chat page.
			var page *c.ChatView
			if page, err = d.client.ActivateChatView(ctx, id, id); err == nil {
				result.TargetView = page
			}
		}
		if err == nil {
			data, err = d.owner.SelectWhileCurrent(ctx, id, current)
		}
		mygo.RunOnMain(func() {
			d.movingChatWorktrees = nil
			view.composerHeld = false
			d.finishChatMoveNavigation(current, target, result, data)
			view.focusComposer = true
			if done != nil {
				defer done(result != nil)
			}
			if result == nil {
				d.showChatError(d.tr.ErrorTitlesMoveChat(), err)
			} else {
				d.acceptChat(view, result.Snapshot)
				d.selectLocalChatModel(view)
				d.releaseEndedChat(tab.ThreadID)
				if landing {
					d.moveChatLanding(tab.WorktreeID, id, current() && d.explorer.autoSave.pendingNavigation == nil)
				}
				if err != nil && current() {
					d.toastError(d.tr.ErrorTitlesOpenProject(), err, "userErrors.project")
				}
			}
			d.window.Invalidate()
		})
	})
}

func (d *desktop) finishChatMoveNavigation(current func() bool, previousTarget *c.ChatView, result *c.ChatEmptyTabMoveResult, data *app.ActivatedProjects) {
	if result != nil {
		// Both sessions committed together, even if destination activation failed.
		d.publishChatView(nil, result.SourceView)
		d.publishChatView(previousTarget, result.TargetView)
	}
	if current() {
		d.sidebarNavigating = false
		d.applyNavigation(data)
	}
}

func (d *desktop) activateChatTab(id string) {
	if d.data.Session == nil || d.worktreeBusy(d.data.Session.WorktreeID) {
		return
	}
	session := d.presentedChatView()
	d.revealMainTab(session, id)
	for _, raw := range session.Tabs {
		if target, ok := raw.(*c.ChatTab); ok && target.ID == id {
			if d.mirrorBeforeChatNavigation(target.ThreadID, func() {
				mode := "preview"
				if sidebarChatIsPinned(session, c.ChatSummary{TabID: &target.ID, ThreadID: target.ThreadID}) {
					mode = "pinned"
				}
				d.startExistingChatNavigation(target.ThreadID, target.WorktreeID, mode)
			}) {
				return
			}
			break
		}
	}
	d.dismissChatLanding(d.data.Session.WorktreeID)
	previous := d.data.Session.ActiveTabID
	if d.preferences != nil && d.preferences.Current.AutoSaveMode == "on-focus-change" && previous != nil && *previous != id {
		if view := d.explorer.files[*previous]; view != nil {
			d.autoSaveFile(view)
		}
	}
	worktree := d.data.Session.WorktreeID
	if !viewHasTab(d.presentedChatView(), id) {
		return
	}
	if d.viewTabSelection == nil {
		d.viewTabSelection = make(map[string]*string)
	}
	intent := &id
	d.viewTabSelection[worktree] = intent
	d.rightSidebar.focusedTool = focusedSidebarTool{}
	d.enqueueWorktreeOperation(worktree, func(ctx context.Context) (*c.ChatView, error) {
		return d.persistWorktreeChange(ctx, worktree, func(current *c.ChatView) (*c.ChatView, error) {
			if !viewHasTab(current, id) {
				return current, nil
			}
			return core.ActivateViewTab(current, id)
		})
	}, func(err error) {
		if d.viewTabSelection[worktree] == intent {
			delete(d.viewTabSelection, worktree)
		}
		if err != nil {
			d.toastError(d.tr.ErrorTitlesOpenChat(), err, "userErrors.chat")
		}
	})
}

func viewHasTab(session *c.ChatView, id string) bool {
	return session != nil && slices.ContainsFunc(session.Tabs, func(tab c.ViewTab) bool { return tab.TabIdentity().ID == id })
}

func (d *desktop) mergeCurrentFileDrafts(next *c.ChatView) {
	if next == nil {
		return
	}
	for i, item := range next.Tabs {
		file, ok := item.(*c.FileTab)
		if !ok || file.ExternalPath != nil {
			continue
		}
		if v := d.explorer.files[file.ID]; v != nil && v.draftRevision > 0 && v.draft.WorktreeID == next.WorktreeID {
			copy := *file
			copy.DirtyDraftContent = v.draft.DirtyDraftContent
			copy.DiskBaseline = v.draft.DiskBaseline
			next.Tabs[i] = &copy
		}
	}
}
func (d *desktop) closeChatTab(id string) {
	if d.data.Session == nil || d.worktreeBusy(d.data.Session.WorktreeID) {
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
				// A command keeps running when its output leaves a view;
				// it stops from the commands menu.
				if c.IsScriptRunTab(id) {
					d.removeViewTab(d.data.Session.WorktreeID, id)
					return
				}
				if id == viewOwningChatTab(d.data.Session) {
					// An agent Terminal's own view presents it; it closes
					// from its Sidebar row.
					return
				}
				d.closeTerminalTab(d.data.Session.WorktreeID, id, false)
				return
			}
			if _, ok := tab.(*c.ChatTab); ok {
				// The Chat is what its view presents; it cannot close there.
				return
			}
			if simulator, ok := tab.(*c.SimulatorTab); ok {
				d.closeSimulatorTab(simulator)
				return
			}
			if browser, ok := tab.(*c.BrowserTab); ok {
				d.closeBrowserTab(browser)
				return
			}
		}
	}
	d.removeViewTab(d.data.Session.WorktreeID, id)
}

type viewTabTarget struct{ worktree, tab string }

// presentedChatView hides only optimistic Chat closes. The durable
// session remains the source of truth for rebasing other changes and rollback.
func (d *desktop) presentedChatView() *c.ChatView {
	if d.data == nil {
		return nil
	}
	session := d.data.Session
	if session == nil || len(d.closingChats) == 0 && d.viewTabSelection[session.WorktreeID] == nil {
		return session
	}
	for _, tab := range session.Tabs {
		id := tab.TabIdentity().ID
		if d.closingChats[viewTabTarget{session.WorktreeID, id}] {
			if next, err := core.RemoveViewTab(session, id); err == nil {
				session = next
			}
		}
	}
	if selected := d.viewTabSelection[session.WorktreeID]; selected != nil && viewHasTab(session, *selected) {
		if next, err := core.ActivateViewTab(session, *selected); err == nil {
			session = next
		}
	}
	return session
}

func (d *desktop) inspectChatClose(tab *c.ChatTab) {
	target := viewTabTarget{tab.WorktreeID, tab.ID}
	if _, closing := d.closingChats[target]; closing || d.worktreeBusy(tab.WorktreeID) || d.chatEndings.pending(tab.ThreadID) ||
		d.sidebarChatActions.changing["chat:"+tab.ThreadID] || d.sidebarChatActions.departing("chat:"+tab.ThreadID) {
		return
	}
	// Closing a settled Chat whose Provider session is archived archives it
	// in Hearth. A running Chat or an in-flight edit keeps the normal close
	// flow, which confirms the stop and waits for the edit.
	if view := d.chat.views[tab.ThreadID]; view.providerSessionArchived() && !view.sessionAccessPending &&
		view.snapshot.Thread.Status != "running" && !view.messageEdit.busy && view.messageEdit.writeDone == nil {
		d.mirrorProviderSession(view, tab, false, func(error) {
			// A restored session or a failed mirror can leave the tab open.
			if d.data.Session != nil && d.data.Session.WorktreeID == tab.WorktreeID && viewHasTab(d.data.Session, tab.ID) {
				d.beginChatClose(tab)
			}
		})
		return
	}
	d.beginChatClose(tab)
}

// Worktree operations run off the UI thread. An edit acknowledgement may start
// another save for text typed while the previous request was in flight.
func (d *desktop) flushChatTabDrafts(ctx context.Context, threadID string) error {
	var owner *app.ChatDraftOwner
	for {
		var done chan struct{}
		var err error
		mygo.RunOnMain(func() {
			if view := d.chat.views[threadID]; view != nil {
				owner = view.draft
				done, err = view.messageEdit.writeDone, view.messageEdit.saveError
			}
		})
		if err != nil {
			return err
		}
		if done == nil {
			break
		}
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if owner != nil {
		err := owner.Flush(ctx)
		if err != nil {
			mygo.RunOnMain(func() { d.chatDraftSaveFailed(d.chat.views[threadID], err) })
		}
		return err
	}
	return nil
}

func (d *desktop) removeViewTab(worktree, id string) {
	d.reconcileChatView(worktree, func(previous *c.ChatView) *c.ChatView {
		next, err := core.RemoveViewTab(previous, id)
		if err != nil {
			return previous
		}
		return next
	}, nil)
}

func (d *desktop) chatDraftSaveFailed(view *chatView, err error) {
	if view == nil {
		return
	}
	d.showChatError(d.tr.ErrorTitlesSaveDraft(), err)
	if chatDraftConflict(err) {
		d.loadChat(view.snapshot.Thread.ID, view)
	}
}

// flushChat saves what is typed. A host that is out of reach gets it once it is
// back; the Chat shows that state itself.
func (d *desktop) flushChat(view *chatView) {
	if d.sshOutOfReach(view.worktreeID) || view.saving || view.sending || view.composerHeld || view.draft == nil {
		return
	}
	view.saving = true
	d.runCloseWork(func() {
		err := view.draft.Flush(context.Background())
		mygo.RunOnMain(func() {
			view.saving = false
			if err != nil {
				d.chatDraftSaveFailed(view, err)
				if d.quitRequest != nil {
					d.cancelApplicationClose(err)
				}
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	})
}
func (d *desktop) sendChat(view *chatView) {
	d.submitChat(view, c.ChatSendDirect)
}

func (d *desktop) submitChat(view *chatView, mode c.ChatSendMode) {
	if view.draft == nil || composerSubmitBlocked(view) {
		return
	}
	if d.runClearCommand(view, view.input, func() { d.discardComposerDraft(view) }) {
		return
	}
	draft := view.draft.Snapshot()
	body, document := composerSubmissionText(view.input, draft.Document)
	if len(view.presentedDraft().strip.Images) > 0 && !d.annotationImagesSupported(view) {
		d.toasts.Show(u.ToastWarning, d.tr.AnnotationImageUnsupported(), u.ToastOptions{})
		return
	}
	if core.ChatMessageTooLong(body) {
		d.showMessageTooLong()
		return
	}
	if strings.TrimSpace(body) == "" && !hasComposerContext(view) && !hasComposerAttachments(document) {
		return
	}
	if question, ok := sideChatCommand(body); mode == c.ChatSendDirect && ok && !hasComposerAttachments(document) && d.canOpenSideChat(view) {
		// The Provider's own side chat command opens Hearth's side chat.
		d.clearComposer(view)
		d.openNewSideChat(view, question)
		return
	}
	if view.plannedCheckout() != nil {
		// The message waits in the Composer until its branch or Worktree is ready.
		d.startCheckout(view, d.tr.ChatFailureUnsent(), func() { d.submitChat(view, mode) })
		return
	}
	view.history.recall = composerRecall{}
	view.draft.Set(view.input, draft.Document)
	view.sending = true
	view.hearthlingCue = assets.HearthlingSend
	messageID := uuid.NewString()
	view.pendingSendID = messageID
	thread := view.snapshot.Thread
	commandID := uuid.NewString()
	createdAt := time.Now().UTC().Format(time.RFC3339Nano)
	idle := thread.Status != "running" && thread.ActiveTurnID == nil && (thread.MessageQueue == nil || len(thread.MessageQueue.Items) == 0)
	if idle {
		view.beforeSend = view.snapshot
	}
	// A direct message joins the transcript at once, even during a Turn; a
	// queued one waits in the queue, which shows it arriving.
	if idle || mode == c.ChatSendDirect {
		d.launchSendFlight(view, messageID, body, document, !idle)
	}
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
			input := c.ChatSendInput{CommandID: commandID, ThreadID: threadID, MessageID: messageID, Content: body, Document: document, CreatedAt: createdAt, Mode: mode, ExpectedDraftRevision: &draft.Revision}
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
						break
					}
				}
			}
			var thread *c.ChatThread
			if fresh != nil {
				thread = &fresh.Thread
			}
			view.draft.FinishSubmission(generation, thread, accepted)
			if accepted {
				runs := ""
				if fresh != nil {
					runs = fresh.Thread.WorktreeID
				}
				d.promoteChatLanding(threadID, runs)
				d.rememberAgentModels(body, document)
			}
			if !accepted {
				view.dropPendingSend()
			}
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
				var failure *c.RuntimeError
				if errors.As(err, &failure) && failure.Code == "PROVIDER_SESSION_OCCUPIED" {
					view.invalidateSessionAccess()
					view.sessionAccess = "occupied"
				} else {
					d.showChatSendFailure(commandID, err, nil)
				}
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
	owners := map[*app.ChatDraftOwner]*chatView{}
	for _, view := range d.chat.views {
		if view.messageEdit.saveError != nil {
			if chatDraftConflict(view.messageEdit.saveError) {
				d.cancelApplicationClose(view.messageEdit.saveError)
			} else {
				d.saveMessageEdit(view, view.messageEdit.failedCancel)
			}
			return true
		}
		if view.saveTimer != nil {
			view.saveTimer.Stop()
		}
		if view.draft != nil && view.draft.ViewSnapshot().Dirty {
			if d.chat.draftLossTold && d.sshOutOfReach(view.worktreeID) {
				continue
			}
			owners[view.draft] = view
		}
	}
	if len(owners) == 0 {
		return false
	}
	d.chat.closing = true
	go func() {
		var failure error
		for owner, view := range owners {
			if err := owner.Flush(context.Background()); err != nil {
				failure = errors.Join(failure, err)
				mygo.RunOnMain(func() {
					if !d.sshOutOfReach(view.worktreeID) {
						d.chatDraftSaveFailed(view, err)
						return
					}
					// It cannot be saved now, and must not keep Hearth from quitting.
					d.chat.draftLossTold = true
					host := d.sshAuth.targets[d.worktreeSSHProfile(view.worktreeID)].Label
					d.toasts.Show(u.ToastError, d.tr.ErrorTitlesSaveDraft(), u.ToastOptions{Description: d.tr.RemoteHostOfflineDraft(host)})
				})
			}
		}
		mygo.RunOnMain(func() {
			d.chat.closing = false
			if failure != nil {
				d.cancelApplicationClose(failure)
				d.window.Invalidate()
				return
			}
			d.resumeApplicationClose()
		})
	}()
	return true
}

// readChatAgain reads a Chat that failed to load once its host is back.
func (d *desktop) readChatAgain(id string, view *chatView) {
	if view.snapshot == nil && view.loadFailed && !view.loading && view.loadEpoch != d.worktreeConnectionEpoch(view.worktreeID) {
		d.loadChat(id, view)
	}
}

func (d *desktop) chatContent(ctx *n.Context, tab *c.ChatTab) {
	view := d.chat.views[tab.ThreadID]
	if view == nil {
		view = &chatView{worktreeID: tab.WorktreeID}
		d.chat.views[tab.ThreadID] = view
		d.loadChat(tab.ThreadID, view)
	}
	t, tr := d.theme, d.tr
	d.readChatAgain(tab.ThreadID, view)
	view.hostLost = d.sshOutOfReach(view.worktreeID)
	if view.snapshot == nil {
		if d.remoteHostOffline(ctx, view.worktreeID, view.loadFailed) {
			return
		}
		n.Column(ctx).Fill().Center().Gap(8).Children(func() {
			if !view.loadFailed || view.loading {
				t.Spinner(ctx, tr.ChatLoading())
				n.Text(ctx, tr.ChatLoading()).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
				return
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.ChatRetryEarlier(), Variant: u.ButtonGhost}).Clicked() {
				d.loadChat(tab.ThreadID, view)
			}
		})
		return
	}
	d.keepRemoteChatCatalog(view)
	frame := n.Box(ctx).Key(tab.ThreadID).Fill().MinWidth(0).MinHeight(0).Background(t.Tokens.Color("background"))
	if d.elementShortcut(frame, shortcuts.ChatFocus) && !ctx.ShortcutRepeated() {
		view.focusComposer = true
	}
	if d.elementShortcut(frame, shortcuts.ChatSide) && !ctx.ShortcutRepeated() && !d.isChatLanding(tab) {
		d.toggleSideChat(view)
	}
	if d.elementShortcut(frame, shortcuts.ChatArchive) && !ctx.ShortcutRepeated() {
		// Archive only a ready Chat that navigation reports as archivable.
		if summary, ok := d.sidebarChats.active["chat:"+tab.ThreadID]; ok && tab.Status == "ready" && summary.CanArchive != nil && *summary.CanArchive {
			reduced := ctx.Preferences().ReduceMotion
			d.endingChat(summary.WorktreeID, summary.ThreadID, true, func() { d.runSidebarChatAction(summary, "archive", "", n.Rect{}, reduced) })
		}
	}
	// A Chat's frame mounts anew when it is presented, with no width on its
	// first frame. That is not a narrow window: until it is measured, use the
	// width the Chat area last had, so the details card keeps its place.
	view.top = frame.LayoutBounds().Y
	width := frame.LayoutBounds().W
	if width > 0 {
		d.chat.frameWidth = width
	} else if !view.detailsLayoutReady {
		width = d.chat.frameWidth
	}
	wide := width >= 800
	if width > 0 && (!view.detailsLayoutReady || wide != view.detailsWide) {
		// The floating card starts closed each time; the inline card keeps its own choice.
		view.detailsCompactOpen = false
		view.detailsLayoutReady = true
		view.detailsWide = wide
		ctx.AnimationFrame()
	}
	// A Chat whose Provider session is gone has nothing to act on in the
	// details card, so hide it by default; the toolbar toggle still opens it.
	if gone := view.providerSessionGone(); gone != view.detailsGone {
		view.detailsGone = gone
		if gone {
			view.detailsCompactOpen = false
			view.detailsGoneHid = !view.detailsHidden
			view.detailsHidden = true
		} else if view.detailsGoneHid {
			view.detailsGoneHid, view.detailsHidden = false, false
		}
	}
	frame.Children(func() {
		detailsPresence, detailsWidth := d.chatDetailsLayout(ctx, frame, view, tab.WorktreeID)
		readOnly := view.snapshot.Execution.TranscriptOnly()
		if view.sessionAccessResolving() || view.sessionAccessStale && view.sessionAccessInspectable() {
			d.inspectChatSessionAccess(view)
		}
		// Another app may archive or delete the Provider session while this Chat
		// is in the background; re-check whenever it becomes the focused tab.
		active := mainViewActiveTab(d.presentedChatView())
		landing := d.isChatLanding(tab)
		focused := landing || active != nil && *active == tab.ID
		if focused && !view.sessionAccessActive {
			d.refreshChatSessionAccess(view)
		}
		view.sessionAccessActive = focused
		// Another Provider client archived or deleted the native session; the
		// local transcript can no longer be continued, so hide it and the composer.
		if !readOnly && (view.sessionAccess == "archived" || view.sessionAccess == "missing") {
			n.Column(ctx).Absolute().Top(0).Left(0).Right(detailsWidth).Bottom(0).MinHeight(0).Center().Padding(24).Children(func() {
				d.chatProviderSessionNotice(ctx.Key("provider-session"), view)
			})
			d.chatDetailsInline(ctx, tab.WorktreeID, detailsPresence, view.detailsPanel())
			return
		}
		// The Composer's Project and Worktree pickers change where an unsent
		// Chat runs; once it has a message they only show it.
		view.context = chatComposerContext{}
		if landing || canMoveEmptyChat(view) {
			// The page moves with its draft; Runtime releases the target's own.
			// An unsent Chat's view moves too, ending its Terminals, which run
			// in the Worktree it leaves.
			view.context.choose = func(id string, fresh *c.ChatCheckout) {
				if landing {
					d.leaveDraftPage(tab.WorktreeID, func() { d.moveEmptyChat(tab, view, id, fresh, nil) })
					return
				}
				d.endingChat(tab.WorktreeID, tab.ThreadID, false, func() { d.moveEmptyChat(tab, view, id, fresh, nil) })
			}
			if view.presentedDraft().worktreeBound {
				view.context.reason = d.tr.ChatWorktreeMoveBlocked()
			}
		} else {
			view.context.reason = d.tr.ChatContextLocked()
		}
		// A narrow lane gives the Composer its side margins back.
		gutter := float32(20)
		if laneWidth := frame.LayoutBounds().W - detailsWidth; laneWidth > 0 && laneWidth < 560 {
			gutter = 12
		}
		view.composerGutter = gutter
		empty := !readOnly && view.sessionAccess != "occupied" && view.emptyTimeline()
		if empty {
			// Lay out the landing controls and Composer together so the very first
			// frame centers the controls above the actual Composer.
			landingPage := n.Column(ctx).Key("landing").FillWidth().Grow(1).Padding(0, detailsWidth, 0, 0).MinHeight(0).Center().Gap(24)
			if f := view.flight; f != nil && f.first {
				// The page gives way to the first message.
				landingPage.Transition(n.ElementTransition{Exit: &n.Motion{}, ExitDuration: t.Tokens.Animation("motion-fast", "easing-standard").Duration})
			}
			landingPage.Children(func() {
				d.chatLandingLogo(ctx.Key(tab.ThreadID))
				d.worktreeTitlePicker(ctx, &view.worktreeTitle, nil, false, "")
				d.undoClearButton(ctx, tab)
			})
		} else {
			d.chatTimeline(ctx, view, detailsWidth, view.composerHeight, gutter)
		}
		// The timeline fades through the top padding and is hidden below it.
		lane := n.Column(ctx).Key("composer-lane").AlignItems(n.Center).PassThrough()
		if f := view.flight; f != nil && f.first {
			// The new-chat page's Composer settles at the bottom as the
			// first message rises from it.
			settle := t.Tokens.Animation("motion-device", "easing-device")
			lane.Transition(n.ElementTransition{Position: true, Animation: &settle})
		}
		if empty {
			lane.FillWidth().Shrink(0).Padding(chatComposerFade, gutter+detailsWidth, 2, gutter)
		} else {
			lane.Absolute().Left(0).Right(detailsWidth).Bottom(0).Padding(chatComposerFade, gutter, 2, gutter)
		}
		lane.Draw(func(_ *n.Painter, bounds n.Rect) {
			// Reserve the laid-out overlay height inside the scroll content,
			// including when an approval, banner or draft changes that height.
			if bounds.H > 0 && view.composerHeight != bounds.H {
				view.composerHeight = bounds.H
				d.window.Invalidate()
			}
		})
		lane.Children(func() {
			n.Column(ctx).FillWidth().MaxWidth(chatColumnMaxWidth).PassThrough().Children(func() {
				if view.draft != nil {
					draft := view.draft.ViewSnapshot()
					if chatDraftConflict(draft.Error) && view.snapshot.Thread.DraftRevision > draft.Revision &&
						t.Button(ctx, u.ButtonOptions{Label: tr.EditorReloadFromDisk(), Variant: u.ButtonOutline}).Clicked() &&
						view.draft.RestoreConflict(view.snapshot.Thread) {
						view.input = view.draft.ViewSnapshot().Text
						d.window.Invalidate()
					}
				}
				if view.snapshot.Execution == c.ChatExecutionWorktreeRemoved {
					d.chatNoticeCard(ctx.Key("worktree-removed-notice"), "FolderRemoveIcon", tr.ChatWorktreeRemovedTitle(), tr.ChatWorktreeRemovedDescription(), false, nil)
					return
				}
				if project, folder := d.chatMissingFolder(view); folder != nil {
					d.chatNoticeCard(ctx.Key("project-folder-missing-notice"), "FolderRemoveIcon", tr.ChatProjectFolderMissingTitle(), tr.ChatProjectFolderMissingDescription(), false, func() {
						if t.Button(ctx, u.ButtonOptions{Label: tr.ProjectRelinkChoose(), Variant: u.ButtonOutline, Size: "sm", Disabled: d.projectMutationPending(project.Project.ID)}).Clicked() {
							d.chooseMovedFolder(*project, *folder)
						}
					})
					return
				}
				if view.snapshot.Execution == c.ChatExecutionWorktreeMissing {
					title := tr.ChatWorktreeMissingTitle()
					if d.isStandaloneWorktree(view.worktreeID) {
						title = tr.ChatFolderMissingTitle()
					}
					d.chatNoticeCard(ctx.Key("worktree-missing-notice"), "FolderRemoveIcon", title, tr.ChatWorktreeMissingDescription(), false, nil)
					return
				}
				if readOnly {
					n.Text(ctx, tr.ChatAgentsReadOnly()).Margin(0, 0, chatComposerReplacementMargin, 0).
						TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
					return
				}
				if view.sessionAccess == "occupied" || view.snapshot.Thread.ComposerBlock == "active-writer" {
					d.chatWriterNotice(ctx.Key("writer-notice"), view)
					return
				}
				d.chatHearthling(ctx.Key("hearthling"), view, width-detailsWidth, gutter)
				if view.sessionAccess == "account_missing" {
					d.chatMissingAccountNotice(ctx.Key("session-access"), view)
				}
				d.chatMcpAuthNotices(ctx.Key("mcp-auth"), view.snapshot.Thread)
				if view.hostLost {
					n.Box(ctx.Key("host-lost")).FillWidth().Padding(0, 0, 8, 0).Children(func() {
						d.sshHostCard(ctx, d.worktreeSSHProfile(view.worktreeID))
					})
				}
				d.chatComposerSurface(ctx.Key("chat-composer"), view, focused && view.sessionAccess != "account_missing")
			})
		})
		d.chatSendCopy(ctx, view, frame)
		d.chatDetailsInline(ctx, tab.WorktreeID, detailsPresence, view.detailsPanel())
		d.imageLightbox(ctx, &view.attachmentPreview)
	})
}

// chatOnHost reports a Chat whose transcript belongs to its SSH host, either
// read-only history or a Chat the host runs. Such a Chat cannot move to
// another Worktree.
func chatOnHost(snapshot *c.ChatThreadSnapshot) bool {
	return snapshot != nil && snapshot.Execution != ""
}
