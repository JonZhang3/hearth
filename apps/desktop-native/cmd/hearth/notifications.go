package main

import (
	"context"
	"github.com/JonZhang3/hearth/internal/core"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/platform"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	"github.com/google/uuid"
)

type notificationState struct {
	chats              *app.ChatNotificationTracker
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

type chatNotificationTarget struct{ workspaceID, threadID string }

func parseChatNotificationTarget(id string) (chatNotificationTarget, bool) {
	parts := strings.Split(id, ":")
	if len(parts) < 4 || parts[0] != "chat" {
		return chatNotificationTarget{}, false
	}
	var workspace string
	if len(parts) == 6 && parts[1] == "v2" {
		workspace = parts[2]
		if _, err := uuid.Parse(workspace); err != nil {
			return chatNotificationTarget{}, false
		}
		parts = parts[2:]
	}
	if len(parts) != 4 {
		return chatNotificationTarget{}, false
	}
	sequence, sequenceErr := strconv.ParseInt(parts[2], 10, 64)
	if _, err := uuid.Parse(parts[1]); err != nil || sequenceErr != nil || sequence < 0 ||
		!slices.Contains([]string{"done", "waiting-input", "waiting-permission"}, parts[3]) {
		return chatNotificationTarget{}, false
	}
	return chatNotificationTarget{workspace, parts[1]}, true
}

func (d *desktop) mountNotifications() {
	if err := platform.PrepareNotificationIdentity(); err != nil {
		log.Printf("notification identity: %v", err)
	}
	d.notifications = notificationState{chats: app.NewChatNotificationTracker(), inFlight: map[string]bool{}, unread: map[string]string{}}
	d.notifications.deliveryContext, d.notifications.cancelDelivery = context.WithCancel(context.Background())
	offClick := mygo.App.OnNotificationClick(func(id string) {
		if target, ok := parseChatNotificationTarget(id); ok {
			d.openNotificationChat(target)
		}
	})
	offNavigation := d.client.Subscribe(func(envelope c.RuntimeEventEnvelope) {
		mygo.RunOnMain(func() {
			if event := envelope.Event.ChatUpdated; event != nil {
				d.notifications.chats.UpdateTranscript(*event)
			}
			if !d.notifications.navigationReady {
				d.notifications.navigationPending = append(d.notifications.navigationPending, envelope)
				if len(d.notifications.navigationPending) > 1024 {
					d.notifications.navigationPending = nil
					d.notifications.navigationDirty = true
				}
				return
			}
			if envelope.RuntimeInstanceID != d.notifications.navigationInstance {
				d.notifications.chats.ResetSummaries()
				d.notifications.navigationReady = false
				d.refreshNotificationNavigation()
				return
			}
			if envelope.Sequence <= d.notifications.navigationSequence {
				return
			}
			gap := d.notifications.navigationSequence > 0 && envelope.Sequence != d.notifications.navigationSequence+1
			d.notifications.navigationSequence = envelope.Sequence
			if envelope.Event.AgentNavigation != nil {
				d.applyNotificationNavigation(envelope.Event.AgentNavigation.Changes, true)
			}
			if gap {
				d.notifications.navigationReady = false
				d.notifications.chats.ResetSummaries()
				d.refreshNotificationNavigation()
			}
		})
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

func (d *desktop) applyNotificationNavigation(changes []c.AgentNavigationChange, notify bool) {
	for _, change := range changes {
		if change.Operation == "remove" {
			d.notifications.chats.Remove(change.Key)
			continue
		}
		if change.Operation == "invalidate" {
			d.notifications.chats.InvalidateWorkspace(change.WorkspaceID)
			d.notifications.navigationReady = false
			d.refreshNotificationNavigation()
			continue
		}
		if change.Operation != "upsert" {
			continue
		}
		observed, shouldNotify := d.notifications.chats.ObserveSummary(*change.Summary, *change.Active, notify)
		if !shouldNotify {
			continue
		}
		if observed.Activity == "done" {
			d.notifications.unread[observed.ThreadID] = observed.ID
		}
		if d.window == nil {
			mygo.App.WhenReady(func() { d.dispatchChatNotification(observed) })
		} else {
			d.dispatchChatNotification(observed)
		}
	}
	if d.window != nil {
		d.window.Invalidate()
	}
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
		var snapshot c.AgentNavigationSnapshot
		err := d.client.Request(ctx, "workspaceSession.agentSnapshot", struct{}{}, &snapshot)
		mygo.RunOnMain(func() {
			d.notifications.navigationReading = false
			if d.notifications.navigationClosed {
				return
			}
			if err != nil {
				d.notifications.chats.ResetSummaries()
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
			d.notifications.chats.ResetSummaries()
			for _, summary := range snapshot.Items {
				d.notifications.chats.ObserveSummary(summary, true, false)
			}
			d.notifications.navigationReady = true
			pending := d.notifications.navigationPending
			d.notifications.navigationPending = nil
			for _, envelope := range pending {
				if envelope.RuntimeInstanceID == snapshot.RuntimeInstanceID && envelope.Sequence > snapshot.Sequence {
					d.notifications.navigationSequence = envelope.Sequence
					if envelope.Event.AgentNavigation != nil {
						d.applyNotificationNavigation(envelope.Event.AgentNavigation.Changes, true)
					}
				}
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
			var session *c.WorkspaceSession
			var readError error
			if observed.Activity == "done" {
				session, readError = d.client.GetWorkspaceSession(deliveryContext, observed.WorkspaceID)
			}
			mygo.RunOnMain(func() {
				delete(d.notifications.inFlight, observed.ID)
				if d.notifications.navigationClosed {
					return
				}
				current, valid := d.notifications.chats.Current(observed)
				prefs := d.preferences.Current.Notifications
				if !valid || !prefs.Allows(current.Activity, mygo.App.IsActive() && mygo.FocusedWindow() != nil) || permission.Authorization == "not-determined" || permission.Authorization == "denied" || permission.Alert == "disabled" || !mygo.NotificationsSupported() {
					return
				}
				if current.Activity == "done" {
					if readError != nil || session == nil {
						return
					}
					if d.data != nil && d.data.Session != nil && d.data.Session.WorkspaceID == current.WorkspaceID {
						session = d.data.Session
					}
					if !slices.ContainsFunc(session.Tabs, func(tab c.WorkspaceTab) bool {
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
				notification := mygo.NewNotification(mygo.NotificationOptions{ID: "chat:v2:" + current.WorkspaceID + ":" + strings.TrimPrefix(current.ID, "chat:"), Title: title, Body: body, Silent: prefs.Sound != "system", Group: "chat-status"})
				go func() {
					ctx, cancel := context.WithTimeout(deliveryContext, 2500*time.Millisecond)
					defer cancel()
					err := notification.ShowContext(ctx)
					mygo.RunOnMain(func() {
						delete(d.notifications.inFlight, current.ID)
						if err != nil || d.notifications.navigationClosed {
							notification.Release()
							return
						}
						time.AfterFunc(5*time.Minute, notification.Release)
						d.notifications.shown = append(d.notifications.shown, current.ID)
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
			})
		}()
	})
}

var notificationControls = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)
var notificationLinks = regexp.MustCompile(`!?\[([^\]]+)\]\([^\s)]+\)`)
var notificationInlineCode = regexp.MustCompile("`([^`]+)`")
var notificationBlocks = regexp.MustCompile(`(?m)^\s{0,3}(?:#{1,6}|>|[-+*])\s+`)

func notificationText(value string, limit int) string {
	value = notificationControls.ReplaceAllString(value, "")
	value = strings.ReplaceAll(value, "```", "")
	value = notificationInlineCode.ReplaceAllString(value, "$1")
	value = notificationLinks.ReplaceAllString(value, "$1")
	value = notificationBlocks.ReplaceAllString(value, "")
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
	tr := d.tr
	contextName := tr.NotificationsAgentWorkspace()
	if d.data != nil {
		for _, project := range d.data.Projects {
			for _, workspace := range project.Workspaces {
				if workspace.ID == event.WorkspaceID {
					name := filepath.Base(workspace.Path)
					if workspace.Branch != nil && strings.TrimSpace(*workspace.Branch) != "" {
						name = *workspace.Branch
					}
					contextName = project.Project.Name + " / " + name
				}
			}
		}
	}
	provider := tr.NotificationsAgentAssistant()
	if id := event.Snapshot.Thread.ProviderInstanceID; id != nil {
		for _, entry := range d.chat.catalog {
			if entry.InstanceID == *id {
				switch entry.Kind {
				case "codex":
					provider = "Codex"
				case "claude":
					provider = "Claude Code"
				case "pi":
					provider = "Pi"
				case "opencode":
					provider = "OpenCode"
				}
			}
		}
	}
	action, fallback := tr.AgentNotificationActionsDone(), tr.NotificationsAgentDone()
	if event.Activity == "waiting-input" {
		action, fallback = tr.AgentNotificationActionsQuestion(), tr.NotificationsAgentQuestion()
	}
	if event.Activity == "waiting-permission" {
		action, fallback = tr.AgentNotificationActionsPermission(), tr.NotificationsAgentPermission()
	}
	title := notificationText(notificationText(contextName, 80)+" - "+provider+" "+action, 128)
	candidate := ""
	if event.Activity == "done" {
		for _, message := range slices.Backward(event.Snapshot.Messages) {
			if message.Role == "assistant" && message.Status == "done" {
				candidate = message.Content
				break
			}
		}
	} else {
		kind := "approval"
		if event.Activity == "waiting-input" {
			kind = "user-input"
		}
		for _, activity := range event.Snapshot.PendingInteractions {
			if activity.Kind == kind && activity.Status == "pending" {
				candidate = app.NotificationInteractionMessage(activity)
				break
			}
		}
	}
	candidates := []string{candidate, fallback, tr.AgentNotificationConversation(event.Snapshot.Thread.Title)}
	if event.Activity == "done" {
		candidates = []string{candidate, tr.AgentNotificationConversation(event.Snapshot.Thread.Title), fallback}
	}
	for _, text := range candidates {
		if body := notificationText(text, 180); body != "" {
			return title, body
		}
	}
	return title, ""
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
	if target.workspaceID == "" || d.workspaceUnavailable(target.workspaceID) {
		d.openExistingChat(target.threadID, "", "preview")
		return
	}
	d.openChatInWorkspace(target.threadID, target.workspaceID, "preview", d.beginWorkspaceNavigation(), true)
}

// A legacy notification resolves ownership before acquiring a Workspace write slot.
func (d *desktop) openExistingChat(threadID, workspaceID, openMode string) {
	if d.workspaceUnavailable(workspaceID) || workspaceID != "" && d.sidebarChatActions.changing["chat:"+threadID] {
		d.applyNavigation(nil)
		return
	}
	current := d.beginWorkspaceNavigation()
	if workspaceID != "" {
		d.openChatInWorkspace(threadID, workspaceID, openMode, current, false)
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

func (d *desktop) finishUnresolvedNotificationNavigation(current func() bool, err error) {
	if !current() {
		return
	}
	d.sidebarNavigating = false
	d.applyNavigation(nil)
	if err != nil {
		d.reportWorkspaceError(err, "userErrors.chat")
	}
}

func (d *desktop) queueResolvedNotificationChat(snapshot *c.ChatThreadSnapshot, threadID, openMode string, current func() bool) bool {
	if !current() || !chatWorkspaceMatches(snapshot, threadID, "") || d.workspaceUnavailable(snapshot.Thread.WorkspaceID) {
		return false
	}
	d.openChatInWorkspace(threadID, snapshot.Thread.WorkspaceID, openMode, current, false)
	return true
}

func chatWorkspaceMatches(snapshot *c.ChatThreadSnapshot, threadID, workspaceID string) bool {
	if snapshot == nil {
		return false
	}
	thread := snapshot.Thread
	return thread.ID == threadID && thread.ArchivedAt == nil && thread.WorkspaceID != "" &&
		thread.WorkspaceID != "standalone" && (workspaceID == "" || thread.WorkspaceID == workspaceID)
}

func activateOpenedChat(opened *c.ChatTabCreateResult) (*c.WorkspaceSession, error) {
	for _, tab := range opened.WorkspaceSession.Tabs {
		if chat, ok := tab.(*c.ChatTab); ok && chat.ThreadID == opened.Snapshot.Thread.ID {
			return core.ActivateWorkspaceTab(opened.WorkspaceSession, chat.ID)
		}
	}
	return opened.WorkspaceSession, nil
}

func (d *desktop) openChatInWorkspace(threadID, workspaceID, openMode string, current func() bool, resolveMoved bool) {
	var data *app.ActivatedProjects
	var openedThreadID string
	var navigationErr error
	var moved *c.ChatThreadSnapshot
	d.enqueueWorkspaceOperation(workspaceID, func(ctx context.Context) (*c.WorkspaceSession, error) {
		var saved *c.WorkspaceSession
		saved, openedThreadID, navigationErr = openWorkspaceChatTab(ctx, d.client, threadID, workspaceID, openMode, current)
		if resolveMoved && saved == nil && current() {
			moved = readMovedNotificationChat(ctx, d.client.ReadChat, threadID, workspaceID)
			if moved != nil {
				return nil, nil
			}
		}
		if current() {
			if navigationErr == nil && saved != nil {
				data, navigationErr = d.owner.SelectWhileCurrent(ctx, workspaceID, current)
			}
			if navigationErr != nil && data == nil {
				data, _ = d.owner.Load(ctx)
			}
		}
		// Publish any acknowledged tab write even if navigation failed.
		return saved, nil
	}, func(_ error) {
		if !current() {
			return
		}
		if moved != nil && d.queueResolvedNotificationChat(moved, threadID, openMode, current) {
			return
		}
		d.sidebarNavigating = false
		if navigationErr != nil {
			d.reportWorkspaceError(navigationErr, "userErrors.chat")
		}
		if d.applyNavigation(data) && navigationErr == nil {
			d.settings.open = false
			d.settings.returnFocus = false
			delete(d.notifications.unread, threadID)
			delete(d.notifications.unread, openedThreadID)
			if d.window != nil {
				d.window.Show()
				d.window.Focus()
			}
		}
	})
}

func readMovedNotificationChat(ctx context.Context, read func(context.Context, string) (*c.ChatThreadSnapshot, error), threadID, workspaceID string) *c.ChatThreadSnapshot {
	snapshot, err := read(ctx, threadID)
	if err == nil && chatWorkspaceMatches(snapshot, threadID, "") && snapshot.Thread.WorkspaceID != workspaceID {
		return snapshot
	}
	return nil
}

type workspaceChatOpener interface {
	ReadWorkspaceChat(context.Context, string, string) (*c.ChatThreadSnapshot, error)
	GetWorkspaceSession(context.Context, string) (*c.WorkspaceSession, error)
	OpenChatTab(context.Context, c.ChatTabOpenInput) (*c.ChatTabCreateResult, error)
	UpdateWorkspaceSession(context.Context, *c.WorkspaceSession) (*c.WorkspaceSession, error)
}

// Navigation owns the page selection. A committed tab still belongs to its
// original Workspace after the user chooses another destination.
func openWorkspaceChatTab(ctx context.Context, runtime workspaceChatOpener, threadID, workspaceID, openMode string, current func() bool) (*c.WorkspaceSession, string, error) {
	if !current() {
		return nil, "", nil
	}
	snapshot, err := runtime.ReadWorkspaceChat(ctx, workspaceID, threadID)
	if err != nil || !chatWorkspaceMatches(snapshot, threadID, workspaceID) {
		return nil, "", err
	}
	session, err := runtime.GetWorkspaceSession(ctx, workspaceID)
	if err != nil || !current() {
		return nil, "", err
	}
	opened, err := runtime.OpenChatTab(ctx, c.ChatTabOpenInput{WorkspaceID: workspaceID, ThreadID: threadID, TabID: uuid.NewString(), TargetGroupID: session.FocusedGroupID, OpenMode: openMode})
	if err != nil {
		return nil, "", err
	}
	saved, openedThreadID := opened.WorkspaceSession, opened.Snapshot.Thread.ID
	if !current() {
		return saved, openedThreadID, nil
	}
	next, err := activateOpenedChat(opened)
	if err != nil || next == saved || !current() {
		return saved, openedThreadID, err
	}
	updated, err := runtime.UpdateWorkspaceSession(ctx, next)
	if err != nil {
		return saved, openedThreadID, err
	}
	return updated, openedThreadID, nil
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
			if chat, ok := tab.(*c.ChatTab); ok && chat.ID == *group.ActiveTabID {
				delete(d.notifications.unread, chat.ThreadID)
				key := "chat:" + chat.ThreadID
				if summary, ok := d.sidebarChats.active[key]; ok && summary.CompletionID != nil {
					d.sidebarChats.receipts[key] = *summary.CompletionID
				}
			}
		}
	}
}

// The original application asks on first launch only if the OS has no recorded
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
