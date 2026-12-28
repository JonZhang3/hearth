package main

import (
	"context"
	"fmt"
	"github.com/JonZhang3/hearth/internal/core"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/markdown"
	"github.com/JonZhang3/hearth/apps/desktop/internal/platform"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	"github.com/google/uuid"
	"github.com/yuin/goldmark/v2/ast"
)

type notificationState struct {
	chats              *app.ChatNotificationTracker
	terminals          *app.TerminalNotificationTracker
	inFlight           map[string]bool
	shown              []string
	unread             map[string]string
	stop               func()
	navigationReady    bool
	navigationPending  []c.RuntimeEventEnvelope
	navigationReading  bool
	navigationDirty    bool
	navigationSequence uint64
	navigationInstance string
	pendingChat        chatNotificationTarget
	navigationClosed   bool
	navigationRetry    *time.Timer
	navigationCancel   context.CancelFunc
	deliveryContext    context.Context
	cancelDelivery     context.CancelFunc
}

type chatNotificationTarget struct{ worktreeID, threadID string }

func parseChatNotificationTarget(id string) (chatNotificationTarget, bool) {
	parts := strings.Split(id, ":")
	if len(parts) != 6 || parts[0] != "chat" || parts[1] != "v2" {
		return chatNotificationTarget{}, false
	}
	worktree, thread := parts[2], parts[3]
	if _, err := uuid.Parse(worktree); err != nil {
		return chatNotificationTarget{}, false
	}
	sequence, sequenceErr := strconv.ParseInt(parts[4], 10, 64)
	if _, err := uuid.Parse(thread); err != nil || sequenceErr != nil || sequence < 0 ||
		!slices.Contains([]string{"done", "waiting-input", "waiting-permission"}, parts[5]) {
		return chatNotificationTarget{}, false
	}
	return chatNotificationTarget{worktree, thread}, true
}

func (d *desktop) mountNotifications() {
	if err := platform.PrepareNotificationIdentity(mygo.App.Name()); err != nil {
		log.Printf("notification identity: %v", err)
	}
	d.notifications = notificationState{chats: app.NewChatNotificationTracker(), terminals: app.NewTerminalNotificationTracker(), inFlight: map[string]bool{}, unread: map[string]string{}}
	d.notifications.deliveryContext, d.notifications.cancelDelivery = context.WithCancel(context.Background())
	offClick := mygo.App.OnNotificationClick(func(id string) {
		if target, ok := parseChatNotificationTarget(id); ok {
			d.openNotificationChat(target)
		} else if worktree, tab, _, ok := app.ParseTerminalNotificationTarget(id); ok {
			mygo.RunOnMain(func() { d.openNotificationTerminal(worktree, tab) })
		}
	})
	offNavigation := d.subscribeWorkbenchEventBatches(nil, func(batch []c.RuntimeEventEnvelope) {
		changed := false
		for _, envelope := range batch {
			changed = d.receiveNotificationNavigation(envelope) || changed
		}
		if changed && d.window != nil {
			d.window.Invalidate()
		}
	})
	d.notifications.stop = func() {
		d.notifications.navigationClosed = true
		d.notifications.cancelDelivery()
		if d.notifications.navigationRetry != nil {
			d.notifications.navigationRetry.Stop()
		}
		if d.notifications.navigationCancel != nil {
			d.notifications.navigationCancel()
		}
		offNavigation()
		offClick()
	}
	d.refreshNotificationNavigation()
}

func (d *desktop) receiveNotificationNavigation(envelope c.RuntimeEventEnvelope) bool {
	if event := envelope.Event.ChatUpdated; event != nil {
		d.notifications.chats.UpdateTranscript(*event)
	}
	if !d.notifications.navigationReady {
		d.notifications.navigationPending = append(d.notifications.navigationPending, envelope)
		if len(d.notifications.navigationPending) > 1024 {
			d.notifications.navigationPending = nil
			d.notifications.navigationDirty = true
		}
		return false
	}
	if envelope.RuntimeInstanceID != d.notifications.navigationInstance {
		d.resetNotificationTrackers()
		d.notifications.navigationReady = false
		d.refreshNotificationNavigation()
		return false
	}
	if envelope.Sequence <= d.notifications.navigationSequence {
		return false
	}
	gap := d.notifications.navigationSequence > 0 && envelope.Sequence != d.notifications.navigationSequence+1
	d.notifications.navigationSequence = envelope.Sequence
	changed := false
	if event := envelope.Event.ChatNavigation; event != nil {
		changed = d.applyNotificationNavigation(event.Changes, true)
	}
	if gap {
		d.notifications.navigationReady = false
		d.resetNotificationTrackers()
		d.refreshNotificationNavigation()
	}
	return changed
}

