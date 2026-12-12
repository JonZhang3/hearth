package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/design"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Editing one preference must survive restart without discarding another
// family's colors, the independent mode, locale or ordered font fallback.
func TestPreferencesKeepIndependentChoicesAndRecoverWriteFailure(t *testing.T) {
	root := t.TempDir()
	owner := OpenPreferences(root, func(err error) { t.Fatal(err) })
	owner.Update(func(p *Preferences) {
		p.Language = "ja"
		p.Theme = "light"
		p.Appearance = design.UpdateAppearanceColor(p.Appearance, design.Light, "accent", "#123456")
		p.Appearance = design.UpdateAppearanceColor(p.Appearance, design.Dark, "accent", "#654321")
		p.Typography.UIFamilies = []string{"Menlo", "Arial"}
	})
	owner.Update(func(p *Preferences) { p.Typography.CodeSize = 21 })
	owner.Close()
	restored := OpenPreferences(root, nil)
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
	unavailable := OpenPreferences(blocker, func(err error) { reported = err })
	unavailable.Update(func(p *Preferences) { p.Language = "en" })
	unavailable.Close()
	if reported == nil || unavailable.Current.Language != "en" {
		t.Fatal("persistence failure hid the error or rejected the live choice")
	}
}

// Disabling notification delivery must preserve the independently chosen
// categories and audio settings so re-enabling cannot change user intent.
func TestNotificationPreferencesPreserveIndependentChoices(t *testing.T) {
	root := t.TempDir()
	prefs := OpenPreferences(root, nil)
	prefs.Update(func(p *Preferences) {
		p.Notifications = NotificationPreferences{Timing: "never", PermissionEnabled: false, QuestionEnabled: true, Sound: "bell", SoundVolume: 37}
	})
	prefs.Close()
	restored := OpenPreferences(root, nil)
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
	restored.Close()
	if err := os.WriteFile(filepath.Join(root, "config.toml"), []byte("[notifications]\npermission = false\nquestion = false\nsound = \"bell\"\nvolume = \"damaged\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	repaired := OpenPreferences(root, nil)
	if n := repaired.Current.Notifications; n.PermissionEnabled || n.QuestionEnabled || n.Sound != "bell" || n.SoundVolume != 100 {
		t.Fatal("corrupt sibling erased independent user preferences")
	}
	if problems := repaired.Problems(); len(problems) != 1 || problems[0].Key != "notifications.volume" {
		t.Fatalf("the invalid value was not reported: %v", repaired.Problems())
	}
}

// A late permission query must not notify for an interaction already answered,
// and opening old completed history must never replay completion notifications.
func TestChatNotificationsTrackBackgroundOwnershipAndRejectStaleDispatch(t *testing.T) {
	tracker := NewChatNotificationTracker()
	sequence := int64(1)
	summary := c.ChatSummary{Kind: "chat", WorktreeID: "worktree", ThreadID: "background", Title: "Conversation", Sequence: &sequence, Activity: "idle"}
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
	root := t.TempDir()
	preferences := OpenPreferences(root, nil)
	reject := true
	service := NewPowerService(c.PowerPreferences{}, "darwin", blocker, nil, func(value c.PowerPreferences) error {
		if reject {
			return errors.New("disk full")
		}
		preferences.Update(func(p *Preferences) { p.Power = value })
		return preferences.Flush()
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
	if !OpenPreferences(root, nil).Current.Power.PreventSleep {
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
	root := t.TempDir()
	preferences := OpenPreferences(root, nil)
	selected := "zed"
	preferences.Update(func(p *Preferences) { p.DefaultExternalApplicationID = &selected })
	preferences.Close()
	restored := OpenPreferences(root, nil)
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

// Upgrading must keep every setting an earlier version saved, leave the
// Runtime's tables and the user's comments in config.toml as written, and
// never undo a newer edit when it runs again after an interruption.
func TestPreferencesUpgradeKeepsSettingsAndNewerEdits(t *testing.T) {
	root := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	write("preferences.json", `{"theme":"dark","language":"ja","typography":{"UISize":13,"CodeSize":14},"pointerCursor":false,
		"appearance":{"series":"hearth","overrides":{"hearth":{"dark":{"accent":"#123456"}}}},
		"providerModels":{"codex":{"orderedIds":["b","a"]}},"defaultExternalApplicationId":"zed",
		"shortcuts":{"darwin":{"project.open":[{"type":"keyboard","key":"k","modifiers":["shift","meta"]}]}},
		"lastChatProvider":"claude","sidebarCollapsedProjects":{"p":true}}`)
	write("power-preferences.json", `{"preventSleep":true,"keepAwakeOnLidClose":false}`)
	// A newer edit config.toml already holds wins over the earlier file.
	write("config.toml", "# mine\n[mcp.servers.docs]\ncommand = \"docs\"\n\n[appearance]\ntheme = \"light\"\n")
	store := OpenPreferences(root, func(err error) { t.Fatal(err) })
	p := store.Current
	if p.Theme != "light" || p.Language != "ja" || p.Typography.UISize != 13 || p.PointerCursor || !p.Power.PreventSleep ||
		p.ProviderModels["codex"].Ordered[1] != "a" || p.DefaultExternalApplicationID == nil || *p.DefaultExternalApplicationID != "zed" ||
		design.ResolveAppearance(p.Appearance, design.Dark).Colors.Accent != "#123456" || p.LastChatProvider != "claude" || !p.SidebarCollapsedProjects["p"] {
		t.Fatalf("upgrading lost a setting: %+v", p)
	}
	if binding := p.Shortcuts["darwin"]["project.open"]; len(binding) != 1 || binding[0].Key != "k" {
		t.Fatalf("upgrading lost a shortcut: %+v", p.Shortcuts)
	}
	config := read("config.toml")
	if !strings.HasPrefix(config, "# mine\n[mcp.servers.docs]\ncommand = \"docs\"\n") || !strings.Contains(config, `theme = "light"`) || strings.Contains(config, `theme = "dark"`) {
		t.Fatalf("upgrading rewrote what config.toml already held:\n%s", config)
	}
	if !strings.Contains(read("keybindings.json"), `"key": "cmd+shift+k"`) {
		t.Fatalf("shortcuts were not written readably:\n%s", read("keybindings.json"))
	}
	for _, name := range []string{"preferences.json", "power-preferences.json"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatalf("%s outlived the upgrade", name)
		}
	}
	// Running again, as after an interruption before the old files went,
	// keeps the value changed since.
	store.Update(func(p *Preferences) { p.Language = "en" })
	store.Close()
	write("preferences.json", `{"language":"ja"}`)
	if again := OpenPreferences(root, nil); again.Current.Language != "en" {
		t.Fatal("a repeated upgrade undid a newer edit")
	}
}

// Another writer of config.toml, such as the Runtime saving Provider settings
// or the user's editor, must never lose its edit to a Desktop write, and a
// file that is not valid TOML is never rewritten.
func TestPreferencesShareConfigFileWithOtherWriters(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "config.toml")
	store := OpenPreferences(root, nil)
	store.Update(func(p *Preferences) { p.Theme = "dark"; p.AutoSaveMode = "after-delay" })
	// Between the edit and its write: the Runtime saves its table and the user
	// edits auto_save by hand.
	if err := os.WriteFile(path, []byte("[providers]\ncheck_for_updates = false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	store.Close()
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "check_for_updates = false") || !strings.Contains(string(raw), `theme = 'dark'`) {
		t.Fatalf("one writer lost its edit:\n%s", raw)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(raw), `auto_save = 'after-delay'`, `auto_save = "on-focus-change"`, 1)), 0600); err != nil {
		t.Fatal(err)
	}
	kept := 0
	store.OnExternalEdit(func() { kept++ })
	store.Update(func(p *Preferences) { p.AutoSaveMode = "on-window-change" })
	store.Close()
	if raw, _ = os.ReadFile(path); !strings.Contains(string(raw), `auto_save = "on-focus-change"`) {
		t.Fatalf("a Desktop write overwrote the hand edit of the same key:\n%s", raw)
	}
	if kept != 1 {
		t.Fatal("the kept hand edit was not announced, so Settings would keep showing the discarded value")
	}
	if !store.Reload() || store.Current.AutoSaveMode != "on-focus-change" {
		t.Fatal("the hand edit did not apply after a reload")
	}
	// A choice made while the files are read in the background is newer than
	// what was read, so the reload must not replace it.
	if err := os.WriteFile(path, []byte(strings.Replace(string(raw), `auto_save = "on-focus-change"`, `auto_save = "off"`, 1)), 0600); err != nil {
		t.Fatal(err)
	}
	read := store.LoadFiles()
	store.Update(func(p *Preferences) { p.Theme = "light" })
	if changed, _ := store.ApplyReload(read); changed || store.Current.Theme != "light" {
		t.Fatal("a reload read before an edit replaced that edit")
	}
	store.Close()
	if !store.Reload() || store.Current.Theme != "light" || store.Current.AutoSaveMode != "off" {
		t.Fatal("the next reload lost the edit or the file's change")
	}
	// Changing a setting back to its default leaves the file as it was.
	before, _ := os.ReadFile(path)
	store.Update(func(p *Preferences) { p.PointerCursor = false })
	store.Close()
	store.Update(func(p *Preferences) { p.PointerCursor = true })
	store.Close()
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatalf("a setting back at its default left a trace:\n%s", after)
	}
	broken := []byte("[appearance\ntheme = \"dark\"\n")
	if err := os.WriteFile(path, broken, 0600); err != nil {
		t.Fatal(err)
	}
	store.Reload()
	store.Update(func(p *Preferences) { p.Theme = "light" })
	store.Close()
	if after, _ := os.ReadFile(path); string(after) != string(broken) {
		t.Fatal("a file that is not valid TOML was rewritten")
	}
	if store.Current.Theme != "light" || len(store.Problems()) == 0 {
		t.Fatal("the invalid file rejected the live choice or went unreported")
	}
}

// One platform's chords must never apply on another, and one entry that
// cannot be read must not cost the others.
func TestKeybindingsApplyPerPlatform(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "keybindings.json"), []byte(`{
  "macos": [{ "command": "project.open", "key": "cmd+k" }],
  "linux": [{ "command": "project.open", "key": "ctrl+k" }, { "command": "no.such.command", "key": "ctrl+j" }, { "command": "tab.new", "key": "ctrl+nope" }]
}`), 0600); err != nil {
		t.Fatal(err)
	}
	store := OpenPreferences(root, nil)
	mac := store.Current.Shortcuts[shortcuts.Darwin]["project.open"]
	linux := store.Current.Shortcuts[shortcuts.Linux]["project.open"]
	if len(mac) != 1 || !slices.Equal(mac[0].Modifiers, []string{"meta"}) || len(linux) != 1 || !slices.Equal(linux[0].Modifiers, []string{"ctrl"}) {
		t.Fatalf("a platform used another platform's chord: %+v", store.Current.Shortcuts)
	}
	if problems := store.Problems(); len(problems) != 2 {
		t.Fatalf("the unreadable entries were not each reported: %v", problems)
	}
}

// Removing a Provider instance must not cost its model order: adding an
// instance with the same ID back restores it, and unrelated writes keep it.
func TestModelPickerOrderOutlivesItsInstance(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "config.toml")
	if err := os.WriteFile(path, []byte("[model_picker.gone]\norder = [\"b\", \"a\"]\nhidden = [\"c\"]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	store := OpenPreferences(root, nil)
	if len(store.Problems()) != 0 {
		t.Fatalf("a removed instance's order was reported as a problem: %v", store.Problems())
	}
	store.Update(func(p *Preferences) { p.Theme = "dark" })
	store.Close()
	restored := OpenPreferences(root, nil).Current.ProviderModels["gone"]
	if !slices.Equal(restored.Ordered, []string{"b", "a"}) || !slices.Equal(restored.Hidden, []string{"c"}) {
		t.Fatalf("an unrelated write lost a removed instance's order: %+v", restored)
	}
}
