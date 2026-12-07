package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/JonZhang3/hearth/apps/desktop/internal/design"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A window becoming smaller must not permanently discard the user's saved
// worktree width. Only an explicit resize or toggle may change preferences.
func TestShellPreferencesPreserveExplicitChoicesAcrossWindowChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shell.json")
	s := OpenShellLayout(path, func(err error) { t.Fatal(err) })
	s.CommitWidth(380, 420)
	s.Resolve(600, true, 320)
	if restored := OpenShellLayout(path, nil); restored.Width != 380 || !restored.Open {
		t.Fatal("window constraint overwrote the explicit preference")
	}
	s.Toggle()
	restored := OpenShellLayout(path, nil)
	if restored.Open || restored.Width != 380 {
		t.Fatal("collapse discarded width or failed to survive restart")
	}
	restored.Toggle()
	if !OpenShellLayout(path, nil).Open {
		t.Fatal("reopening sidebar was not persisted")
	}
	// Unavailable renderer storage must not lock the user out of navigation.
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	var reported error
	unavailable := OpenShellLayout(filepath.Join(blocker, "shell.json"), func(err error) { reported = err })
	unavailable.Toggle()
	if unavailable.Open || reported == nil {
		t.Fatal("failed persistence prevented navigation or hid write failure")
	}
}

func sidebarFixture(id string) *c.SidebarState {
	return &c.SidebarState{ProjectOrder: []string{id}, Pins: []c.SidebarPin{}}
}

// A late refresh cannot undo accepted navigation, and a second drag/pin cannot
// start while the first operation's authoritative follow-up read is still pending.
func TestSidebarPreferencesRejectsStaleReadsAcrossMutation(t *testing.T) {
	s := NewSidebarPreferencesState()
	initial := s.Mount()
	if effect := s.CompleteRefresh(initial, sidebarFixture("initial"), nil); !effect.Changed {
		t.Fatal("initial preferences not loaded")
	}
	stale := s.BeginRefresh()
	mutation, accepted := s.BeginMutation()
	if !accepted {
		t.Fatal("first mutation rejected")
	}
	if _, accepted := s.BeginMutation(); accepted {
		t.Fatal("overlapping mutation could race the committed order")
	}
	effect := s.ResolveMutation(mutation, sidebarFixture("committed"), nil)
	if !effect.Changed || effect.Refresh == 0 {
		t.Fatal("committed state and follow-up read were not published")
	}
	if s.CompleteRefresh(stale, sidebarFixture("old"), nil).Changed {
		t.Fatal("old refresh overwrote committed navigation")
	}
	if s.CompleteRefresh(stale, nil, errors.New("old failure")).ErrorKey != "" {
		t.Fatal("stale failure obscured successful operation")
	}
	if _, accepted := s.BeginMutation(); accepted {
		t.Fatal("write exclusion ended before authoritative refresh settled")
	}
	current := s.BeginRefresh() // A sidebar.changed event or Runtime restart supersedes the follow-up read.
	if s.CompleteRefresh(effect.Refresh, sidebarFixture("superseded"), nil).Changed {
		t.Fatal("restart refresh did not own the result")
	}
	s.CompleteRefresh(current, sidebarFixture("latest"), nil)
	s.FinishMutation(mutation)
	snapshot := s.Snapshot()
	if snapshot.Busy || snapshot.State.ProjectOrder[0] != "latest" {
		t.Fatal("latest accepted navigation was lost")
	}
	snapshot.State.ProjectOrder[0] = "caller mutation"
	if s.Snapshot().State.ProjectOrder[0] != "latest" {
		t.Fatal("consumer mutated provider-owned preferences")
	}
}