func (d *desktop) applyNotificationNavigation(changes []c.ChatNavigationChange, notify bool) bool {
	changed := false
	for _, change := range changes {
		if change.Operation == "remove" {
			d.notifications.chats.Remove(change.Key)
			d.notifications.terminals.Remove(change.Key)
			changed = true
			continue
		}
		if change.Operation == "invalidate" {
			d.notifications.chats.InvalidateWorktree(change.WorktreeID)
			d.notifications.terminals.InvalidateWorktree(change.WorktreeID)
			d.notifications.navigationReady = false
			d.refreshNotificationNavigation()
			changed = true
			continue
		}
		if change.Operation != "upsert" {
			continue
		}
		if change.Summary.Kind == "terminal" {
			for _, observed := range d.notifications.terminals.Observe(*change.Summary, *change.Active, notify) {
				d.dispatchTerminalNotification(observed)
			}
			continue
		}
		previous, _ := d.notifications.chats.Lookup(change.Summary.ThreadID)
		observed, shouldNotify := d.notifications.chats.ObserveSummary(*change.Summary, *change.Active, notify)
		changed = d.notificationProviderKind(previous.Snapshot.Thread) != d.notificationProviderKind(observed.Snapshot.Thread) || changed
		if !shouldNotify {
			continue
		}
		if observed.Activity == "done" {
			changed = d.notifications.unread[observed.ThreadID] != observed.ID || changed
			d.notifications.unread[observed.ThreadID] = observed.ID
		}
		if d.window == nil {
			mygo.App.WhenReady(func() { d.dispatchChatNotification(observed) })
		} else {
			d.dispatchChatNotification(observed)
		}
	}
	return changed
}

