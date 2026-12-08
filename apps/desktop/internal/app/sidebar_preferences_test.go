package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/design"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Editing one preference must survive restart without discarding another
// family's colors, the independent mode, locale or ordered font fallback.
func TestPreferencesKeepIndependentChoicesAndRecoverWriteFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	owner := OpenPreferences(path, func(err error) { t.Fatal(err) })
	owner.Update(func(p *Preferences) {
		p.Language = "ja"
		p.Theme = "light"
		p.Appearance = design.UpdateAppearanceColor(p.Appearance, design.Light, "accent", "#123456")
		p.Appearance = design.UpdateAppearanceColor(p.Appearance, design.Dark, "accent", "#654321")
		p.Typography.UIFamilies = []string{"Menlo", "Arial"}
	})
	owner.Update(func(p *Preferences) { p.Typography.CodeSize = 21 })
	restored := OpenPreferences(path, nil)
	if restored.Current.Language != "ja" || restored.Current.Theme != "light" || restored.Current.Typography.CodeSize != 21 || len(restored.Current.Typography.UIFamilies) != 2 || restored.Current.Typography.UIFamilies[0] != "Menlo" {
		t.Fatal("preference update discarded an independent explicit choice")
	}
	appearance := restored.Current.Appearance
	if design.ResolveAppearance(appearance, design.Light).Colors.Accent != "#123456" || design.ResolveAppearance(appearance, design.Dark).Colors.Accent != "#654321" {
		t.Fatal("one mode overwrote another palette")
	}
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("block"), 0600); err != nil {
		t.Fatal(err)
	}
	var reported error
	unavailable := OpenPreferences(filepath.Join(blocker, "preferences.json"), func(err error) { reported = err })
	unavailable.Update(func(p *Preferences) { p.Language = "en" })
	if reported == nil || unavailable.Current.Language != "en" {
		t.Fatal("persistence failure hid the error or rejected the live choice")
	}
}