// Failed refresh after a successful move must retain the committed navigation;
// failure is visible and releases mutation ownership so the user can retry.
func TestSidebarPreferencesFailureRetainsCommittedStateAndRetry(t *testing.T) {
	s := NewSidebarPreferencesState()
	read := s.Mount()
	s.CompleteRefresh(read, sidebarFixture("initial"), nil)
	mutation, _ := s.BeginMutation()
	effect := s.ResolveMutation(mutation, sidebarFixture("committed"), nil)
	failure := s.CompleteRefresh(effect.Refresh, nil, errors.New("runtime disconnected"))
	if failure.ErrorKey == "" {
		t.Fatal("refresh failure was hidden")
	}
	s.FinishMutation(mutation)
	if s.Snapshot().State.ProjectOrder[0] != "committed" || s.Snapshot().Busy {
		t.Fatal("refresh failure discarded committed preferences or prevented retry")
	}
	retry, accepted := s.BeginMutation()
	if !accepted {
		t.Fatal("retry could not acquire mutation ownership")
	}
	s.FinishMutation(mutation)
	if _, accepted := s.BeginMutation(); accepted {
		t.Fatal("old completion released the newer mutation")
	}
	if s.ResolveMutation(retry, nil, errors.New("write failed")).ErrorKey == "" {
		t.Fatal("mutation failure was hidden")
	}
	if s.Snapshot().State.ProjectOrder[0] != "committed" || s.Snapshot().Busy {
		t.Fatal("failed mutation changed accepted navigation")
	}
}

// Closing the owner invalidates pending reads without publishing a stale result
// into a reattached view. An accepted Runtime write is not silently canceled.
func TestSidebarPreferencesUnmountPreservesRequestOwnership(t *testing.T) {
	s := NewSidebarPreferencesState()
	old := s.Mount()
	s.Unmount()
	current := s.Mount()
	if s.CompleteRefresh(old, sidebarFixture("old"), nil).Changed {
		t.Fatal("old lifetime published into reattached view")
	}
	s.CompleteRefresh(current, sidebarFixture("current"), nil)
	mutation, _ := s.BeginMutation()
	s.Unmount()
	effect := s.ResolveMutation(mutation, sidebarFixture("committed elsewhere"), nil)
	if effect.Changed || effect.Refresh == 0 {
		t.Fatal("unmount published state or silently canceled required refresh")
	}
	if s.CompleteRefresh(effect.Refresh, sidebarFixture("invisible"), nil).Changed {
		t.Fatal("unmounted owner accepted a refresh")
	}
	s.FinishMutation(mutation)
	if s.Snapshot().State.ProjectOrder[0] != "current" {
		t.Fatal("unmounted state was replaced by a late write response")
	}
}

// Accepted pin writes survive Sidebar unmount; their follow-up cannot publish to
// a dead view, and a remounted view must reread durable state after restart.
func TestSidebarControllerPreservesAcceptedWriteAcrossUnmount(t *testing.T) {
	api := &sidebarControllerAPI{reads: make(chan chan sidebarAnswer, 12), pins: make(chan sidebarPinCall, 4)}
	queue := make(chan func(), 24)
	renders, errors := 0, []string{}
	p := NewSidebarPreferencesController(context.Background(), api, func(f func()) { queue <- f }, func() { renders++ }, func(key string) { errors = append(errors, key) })
	step := func() {
		t.Helper()
		select {
		case f := <-queue:
			f()
		case <-time.After(5 * time.Second):
			t.Fatal("missing completion")
		}
	}
	read := func() chan sidebarAnswer {
		t.Helper()
		select {
		case r := <-api.reads:
			return r
		case <-time.After(5 * time.Second):
			t.Fatal("missing read")
			return nil
		}
	}
	empty := c.SidebarState{ProjectOrder: []string{}, Pins: []c.SidebarPin{}}
	p.Mount()
	first, second := read(), read()
	first <- sidebarAnswer{value: &empty}
	step()
	second <- sidebarAnswer{value: &empty}
	step()
	if p.Snapshot().Busy {
		t.Fatal("initial reads did not load")
	}
	target := c.SidebarTarget{Kind: "project", ID: "p"}
	p.Pin(target)
	var call sidebarPinCall
	select {
	case call = <-api.pins:
	case <-time.After(5 * time.Second):
		t.Fatal("missing write")
	}
	if call.input.Target != target || !call.input.Pinned {
		t.Fatal("wrong pin intent")
	}
	p.Pin(target)
	oldEvent := api.changed
	oldEvent() // Queued before cleanup, delivered after reattachment.
	p.Unmount()
	if api.unsubscribed != 2 {
		t.Fatal("subscriptions leaked")
	}
	rendered := renders
	committed := empty
	committed.Pins = []c.SidebarPin{{Target: target}}
	call.result <- sidebarAnswer{value: &committed}
	step() // Old queued event is ignored.
	step() // Accepted write still completes and requests its follow-up.
	followup := read()
	followup <- sidebarAnswer{value: &committed}
	step()
	if renders != rendered {
		t.Fatal("unmounted Sidebar received a render")
	}
	select {
	case <-api.pins:
		t.Fatal("overlapping mutation executed")
	default:
	}
	p.Mount()
	a, b := read(), read()
	a <- sidebarAnswer{value: &committed}
	step()
	b <- sidebarAnswer{value: &committed}
	step()
	p.Pin(target)
	select {
	case call = <-api.pins:
	case <-time.After(5 * time.Second):
		t.Fatal("missing unpin")
	}
	if call.input.Pinned {
		t.Fatal("toggle ignored committed pins")
	}
	call.result <- sidebarAnswer{err: fmt.Errorf("write rejected")}
	step()
	if p.Snapshot().Busy || len(errors) != 1 {
		t.Fatal("failed write did not release retry or report error")
	}
	api.restart()
	step()
	refreshed := read()
	refreshed <- sidebarAnswer{value: &empty}
	step()
	if len(p.Snapshot().State.Pins) != 0 {
		t.Fatal("restart retained stale preferences")
	}
	p.Unmount()
}

