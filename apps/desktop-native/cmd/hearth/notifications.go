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
	pendingThread      string
	navigationClosed   bool
	navigationRetry    *time.Timer
	navigationCancel   context.CancelFunc
	deliveryContext    context.Context
	cancelDelivery     context.CancelFunc
}

func (d *desktop) mountNotifications() {
	if err := platform.PrepareNotificationIdentity(); err != nil {
		log.Printf("notification identity: %v", err)
	}
	d.notifications = notificationState{chats: app.NewChatNotificationTracker(), inFlight: map[string]bool{}, unread: map[string]string{}}
	d.notifications.deliveryContext, d.notifications.cancelDelivery = context.WithCancel(context.Background())
	offClick := mygo.App.OnNotificationClick(func(id string) {
		parts := strings.Split(id, ":")
		if len(parts) != 4 || parts[0] != "chat" {
			return
		}
		if _, err := uuid.Parse(parts[1]); err != nil {
			return
		}
		if _, err := strconv.ParseInt(parts[2], 10, 64); err != nil {
			return
		}
		if !slices.Contains([]string{"done", "waiting-input", "waiting-permission"}, parts[3]) {
			return
		}
		d.openNotificationChat(parts[1])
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
				notification := mygo.NewNotification(mygo.NotificationOptions{ID: current.ID, Title: title, Body: body, Silent: prefs.Sound != "system", Group: "chat-status"})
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

var notificationControls = regexp.MustCompile("\\x1b\\[[0-?]*[ -/]*[@-~]")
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

func (d *desktop) openNotificationChat(threadID string) {
	if d.busy {
		d.notifications.pendingThread = threadID
		if d.window != nil {
			d.window.Invalidate()
		}
		return
	}
	d.openExistingChat(threadID, "", "preview")
}

// Read the durable target before navigating. Removed or archived conversations
// must never create a replacement Thread or navigate to another Workspace.
func (d *desktop) openExistingChat(threadID, workspaceID, openMode string) {
	d.busy, d.sidebarNavigating = true, true
	go func() {
		ctx := context.Background()
		snapshot, err := d.client.ReadWorkspaceChat(ctx, workspaceID, threadID)
		var data *app.ActivatedProjects
		if err == nil && snapshot.Thread.ArchivedAt == nil {
			var session *c.WorkspaceSession
			session, err = d.client.GetWorkspaceSession(ctx, snapshot.Thread.WorkspaceID)
			if err == nil {
				var opened *c.ChatTabCreateResult
				opened, err = d.client.OpenChatTab(ctx, c.ChatTabOpenInput{WorkspaceID: snapshot.Thread.WorkspaceID, ThreadID: threadID, TabID: uuid.NewString(), TargetGroupID: session.FocusedGroupID, OpenMode: openMode})
				if err == nil {
					snapshot = opened.Snapshot
					for _, tab := range opened.WorkspaceSession.Tabs {
						if chat, ok := tab.(*c.ChatTab); ok && chat.ThreadID == snapshot.Thread.ID {
							var next *c.WorkspaceSession
							next, err = core.ActivateWorkspaceTab(opened.WorkspaceSession, chat.ID)
							if err == nil {
								_, err = d.client.UpdateWorkspaceSession(ctx, next)
							}
							break
						}
					}
				}
			}
			if err == nil {
				data, err = d.owner.Select(ctx, snapshot.Thread.WorkspaceID)
			}
		}
		mygo.RunOnMain(func() {
			d.busy, d.sidebarNavigating = false, false
			if err != nil {
				d.failure = d.tr.UserError(err, "userErrors.chat")
			} else if data != nil {
				d.data = data
				d.settings.open = false
				d.settings.returnFocus = false
				delete(d.notifications.unread, threadID)
				d.updateSSHAuthenticationScope()
			}
			if d.window != nil {
				d.window.Show()
				d.window.Focus()
				d.window.Invalidate()
			}
		})
	}()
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