// Disabling notification delivery must preserve the independently chosen
// categories and audio settings so re-enabling cannot change user intent.
func TestNotificationPreferencesPreserveIndependentChoices(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	prefs := OpenPreferences(path, nil)
	prefs.Update(func(p *Preferences) {
		p.Notifications = NotificationPreferences{Timing: "never", PermissionEnabled: false, QuestionEnabled: true, Sound: "bell", SoundVolume: 37}
	})
	restored := OpenPreferences(path, nil)
	if restored.Current.Notifications != prefs.Current.Notifications {
		t.Fatal("notification settings lost on restart")
	}
	restored.Update(func(p *Preferences) { p.Notifications.Timing = "always" })
	policy := restored.Current.Notifications
	if policy.Allows("waiting-permission", false) || !policy.Allows("waiting-input", true) || !policy.Allows("done", true) {
		t.Fatal("independent category policy was lost")
	}
	restored.Update(func(p *Preferences) { p.Notifications.Timing = "when-unfocused" })
	if restored.Current.Notifications.Allows("done", true) || !restored.Current.Notifications.Allows("done", false) {
		t.Fatal("focus policy dispatched to the wrong window state")
	}
	if err := os.WriteFile(path, []byte(`{"notifications":{"permissionEnabled":false,"questionEnabled":false,"sound":"bell","soundVolume":"damaged"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	repaired := OpenPreferences(path, nil).Current.Notifications
	if repaired.PermissionEnabled || repaired.QuestionEnabled || repaired.Sound != "bell" {
		t.Fatal("corrupt sibling erased independent user preferences")
	}

}

// A late permission query must not notify for an interaction already answered,
// and opening old completed history must never replay completion notifications.
func TestChatNotificationsTrackBackgroundOwnershipAndRejectStaleDispatch(t *testing.T) {
	tracker := NewChatNotificationTracker()
	sequence := int64(1)
	summary := c.WorktreeAgentSummary{Kind: "chat", WorktreeID: "worktree", ThreadID: "background", Title: "Conversation", Sequence: &sequence, Activity: "idle"}
	completed := time.Now().Add(time.Hour).Format(time.RFC3339Nano)
	thread := c.ChatThread{ID: summary.ThreadID, WorktreeID: summary.WorktreeID, Title: summary.Title, Status: "idle", LatestTurn: &c.ChatLatestTurn{State: "done", CompletedAt: &completed}}
	event := c.ChatUpdatedEvent{ThreadID: thread.ID, WorktreeID: thread.WorktreeID, Sequence: 1, Thread: thread}
	tracker.UpdateTranscript(event)
	if _, notify := tracker.ObserveSummary(summary, true, false); notify {
		t.Fatal("transcript date replayed completion without Runtime authority")
	}
	sequence = 2
	summary.Activity = "waiting-permission"
	observed, notify := tracker.ObserveSummary(summary, true, true)
	if !notify || observed.Activity != "waiting-permission" {
		t.Fatal("background approval was ignored")
	}
	if _, notify = tracker.ObserveSummary(summary, true, true); notify {
		t.Fatal("duplicate upsert replayed permission notification")
	}
	sequence = 3
	summary.Activity = "working"
	tracker.ObserveSummary(summary, true, true)
	if _, valid := tracker.Current(observed); valid {
		t.Fatal("answered interaction retained dispatch authority")
	}
	sequence = 4
	summary.Activity = "done"
	done, notify := tracker.ObserveSummary(summary, true, true)
	if !notify {
		t.Fatal("Runtime completion was not observed")
	}
	sequence = 5
	summary.Title = "updated title"
	if _, notify = tracker.ObserveSummary(summary, true, true); notify {
		t.Fatal("metadata enrichment repeated completion")
	}
	current, valid := tracker.Current(done)
	if !valid || current.Snapshot.Thread.Title != "updated title" {
		t.Fatal("delayed notification used stale metadata")
	}
	event.Sequence = 6
	event.Thread.ArchivedAt = &completed
	event.Messages = []c.ChatMessage{{ID: "old-message"}}
	tracker.UpdateTranscript(event)
	if _, retained := tracker.snapshots[thread.ID]; retained {
		t.Fatal("a late archived transcript restored content in the notification tracker")
	}
	tracker.ObserveSummary(summary, false, true)
	if _, valid = tracker.Current(done); valid {
		t.Fatal("inactive history retained dispatch authority")
	}
}

// A failed preference write must not acquire an OS resource or silently change
// policy. Losing a resident execution releases only this host's assertion.
func TestPowerPolicyRetainsSavedOwnershipAndReleasesOnDisconnect(t *testing.T) {
	blocker := &powerAssertionFixture{}
	path := filepath.Join(t.TempDir(), "power-preferences.json")
	reject := true
	service := NewPowerService(c.PowerPreferences{}, "darwin", blocker, nil, func(value c.PowerPreferences) error {
		if reject {
			return errors.New("disk full")
		}
		return WritePowerPreferences(path, value)
	}, nil)
	defer service.Close()
	service.SetWorkingCount(1, false)
	enabled := true
	if status, err := service.Update(c.PowerPreferencesPatch{PreventSleep: &enabled}); err == nil || status.Preferences.PreventSleep || blocker.held {
		t.Fatal("failed persistence changed resource ownership")
	}
	reject = false
	status, err := service.Update(c.PowerPreferencesPatch{PreventSleep: &enabled})
	if err != nil || !blocker.held || status.Sleep.State != "requested" {
		t.Fatalf("saved policy did not retain actual assertion: %+v %v", status, err)
	}
	if !ReadPowerPreferences(path).PreventSleep {
		t.Fatal("accepted device preference did not survive a new owner")
	}
	service.SetWorkingCount(0, true)
	if blocker.held || service.Status().Sleep.Error == nil || *service.Status().Sleep.Error != "sync" {
		t.Fatal("disconnected execution retained assertion or hid synchronization error")
	}
	service.SetWorkingCount(0, false)
	if service.Status().Sleep.State != "waiting" {
		t.Fatal("idle owner must retain opt-in without claiming an assertion")
	}
	service.SetWorkingCount(1, false)
	service.Close()
	if blocker.held {
		t.Fatal("host shutdown leaked its assertion")
	}
}

// A persisted switch cannot be presented as successful when the OS rejects it;
// retries must acquire actual ownership and failed release remains visible.
func TestPowerPolicyVerifiesOSOwnershipAndRetry(t *testing.T) {
	blocker := &powerAssertionFixture{startError: errors.New("OS unavailable")}
	now := time.Unix(100, 0)
	var retry func()
	service := newPowerService(c.PowerPreferences{PreventSleep: true}, "darwin", blocker, nil, func(c.PowerPreferences) error { return nil }, nil, powerClock{now: func() time.Time { return now }, after: func(_ time.Duration, fn func()) func() { retry = fn; return func() { retry = nil } }})
	defer service.Close()
	service.SetWorkingCount(1, false)
	if service.Status().Sleep.State != "failed" || blocker.held || retry == nil {
		t.Fatal("OS rejection was reported as acquired or never scheduled for retry")
	}
	blocker.startError = nil
	now = now.Add(30 * time.Second)
	retry()
	if !blocker.held || service.Status().Sleep.State != "requested" {
		t.Fatal("retry did not acquire actual ownership")
	}
	blocker.stopError = errors.New("release rejected")
	service.SetWorkingCount(0, false)
	if status := service.Status(); status.Sleep.Error == nil || *status.Sleep.Error != "release" || !blocker.held {
		t.Fatal("failed release lost ownership or concealed failure")
	}
	blocker.stopError = nil
	service.Reconcile()
	if blocker.held || service.Status().Sleep.State != "waiting" {
		t.Fatal("release recovery leaked assertion")
	}
}

type powerAssertionFixture struct {
	held                  bool
	startError, stopError error
}

func (f *powerAssertionFixture) Start() error {
	if f.startError != nil {
		return f.startError
	}
	f.held = true
	return nil
}
func (f *powerAssertionFixture) Stop() error {
	if f.stopError != nil {
		return f.stopError
	}
	f.held = false
	return nil
}
func (f *powerAssertionFixture) Active() bool { return f.held }

// Temporarily removing an installed application must not erase the explicit
// default. Reinstalling it must restore the user's choice without another edit.
func TestExternalApplicationPreferencePreservesUnavailableChoice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	preferences := OpenPreferences(path, nil)
	selected := "zed"
	preferences.Update(func(p *Preferences) { p.DefaultExternalApplicationID = &selected })
	restored := OpenPreferences(path, nil)
	available := []c.AvailableExternalApplication{{ID: "vscode", Label: "VS Code"}, {ID: "zed", Label: "Zed"}}
	if ResolveDefaultExternalApplication(restored.Current.DefaultExternalApplicationID, available) != "zed" {
		t.Fatal("explicit default was lost across restart")
	}
	if ResolveDefaultExternalApplication(restored.Current.DefaultExternalApplicationID, available[:1]) != "vscode" {
		t.Fatal("removed application remained the actionable default")
	}
	if restored.Current.DefaultExternalApplicationID == nil || *restored.Current.DefaultExternalApplicationID != "zed" {
		t.Fatal("fallback erased the user's saved intent")
	}
	if ResolveDefaultExternalApplication(restored.Current.DefaultExternalApplicationID, nil) != "" {
		t.Fatal("empty installation inventory invented an actionable application")
	}
	if ResolveDefaultExternalApplication(restored.Current.DefaultExternalApplicationID, available) != "zed" {
		t.Fatal("reinstalled application did not regain its explicit preference")
	}
}