type sidebarAnswer struct {
	value *c.SidebarState
	err   error
}
type sidebarPinCall struct {
	input  c.SidebarPinInput
	result chan sidebarAnswer
}
type sidebarControllerAPI struct {
	reads            chan chan sidebarAnswer
	pins             chan sidebarPinCall
	changed, restart func()
	unsubscribed     int
}

func (a *sidebarControllerAPI) GetSidebarState(ctx context.Context) (*c.SidebarState, error) {
	ch := make(chan sidebarAnswer, 1)
	a.reads <- ch
	select {
	case result := <-ch:
		return result.value, result.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (a *sidebarControllerAPI) PinSidebarItem(ctx context.Context, input c.SidebarPinInput) (*c.SidebarState, error) {
	ch := make(chan sidebarAnswer, 1)
	a.pins <- sidebarPinCall{input, ch}
	select {
	case result := <-ch:
		return result.value, result.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (a *sidebarControllerAPI) MoveSidebarItem(context.Context, c.SidebarMoveInput) (*c.SidebarState, error) {
	panic("unexpected move")
}
func (a *sidebarControllerAPI) OnSidebarChanged(f func()) func() {
	a.changed = f
	return func() { a.unsubscribed++ }
}
func (a *sidebarControllerAPI) OnRuntimeRestart(f func()) func() {
	a.restart = f
	return func() { a.unsubscribed++ }
}

// Pinned Projects cannot become invisible insertion anchors in the ordinary
// Project list, and the pin region keeps its own order.
func TestSidebarMovementScopesExcludePinnedProjects(t *testing.T) {
	projects := []c.ProjectWithWorktrees{{Project: c.Project{ID: "p"}}, {Project: c.Project{ID: "q"}}, {Project: c.Project{ID: "r"}}}
	state := c.SidebarState{ProjectOrder: []string{"r", "q", "p"}, Pins: []c.SidebarPin{{Target: c.SidebarTarget{Kind: "project", ID: "q"}}}}
	got := SidebarSiblings(projects, state, "tree")
	if len(got) != 2 || got[0].ID != "r" || got[1].ID != "p" {
		t.Fatal("pinned Project became a tree drop anchor", got)
	}
	got = SidebarSiblings(projects, state, "pins")
	if len(got) != 1 || got[0].ID != "q" {
		t.Fatal("pin region lost its shortcut", got)
	}
}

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

// A refresh or removed subtree must never publish stale filesystem identities
// back into the current Worktree, even when older IO completes last.
func TestExplorerReadsCannotResurrectSupersededOrRemovedEntries(t *testing.T) {
	loader := NewExplorerDirectoryLoader(nil)
	defer loader.Close()
	started, release := make(chan struct{}), make(chan struct{})
	type result struct {
		entries []c.DirectoryEntry
		err     error
	}
	older := make(chan result, 1)
	go func() {
		e, _, err := loader.Load(context.Background(), "parent", false, func(context.Context) ([]c.DirectoryEntry, error) {
			close(started)
			<-release
			return []c.DirectoryEntry{{Name: "deleted.txt", RelativePath: "parent/deleted.txt", Kind: "file"}}, nil
		})
		older <- result{e, err}
	}()
	<-started
	_, _, err := loader.Load(context.Background(), "parent", true, func(context.Context) ([]c.DirectoryEntry, error) {
		return []c.DirectoryEntry{{Name: "current.txt", RelativePath: "parent/current.txt", Kind: "file"}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	close(release)
	old := <-older
	if old.err != nil || len(old.entries) != 1 || old.entries[0].Name != "current.txt" {
		t.Fatalf("superseded waiter returned removed identity: %+v", old)
	}
	started, release = make(chan struct{}), make(chan struct{})
	go func() {
		e, _, err := loader.Load(context.Background(), "parent/nested", false, func(context.Context) ([]c.DirectoryEntry, error) {
			close(started)
			<-release
			return []c.DirectoryEntry{{Name: "orphan"}}, nil
		})
		older <- result{e, err}
	}()
	<-started
	loader.InvalidateSubtrees(ExplorerSubtrees{"parent": true})
	close(release)
	if got := <-older; !errors.Is(got.err, context.Canceled) || len(got.entries) != 0 {
		t.Fatalf("removed subtree reappeared: %+v", got)
	}
}

// A directory created while the Worktree watcher is stopped must still open
// when the user follows its Chat link after returning to the Worktree.
func TestExplorerRevealFindsDirectoryCreatedWhileAway(t *testing.T) {
	loader := NewExplorerDirectoryLoader(nil)
	defer loader.Close()
	ctx := context.Background()
	var listing []c.DirectoryEntry
	read := func(context.Context) ([]c.DirectoryEntry, error) { return listing, nil }
	if _, _, err := loader.Load(ctx, "docs", false, read); err != nil {
		t.Fatal(err)
	}
	listing = []c.DirectoryEntry{{RelativePath: "docs/new", Kind: "directory"}}
	entries, _, err := loader.LoadForDirectoryReveal(ctx, "docs", "docs/new", read)
	if err != nil || len(entries) != 1 || entries[0].RelativePath != "docs/new" {
		t.Fatalf("new directory unavailable after returning: %+v, %v", entries, err)
	}
}

// A watcher refresh must preserve a pending navigation, but an actual
// removal must never let that navigation repopulate the deleted directory.
func TestExplorerNavigationAcrossRefreshAndRemoval(t *testing.T) {
	for _, remove := range []bool{false, true} {
		loader := NewExplorerDirectoryLoader(nil)
		started, release := make(chan struct{}), make(chan struct{})
		done := make(chan error, 1)
		go func() {
			first := true
			entries, _, err := loader.LoadForNavigation(context.Background(), "parent/nested", false, func(context.Context) ([]c.DirectoryEntry, error) {
				if first {
					first = false
					close(started)
					<-release
					return []c.DirectoryEntry{{Name: "old"}}, nil
				}
				return []c.DirectoryEntry{{Name: "new"}}, nil
			})
			if err == nil && (len(entries) != 1 || entries[0].Name != "new") {
				t.Errorf("navigation returned stale listing: %v", entries)
			}
			done <- err
		}()
		<-started
		roots := ExplorerSubtrees{"parent": true}
		loader.RefreshSubtrees(roots)
		if remove {
			loader.InvalidateSubtrees(roots)
		}
		close(release)
		err := <-done
		loader.Close()
		if remove && !errors.Is(err, context.Canceled) || !remove && err != nil {
			t.Fatalf("removed=%t: navigation returned %v", remove, err)
		}
	}
}

// Cancelling Expand All must not cancel a directory read still needed by a
// manual expansion in the same Worktree.
func TestExplorerCancelledWaiterDoesNotCancelSharedRead(t *testing.T) {
	loader := NewExplorerDirectoryLoader(nil)
	defer loader.Close()
	ctx, cancel := context.WithCancel(context.Background())
	started, release := make(chan struct{}), make(chan struct{})
	cancelled := make(chan error, 1)
	go func() {
		_, _, err := loader.Load(ctx, "folder", false, func(shared context.Context) ([]c.DirectoryEntry, error) {
			close(started)
			select {
			case <-shared.Done():
				return nil, shared.Err()
			case <-release:
				return []c.DirectoryEntry{{Name: "retained"}}, nil
			}
		})
		cancelled <- err
	}()
	<-started
	cancel()
	if err := <-cancelled; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(release)
	entries, _, err := loader.Load(context.Background(), "folder", false, func(context.Context) ([]c.DirectoryEntry, error) {
		return nil, errors.New("shared read was discarded")
	})
	if err != nil || len(entries) != 1 || entries[0].Name != "retained" {
		t.Fatalf("manual expansion lost shared read: %v, %v", entries, err)
	}
}