func (d *desktop) refreshNotificationNavigation() {
	if d.notifications.navigationClosed || d.notifications.navigationReading {
		return
	}
	d.notifications.navigationReading = true
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	d.notifications.navigationCancel = cancel
	go func() {
		defer cancel()
		var snapshot c.ChatNavigationSnapshot
		err := d.client.Request(ctx, "chatNavigation.getSnapshot", struct{}{}, &snapshot)
		mygo.RunOnMain(func() {
			d.notifications.navigationReading = false
			if d.notifications.navigationClosed {
				return
			}
			if err != nil {
				d.resetNotificationTrackers()
				d.notifications.navigationRetry = time.AfterFunc(30*time.Second, func() { mygo.RunOnMain(d.refreshNotificationNavigation) })
				return
			}
			if d.notifications.navigationDirty {
				d.notifications.navigationDirty = false
				d.refreshNotificationNavigation()
				return
			}
			d.notifications.navigationInstance = snapshot.RuntimeInstanceID
			d.notifications.navigationSequence = snapshot.Sequence
			d.resetNotificationTrackers()
			for _, summary := range snapshot.Items {
				d.notifications.chats.ObserveSummary(summary, true, false)
			}
			d.notifications.navigationReady = true
			pending := d.notifications.navigationPending
			d.notifications.navigationPending = nil
			changed := false
			for _, envelope := range pending {
				if envelope.RuntimeInstanceID == snapshot.RuntimeInstanceID && envelope.Sequence > snapshot.Sequence {
					d.notifications.navigationSequence = envelope.Sequence
					if envelope.Event.ChatNavigation != nil {
						changed = d.applyNotificationNavigation(envelope.Event.ChatNavigation.Changes, true) || changed
					}
				}
			}
			if changed && d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}

// The OS query can return after an approval was answered or policy changed.
// Revalidate both before delivery; an unmounted Chat view is not an exclusion.
func (d *desktop) dispatchChatNotification(observed app.ChatNotificationTransition) {
	if d.notifications.navigationClosed {
		return
	}
	if !d.preferences.Current.Notifications.Allows(observed.Activity, mygo.App.IsActive() && mygo.FocusedWindow() != nil) {
		return
	}
	if d.notifications.inFlight[observed.ID] || slices.Contains(d.notifications.shown, observed.ID) {
		return
	}
	d.notifications.inFlight[observed.ID] = true
	deliveryContext := d.notifications.deliveryContext
	platform.ReadNotificationPermission(false, func(permission platform.NotificationPermission) {
		go func() {
			if deliveryContext.Err() != nil {
				return
			}
			var session *c.ChatView
			var readError error
			if observed.Activity == "done" {
				session, readError = d.client.GetChatView(deliveryContext, observed.WorktreeID)
			}
			mygo.RunOnMain(func() {
				delete(d.notifications.inFlight, observed.ID)
				if d.notifications.navigationClosed {
					return
				}
				current, valid := d.notifications.chats.Current(observed)
				prefs := d.preferences.Current.Notifications
				if !valid || !prefs.Allows(current.Activity, mygo.App.IsActive() && mygo.FocusedWindow() != nil) || !notificationsPermitted(permission) {
					return
				}
				if current.Activity == "done" {
					if readError != nil || session == nil {
						return
					}
					if d.data != nil && d.data.Session != nil && d.data.Session.WorktreeID == current.WorktreeID {
						session = d.data.Session
					}
					if !slices.ContainsFunc(session.Tabs, func(tab c.ViewTab) bool {
						chat, ok := tab.(*c.ChatTab)
						return ok && chat.ThreadID == current.ThreadID
					}) {
						return
					}
				}
				if slices.Contains(d.notifications.shown, current.ID) || d.notifications.inFlight[current.ID] {
					return
				}
				d.notifications.inFlight[current.ID] = true
				title, body := d.chatNotificationCopy(current)
				d.deliverSystemNotification(current.ID, "chat:v2:"+current.WorktreeID+":"+strings.TrimPrefix(current.ID, "chat:"), title, body, "chat-status", prefs)
			})
		}()
	})
}

var notificationControls = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)

// notificationMarkdown is the plain text of a message that an agent wrote in
// Markdown, since the system shows a notification's text as it is. Its blocks
// stand on lines of their own.
func notificationMarkdown(source string) string {
	source = notificationControls.ReplaceAllString(source, "")
	doc, err := new(markdown.Parser).ParseDocument(source)
	if err != nil {
		return source
	}
	part := chatMarkdownPart{doc: doc}
	var b strings.Builder
	var visit func(ast.Node)
	visit = func(node ast.Node) {
		switch v := node.(type) {
		case *ast.CodeBlock:
			value, _ := doc.Code(v)
			b.WriteString(value + "\n")
			return
		case *ast.ListItem:
			// The numbers of a list can be referred to; bullets say nothing.
			if list, ok := v.Parent().(*ast.List); ok && list.IsOrdered() {
				number := list.Start
				for item := v.PreviousSibling(); item != nil; item = item.PreviousSibling() {
					number++
				}
				fmt.Fprintf(&b, "%d. ", number)
			}
		}
		if first := node.FirstChild(); first == nil || !isMarkdownBlock(first) {
			b.WriteString(markdownPlain(part, node) + "\n")
			return
		}
		for child := range node.Children() {
			visit(child)
		}
	}
	visit(doc.Root)
	return b.String()
}

// isMarkdownBlock tells a block, such as a paragraph, from the inline text in one.
func isMarkdownBlock(node ast.Node) bool {
	_, ok := node.(ast.BlockNode)
	return ok
}

// notificationText is value on one line, at most limit characters long.
func notificationText(value string, limit int) string {
	value = notificationControls.ReplaceAllString(value, "")
	value = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, value)
	value = strings.Join(strings.Fields(value), " ")
	runes := []rune(value)
	if len(runes) > limit {
		return string(runes[:max(0, limit-1)]) + "…"
	}
	return value
}

func (d *desktop) chatNotificationCopy(event app.ChatNotificationTransition) (string, string) {
	var kind *string
	if id := event.Snapshot.Thread.ProviderInstanceID; id != nil {
		for _, entry := range d.chat.catalog {
			if entry.InstanceID == *id {
				kind = &entry.Kind
			}
		}
	}
	title, fallback := d.agentNotificationHeading(event.WorktreeID, event.Snapshot.Thread.Title, kind, event.Activity)
	candidate := ""
	switch event.Activity {
	case "done":
		for _, message := range slices.Backward(event.Snapshot.Messages) {
			if message.Role == "assistant" && message.Status == "done" {
				candidate = message.Content
				break
			}
		}
	case "waiting-input":
		for _, activity := range event.Snapshot.PendingInteractions {
			if activity.Kind == "user-input" && activity.Status == "pending" {
				candidate = app.NotificationInteractionMessage(activity)
				break
			}
		}
	}
	return title, d.agentNotificationBody(event.WorktreeID, event.Activity, candidate, fallback)
}

// agentNotificationBody says what the agent answered or asks, or the
// activity's fallback. The title already names the Chat or Terminal, so the
// body leads with where it runs. A permission request shows the fallback
// alone: what it would run may hold secrets, and notifications can show on a
// locked or shared screen.
func (d *desktop) agentNotificationBody(worktreeID, activity, said, fallback string) string {
	text := notificationText(notificationMarkdown(said), 180)
	if activity == "waiting-permission" || text == "" {
		text = fallback
	}
	return notificationText(d.notificationContextName(worktreeID)+" · "+text, 180)
}

func (d *desktop) openNotificationChat(target chatNotificationTarget) {
	if d.quitRequest != nil {
		return
	}
	if d.runtimeRecovering || d.sidebarNavigating || d.projectAdding {
		d.notifications.pendingChat = target
		if d.window != nil {
			d.window.Invalidate()
		}
		return
	}
	if d.worktreeBusy(target.worktreeID) {
		d.openExistingChat(target.threadID, "", "preview")
		return
	}
	open := func() {
		d.openChatInWorktree(target.threadID, target.worktreeID, "preview", d.beginWorktreeNavigation(), true)
	}
	if !d.mirrorBeforeChatNavigation(target.threadID, open) {
		open()
	}
}

// Recheck ownership when the target Worktree is unavailable or unknown.
func (d *desktop) openExistingChat(threadID, worktreeID, openMode string) {
	if d.worktreeBusy(worktreeID) || worktreeID != "" && d.sidebarChatActions.changing["chat:"+threadID] {
		d.applyNavigation(nil)
		return
	}
	open := func() {
		d.startExistingChatNavigation(threadID, worktreeID, openMode)
	}
	if !d.mirrorBeforeChatNavigation(threadID, open) {
		open()
	}
}

func (d *desktop) startExistingChatNavigation(threadID, worktreeID, openMode string) {
	if session := d.presentedChatView(); session != nil && session.WorktreeID == worktreeID &&
		!d.sidebarNavigating && d.navigationFallback == nil {
		d.openChatInCurrentWorktree(session, threadID, openMode)
		return
	}
	current := d.beginWorktreeNavigation()
	if worktreeID != "" {
		d.openChatInWorktree(threadID, worktreeID, openMode, current, false)
		return
	}
	d.runCloseWork(func() {
		snapshot, err := d.client.ReadChat(context.Background(), threadID)
		mygo.RunOnMain(func() {
			if !current() {
				return
			}
			if err == nil && d.queueResolvedNotificationChat(snapshot, threadID, openMode, current) {
				return
			}
			d.finishUnresolvedNotificationNavigation(current, err)
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	})
}

// Runtime validates the Chat and activates its own view in one request. The
// application's selected Worktree is already committed on this path.
func (d *desktop) openChatInCurrentWorktree(session *c.ChatView, threadID, openMode string) {
	current := d.newWorktreeNavigationIntent()
	worktree := session.WorktreeID
	input := c.ChatTabOpenInput{WorktreeID: worktree, ThreadID: threadID, TabID: uuid.NewString(), TargetGroupID: session.FocusedGroupID, OpenMode: openMode}
	release := d.awaitOpenedChat(threadID, worktree)
	var opened *c.ChatTabCreateResult
	d.enqueueChatViewNavigation(worktree, func(ctx context.Context) (*c.ChatView, error) {
		if !current() {
			return nil, nil
		}
		var err error
		opened, err = d.client.OpenChatTab(ctx, input)
		if err != nil {
			return nil, err
		}
		return opened.ChatView, nil
	}, func(err error) {
		defer release()
		if !current() {
			return
		}
		if err != nil {
			d.toastError(d.tr.ErrorTitlesOpenChat(), err, "userErrors.chat")
			return
		}
		if opened == nil || d.data.Session == nil || d.data.Session.WorktreeID != worktree || d.data.Session.ViewID != opened.ChatView.ViewID {
			return
		}
		d.acceptOpenedChat(opened.Snapshot)
		d.finishOpeningChat(threadID, opened.Snapshot.Thread.ID)
	})
}

// awaitOpenedChat registers a Chat for updates before its first snapshot is
// read, so none is missed and the snapshot needs no second read. The returned
// release drops a registration that received no snapshot.
func (d *desktop) awaitOpenedChat(thread, worktree string) func() {
	if d.chat.views[thread] != nil {
		return func() {}
	}
	view := &chatView{worktreeID: worktree, opening: true}
	d.chat.views[thread] = view
	return func() {
		view.opening = false
		if d.chat.views[thread] == view && view.snapshot == nil && !view.loading {
			delete(d.chat.views, thread)
		}
	}
}

// acceptOpenedChat presents the snapshot an open request returned.
func (d *desktop) acceptOpenedChat(snapshot *c.ChatThreadSnapshot) {
	thread := snapshot.Thread.ID
	view := d.chat.views[thread]
	registered := view != nil
	if !registered {
		view = &chatView{worktreeID: snapshot.Thread.WorktreeID}
		d.chat.views[thread] = view
	}
	d.acceptChat(view, snapshot)
	if !registered || view.snapshot.SnapshotSequence < view.wantedSequence {
		// Catch updates sent before the Chat was registered, or while its
		// first snapshot was on the way.
		d.loadChat(thread, view)
	}
}

func (d *desktop) finishUnresolvedNotificationNavigation(current func() bool, err error) {
	if !current() {
		return
	}
	d.sidebarNavigating = false
	d.applyNavigation(nil)
	if err != nil {
		d.toastError(d.tr.ErrorTitlesOpenChat(), err, "userErrors.chat")
	}
}

func (d *desktop) queueResolvedNotificationChat(snapshot *c.ChatThreadSnapshot, threadID, openMode string, current func() bool) bool {
	if !current() || !chatWorktreeMatches(snapshot, threadID, "") || d.worktreeBusy(snapshot.Thread.WorktreeID) {
		return false
	}
	d.openChatInWorktree(threadID, snapshot.Thread.WorktreeID, openMode, current, false)
	return true
}

func chatWorktreeMatches(snapshot *c.ChatThreadSnapshot, threadID, worktreeID string) bool {
	if snapshot == nil {
		return false
	}
	thread := snapshot.Thread
	return thread.ID == threadID && thread.ArchivedAt == nil && thread.WorktreeID != "" &&
		thread.WorktreeID != "standalone" && (worktreeID == "" || thread.WorktreeID == worktreeID)
}

func activateOpenedChat(opened *c.ChatTabCreateResult) (*c.ChatView, error) {
	for _, tab := range opened.ChatView.Tabs {
		if chat, ok := tab.(*c.ChatTab); ok && chat.ThreadID == opened.Snapshot.Thread.ID {
			return core.ActivateViewTab(opened.ChatView, chat.ID)
		}
	}
	return opened.ChatView, nil
}

func (d *desktop) openChatInWorktree(threadID, worktreeID, openMode string, current func() bool, resolveMoved bool) {
	release := d.awaitOpenedChat(threadID, worktreeID)
	var data *app.ActivatedProjects
	var opened *c.ChatThreadSnapshot
	var navigationErr error
	var moved *c.ChatThreadSnapshot
	d.enqueueWorktreeOperation(worktreeID, func(ctx context.Context) (*c.ChatView, error) {
		var saved *c.ChatView
		saved, opened, navigationErr = openWorktreeChatTab(ctx, d.client, threadID, worktreeID, openMode, current)
		if resolveMoved && saved == nil && current() {
			moved = readMovedNotificationChat(ctx, d.client.ReadChat, threadID, worktreeID)
			if moved != nil {
				return nil, nil
			}
		}
		if current() {
			if navigationErr == nil && saved != nil {
				data, navigationErr = d.owner.SelectWhileCurrent(ctx, worktreeID, current)
			}
			if navigationErr != nil && data == nil {
				data, _ = d.owner.Load(ctx)
			}
		}
		// Publish any acknowledged tab write even if navigation failed.
		return saved, nil
	}, func(_ error) {
		defer release()
		if !current() {
			return
		}
		if moved != nil && d.queueResolvedNotificationChat(moved, threadID, openMode, current) {
			return
		}
		d.sidebarNavigating = false
		if navigationErr != nil {
			d.toastError(d.tr.ErrorTitlesOpenChat(), navigationErr, "userErrors.chat")
		}
		if opened != nil {
			d.acceptOpenedChat(opened)
		}
		if d.applyNavigation(data) && navigationErr == nil {
			d.finishOpeningChat(threadID, opened.Thread.ID)
		}
	})
}

func (d *desktop) finishOpeningChat(requested, opened string) {
	d.settings.open = false
	d.settings.returnFocus = false
	delete(d.notifications.unread, requested)
	delete(d.notifications.unread, opened)
	if d.window != nil {
		d.window.Show()
		d.window.Focus()
	}
}

// startAgentSession starts a Provider's Terminal session in a Project's
// Worktree, in its own view like a new Chat.
func (d *desktop) startAgentSession(worktreeID, instance, title string) {
	target := c.TerminalExecutionTarget{Kind: "local"}
	if profile := d.worktreeSSHProfile(worktreeID); profile != "" {
		target = c.TerminalExecutionTarget{Kind: "ssh", ConnectionProfileID: profile}
	}
	paneID := uuid.NewString()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tab := &c.TerminalTab{
		ViewTabBase:  c.ViewTabBase{ID: uuid.NewString(), Kind: "terminal", Title: title, CreatedAt: now},
		ActivePaneID: paneID,
		Layout:       c.TerminalLayoutNode{Kind: "leaf", PaneID: paneID},
		Panes:        []c.TerminalPaneConfig{{ID: paneID, ProviderInstanceID: &instance, Target: target, Cwd: c.TerminalCwd{Kind: "worktree"}, CreatedAt: now}},
	}
	d.presentTerminalView(worktreeID, tab.ID, tab)
}

func (d *desktop) presentTerminalView(worktreeID, tabID string, created *c.TerminalTab) {
	if d.worktreeBusy(worktreeID) {
		return
	}
	current := d.beginWorktreeNavigation()
	var data *app.ActivatedProjects
	var navigationErr error
	d.enqueueWorktreeOperation(worktreeID, func(ctx context.Context) (*c.ChatView, error) {
		if !current() {
			return nil, nil
		}
		saved, err := d.client.OpenTerminalView(ctx, worktreeID, tabID, created)
		if err != nil {
			navigationErr = err
		} else if current() {
			data, navigationErr = d.owner.SelectWhileCurrent(ctx, worktreeID, current)
		}
		if navigationErr != nil && data == nil && current() {
			data, _ = d.owner.Load(ctx)
		}
		return saved, nil
	}, func(_ error) {
		if !current() {
			return
		}
		d.sidebarNavigating = false
		if navigationErr != nil {
			d.toastError(d.tr.ErrorTitlesOpenTerminal(), navigationErr, "terminalErrors.unavailable")
		} else if created != nil {
			d.invalidateSidebarHistory(worktreeID)
		}
		if d.applyNavigation(data) && navigationErr == nil {
			d.settings.open = false
			d.settings.returnFocus = false
		}
	})
}

func readMovedNotificationChat(ctx context.Context, read func(context.Context, string) (*c.ChatThreadSnapshot, error), threadID, worktreeID string) *c.ChatThreadSnapshot {
	snapshot, err := read(ctx, threadID)
	if err == nil && chatWorktreeMatches(snapshot, threadID, "") && snapshot.Thread.WorktreeID != worktreeID {
		return snapshot
	}
	return nil
}

type worktreeChatOpener interface {
	GetChatView(context.Context, string) (*c.ChatView, error)
	OpenChatTab(context.Context, c.ChatTabOpenInput) (*c.ChatTabCreateResult, error)
	UpdateChatView(context.Context, *c.ChatView) (*c.ChatView, error)
}

// Navigation owns the page selection. A committed tab still belongs to its
// original Worktree after the user chooses another destination.
func openWorktreeChatTab(ctx context.Context, runtime worktreeChatOpener, threadID, worktreeID, openMode string, current func() bool) (*c.ChatView, *c.ChatThreadSnapshot, error) {
	if !current() {
		return nil, nil, nil
	}
	session, err := runtime.GetChatView(ctx, worktreeID)
	if err != nil || !current() {
		return nil, nil, err
	}
	opened, err := runtime.OpenChatTab(ctx, c.ChatTabOpenInput{WorktreeID: worktreeID, ThreadID: threadID, TabID: uuid.NewString(), TargetGroupID: session.FocusedGroupID, OpenMode: openMode})
	if err != nil {
		return nil, nil, err
	}
	saved, snapshot := opened.ChatView, opened.Snapshot
	if !current() {
		return saved, snapshot, nil
	}
	next, err := activateOpenedChat(opened)
	if err != nil || next == saved || !current() {
		return saved, snapshot, err
	}
	updated, err := runtime.UpdateChatView(ctx, next)
	if err != nil {
		return saved, snapshot, err
	}
	return updated, snapshot, nil
}

func (d *desktop) clearVisibleChatNotifications() {
	if d.settings.open || d.window == nil || !mygo.App.IsActive() || !d.window.IsFocused() || d.data == nil || d.data.Session == nil {
		return
	}
	session := d.data.Session
	for _, group := range session.TabGroups {
		if group.ActiveTabID == nil {
			continue
		}
		for _, tab := range session.Tabs {
			key := ""
			switch tab := tab.(type) {
			case *c.ChatTab:
				if tab.ID == *group.ActiveTabID {
					delete(d.notifications.unread, tab.ThreadID)
					key = "chat:" + tab.ThreadID
				}
			case *c.TerminalTab:
				// An agent Terminal's completion is seen as a Chat's is.
				if tab.ID == *group.ActiveTabID {
					key = c.TerminalChatKey(tab.ID)
				}
			}
			if summary, ok := d.sidebarChats.active[key]; ok && key != "" && summary.CompletionID != nil {
				d.sidebarChats.receipts[key] = *summary.CompletionID
			}
		}
	}
}

// Hearth asks on first launch only if the OS has no recorded
// decision. The OS owns consent; a denied or unknown query never becomes a grant.
func (d *desktop) requestInitialNotificationPermission() {
	// The separate update-installation sandbox does not exercise OS permissions.
	if os.Getenv("HEARTH_RUN_WINDOW_TESTS") == "1" && os.Getenv("HEARTH_VALIDATE_APP_UPDATES") == "1" {
		return
	}
	platform.ReadNotificationPermission(false, func(status platform.NotificationPermission) {
		if status.Authorization != "not-determined" {
			return
		}
		platform.ReadNotificationPermission(true, func(status platform.NotificationPermission) {
			go mygo.RunOnMain(func() {
				if !d.settings.notificationChecking {
					d.settings.notificationPermission = status
				}
				if d.window != nil {
					d.window.Invalidate()
				}
			})
		})
	})
}

// deliverSystemNotification shows one prepared notification. key is the
// dedupe identity already marked in flight; id is the platform identifier a
// click reports back.
func (d *desktop) deliverSystemNotification(key, id, title, body, group string, prefs app.NotificationPreferences) {
	deliveryContext := d.notifications.deliveryContext
	notification := mygo.NewNotification(mygo.NotificationOptions{ID: id, Title: title, Body: body, Silent: prefs.Sound != "system", Group: group})
	go func() {
		ctx, cancel := context.WithTimeout(deliveryContext, 2500*time.Millisecond)
		defer cancel()
		err := notification.ShowContext(ctx)
		mygo.RunOnMain(func() {
			delete(d.notifications.inFlight, key)
			if err != nil || d.notifications.navigationClosed {
				notification.Release()
				return
			}
			time.AfterFunc(5*time.Minute, notification.Release)
			d.notifications.shown = append(d.notifications.shown, key)
			if len(d.notifications.shown) > 512 {
				d.notifications.shown = d.notifications.shown[len(d.notifications.shown)-512:]
			}
			if prefs.Sound != "system" {
				for _, sound := range app.NotificationSounds {
					if sound.ID == prefs.Sound {
						data, err := assets.NotificationSounds.ReadFile("notification-sounds/" + sound.File)
						if err == nil {
							_ = platform.PlayNotificationSound(data, prefs.SoundVolume)
						}
						break
					}
				}
			}
		})
	}()
}

// terminalCompletionDelay matches AGENT_COMPLETION_NOTIFICATION_DELAY_MS: a
// Provider that resumes work right after finishing does not notify.
const terminalCompletionDelay = 1500 * time.Millisecond

// terminalWaitingDelay lets what the agent asks follow its state: a Provider
// may report waiting in its output before its hook says what for.
const terminalWaitingDelay = 500 * time.Millisecond

// dispatchTerminalNotification is the Terminal counterpart of the Chat
// dispatch: the same timing, category switches, permission and sound rules,
// with the pane as the click target.
func (d *desktop) dispatchTerminalNotification(observed app.TerminalNotificationTransition) {
	if d.notifications.navigationClosed || d.preferences == nil {
		return
	}
	delay := terminalWaitingDelay
	if observed.Activity == "done" {
		delay = terminalCompletionDelay
	}
	time.AfterFunc(delay, func() {
		mygo.RunOnMain(func() { d.deliverTerminalNotification(observed) })
	})
}

func (d *desktop) deliverTerminalNotification(observed app.TerminalNotificationTransition) {
	if _, current := d.notifications.terminals.Current(observed); d.notifications.navigationClosed || !current {
		return
	}
	if !d.preferences.Current.Notifications.Allows(observed.Activity, mygo.App.IsActive() && mygo.FocusedWindow() != nil) {
		return
	}
	if d.notifications.inFlight[observed.ID] || slices.Contains(d.notifications.shown, observed.ID) {
		return
	}
	d.notifications.inFlight[observed.ID] = true
	platform.ReadNotificationPermission(false, func(permission platform.NotificationPermission) {
		go mygo.RunOnMain(func() {
			prefs := d.preferences.Current.Notifications
			current, valid := d.notifications.terminals.Current(observed)
			if d.notifications.navigationClosed || !valid || !prefs.Allows(observed.Activity, mygo.App.IsActive() && mygo.FocusedWindow() != nil) ||
				!notificationsPermitted(permission) {
				delete(d.notifications.inFlight, observed.ID)
				return
			}
			title, body := d.terminalNotificationCopy(current)
			d.deliverSystemNotification(current.ID, current.ID, title, body, "agent-status", prefs)
		})
	})
}

func (d *desktop) notificationContextName(worktreeID string) string {
	contextName := d.tr.NotificationsAgentWorktree()
	if d.data == nil {
		return contextName
	}
	for _, project := range d.data.Projects {
		for _, worktree := range project.Worktrees {
			if worktree.ID == worktreeID {
				if project.Standalone() {
					return d.projectName(project)
				}
				name := filepath.Base(worktree.Path)
				if worktree.Branch != nil && strings.TrimSpace(*worktree.Branch) != "" {
					name = *worktree.Branch
				}
				contextName = project.Project.Name + " / " + name
			}
		}
	}
	return contextName
}

func notificationProviderLabel(kind *string, fallback string) string {
	if kind == nil {
		return fallback
	}
	switch *kind {
	case "codex":
		return "Codex"
	case "claude":
		return "Claude Code"
	case "pi":
		return "Pi"
	case "opencode":
		return "OpenCode"
	case "antigravity":
		return "Antigravity"
	case "grok":
		return "Grok Build"
	}
	return fallback
}

// terminalNotificationCopy is a Chat's notification copy: the body says what
// the agent answered or asks, and where it runs.
func (d *desktop) terminalNotificationCopy(event app.TerminalNotificationTransition) (string, string) {
	title, fallback := d.agentNotificationHeading(event.WorktreeID, event.Title, event.ProviderKind, event.Activity)
	return title, d.agentNotificationBody(event.WorktreeID, event.Activity, event.Message, fallback)
}

// agentNotificationHeading titles a notification by the Chat or Terminal it
// came from, since the Sidebar lists those rather than Worktrees. An untitled
// one falls back to its Project and branch. It also returns the activity's
// fallback body.
func (d *desktop) agentNotificationHeading(worktreeID, name string, providerKind *string, activity string) (title, fallback string) {
	tr := d.tr
	action, fallback := tr.AgentNotificationActionsDone(), tr.NotificationsAgentDone()
	switch activity {
	case "waiting-input":
		action, fallback = tr.AgentNotificationActionsQuestion(), tr.NotificationsAgentQuestion()
	case "waiting-permission":
		action, fallback = tr.AgentNotificationActionsPermission(), tr.NotificationsAgentPermission()
	}
	provider := notificationProviderLabel(providerKind, tr.NotificationsAgentAssistant())
	if name = strings.TrimSpace(name); name == "" || name == c.DefaultChatTitle {
		name = d.notificationContextName(worktreeID)
	}
	return notificationText(notificationText(notificationMarkdown(name), 80)+" - "+provider+" "+action, 128), fallback
}

func (d *desktop) resetNotificationTrackers() {
	d.notifications.chats.ResetSummaries()
	d.notifications.terminals.Reset()
}

// notificationsPermitted reports whether the OS will show a notification.
func notificationsPermitted(permission platform.NotificationPermission) bool {
	return permission.Authorization != "not-determined" && permission.Authorization != "denied" && permission.Alert != "disabled" && mygo.NotificationsSupported()
}

// openNotificationTerminal activates the clicked pane's tab, navigating to
// its Worktree first. A tab that no longer exists does nothing.
func (d *desktop) openNotificationTerminal(worktree, tab string) {
	if d.quitRequest != nil || d.worktreeBusy(worktree) {
		return
	}
	if d.window != nil {
		d.window.Show()
		d.window.Focus()
	}
	d.selectViewTab(worktree, tab)
}
