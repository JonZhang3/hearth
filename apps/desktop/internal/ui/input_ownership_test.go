package ui

import (
	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/design"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	native "github.com/egoist/mygo/ui"
	"slices"
	"testing"
	"time"
)

type toastTestTimer struct {
	at       time.Time
	fn       func()
	canceled bool
}

// Focusing a different Worktree must leave the current selection unchanged
// until the user explicitly activates the highlighted destination.
func TestWorktreePickerKeyboardActivatesOnlyTheFocusedDestination(t *testing.T) {
	theme := NewTheme(false, nil)
	selected := "first"
	view := native.NewTester(func(ctx *native.Context) {
		theme.Apply(ctx)
		if id := theme.PopoverOptionsList(ctx, "Worktree", selected, true, []PopoverListOption{
			{ID: "first", Label: "First"}, {ID: "second", Label: "Second"}, {ID: "third", Label: "Third"},
		}); id != "" {
			selected = id
		}
	}, 420, 480)
	view.Frame()
	view.Key(0, native.KeyDown)
	if selected != "first" {
		t.Fatal("moving focus changed the active Worktree")
	}
	view.Key(0, native.KeyEnter)
	if selected != "second" {
		t.Fatalf("keyboard activated %q instead of the focused Worktree", selected)
	}
}

func TestDevicePickerRefreshActivatesTheOriginallyHighlightedDevice(t *testing.T) {
	theme := NewTheme(false, nil)
	menu := ContextMenuState{ListMaxHeight: 320}
	first := ContextMenuAction{ID: "device-a", Label: "iPhone"}
	second := ContextMenuAction{ID: "device-b", Label: "iPhone"}
	available := ContextMenuAction{Heading: true, Label: "Available"}
	devices := []ContextMenuAction{available, first, second}
	var chosen string
	view := native.NewTester(func(ctx *native.Context) {
		theme.Apply(ctx)
		trigger := theme.Button(ctx, ButtonOptions{Label: "Select device"})
		if id := theme.ContextMenuDynamicWithFooter(ctx, &menu, trigger, func(bool) []ContextMenuAction {
			return devices
		}, func() []ContextMenuAction { return nil }); id != "" {
			chosen = id
		}
	}, 420, 480)
	if err := view.Click("Select device"); err != nil {
		t.Fatal(err)
	}
	view.Key(0, native.KeyHome)
	view.Key(0, native.KeyDown)
	devices = []ContextMenuAction{{Heading: true, Label: "Booted"}, second, available, first}
	view.Frame()
	view.Key(0, native.KeyEnter)
	if chosen != second.ID {
		t.Fatalf("refresh made Enter target %q instead of %q", chosen, second.ID)
	}
}

// Navigating a formatting group must not enable a different operation, and a
// single-choice filter must still allow clearing its selected value.
func TestToggleGroupPreservesIndependentAndControlledSelection(t *testing.T) {
	theme := NewTheme(true, nil)
	values := []string{"bold"}
	single := "one"
	requested := []string{}
	items := []ToggleGroupItem{{Value: "bold", Label: "Bold"}, {Value: "italic", Label: "Italic"}, {Value: "disabled", Label: "Unavailable", Disabled: true}}
	view := native.NewTester(func(c *native.Context) {
		theme.Apply(c)
		native.Column(c).Children(func() {
			theme.ToggleGroupMultiple(c, &values, items, ToggleGroupOptions{Label: "Formatting"})
			theme.ToggleGroupSingle(c, &single, []ToggleGroupItem{{Value: "one", Label: "Only filter"}}, ToggleGroupOptions{Label: "Filter", Controlled: true, OnValueChange: func(next []string) { requested = next }})
		})
	}, 600, 300)
	if err := view.Click("Bold"); err != nil {
		t.Fatal(err)
	}
	if len(values) != 0 {
		t.Fatal("selected formatting could not be removed")
	}
	view.Key(0, native.KeyRight)
	if len(values) != 0 {
		t.Fatal("focus navigation enabled an unrequested formatting action")
	}
	view.Key(0, native.KeySpace)
	if !slices.Equal(values, []string{"italic"}) {
		t.Fatalf("navigation activated the wrong formatting action: %v", values)
	}
	if err := view.Click("Only filter"); err != nil {
		t.Fatal(err)
	}
	if single != "one" || len(requested) != 0 {
		t.Fatal("controlled clearing request bypassed its owner")
	}
}

// A rejected thumb edit must not persist an invalid range or commit settings.
// Valid crossing edits must commit the sorted range and follow the edited value.
func TestSliderPreservesRangeConstraintsAndCommitOwnership(t *testing.T) {
	theme := NewTheme(true, nil)
	values := []float64{20, 30, 80}
	commits := 0
	view := native.NewTester(func(c *native.Context) {
		theme.Apply(c)
		theme.Slider(c, &values, SliderOptions{Label: "Limits", ThumbLabels: []string{"Lower limit", "Middle limit", "Upper limit"}, Step: 5, MinStepsBetweenThumbs: 2, OnValueCommit: func(next []float64) {
			commits++
			if !slices.Equal(next, values) {
				t.Fatal("commit did not match current range")
			}
		}})
	}, 600, 100)
	if err := view.Click("Lower limit"); err != nil {
		t.Fatal(err)
	}
	view.Key(0, native.KeyRight)
	if !slices.Equal(values, []float64{20, 30, 80}) || commits != 0 {
		t.Fatalf("invalid edit escaped range constraint: %v / %d", values, commits)
	}
	view.Key(0, native.KeyHome)
	if !slices.Equal(values, []float64{0, 30, 80}) || commits != 1 {
		t.Fatalf("valid range failed to commit: %v / %d", values, commits)
	}
	view.Key(native.Shift, native.KeyRight)
	if !slices.Equal(values, []float64{30, 50, 80}) || commits != 2 {
		t.Fatalf("crossing edit lost sorted ownership: %v / %d", values, commits)
	}
	view.Key(0, native.KeyRight)
	if !slices.Equal(values, []float64{30, 55, 80}) || commits != 3 {
		t.Fatalf("focus did not follow the edited value: %v / %d", values, commits)
	}
}

// A picker must execute only the explicitly chosen operation. Multi-selection
// cannot discard another value, controlled requests cannot bypass their owner,
// and leaving the picker must not send its navigation keys into the draft.
func TestMotionSelectPreservesSelectionAndDraftOwnership(t *testing.T) {
	theme := NewTheme(true, nil)
	values := []string{"alpha"}
	controlled := "alpha"
	requests := []string{}
	draft := "Unsent draft"
	options := []SelectOption{{Value: "alpha", Label: "Alpha"}, {Value: "blocked", Label: "Blocked", Disabled: true}, {Value: "beta", Label: "Beta"}, {Value: "gamma", Label: "Gamma"}, {Value: "chinese", Label: "中文"}}
	view := native.NewTester(func(c *native.Context) {
		theme.Apply(c)
		native.Column(c).FillWidth().Children(func() {
			theme.SelectChoiceMultiple(c, &values, options, SelectChoiceOptions{Label: "Operations"})
			theme.Input(c, &draft, FieldOptions{Label: "Draft after picker"})
			theme.SelectChoiceWithOptions(c, &controlled, options, SelectChoiceOptions{Label: "Controlled operation", Controlled: true, OnValueChange: func(next []string) { requests = next }})
		})
	}, 600, 500)
	if err := view.Click("Operations"); err != nil {
		t.Fatal(err)
	}
	view.Key(0, native.KeyDown)
	view.Key(0, native.KeyEnter)
	if !slices.Equal(values, []string{"alpha", "beta"}) {
		t.Fatalf("multi-selection lost a value or chose a disabled operation: %v", values)
	}
	// Pointer hit-testing must wait for the retained entrance to expose the row.
	view.Advance(time.Second)
	if err := view.Click("Gamma"); err != nil {
		t.Fatal(err)
	}
	view.Key(0, native.KeySpace)
	if !slices.Equal(values, []string{"alpha", "beta"}) {
		t.Fatalf("pointer activation left keyboard ownership on another operation: %v", values)
	}
	view.Key(0, native.KeyHome)
	view.Key(0, native.KeySpace)
	if !slices.Equal(values, []string{"beta"}) {
		t.Fatalf("explicit deselection changed another operation: %v", values)
	}
	view.Key(0, native.KeyHome)
	view.Key(0, native.KeyUp)
	view.Key(0, native.KeyEnter)
	if !slices.Equal(values, []string{"beta", "chinese"}) {
		t.Fatalf("wrapping chose the wrong operation: %v", values)
	}
	view.Type("Ga")
	view.Key(0, native.KeyEnter)
	if !slices.Equal(values, []string{"beta", "chinese", "gamma"}) {
		t.Fatalf("prefix search executed the wrong operation: %v", values)
	}
	view.Advance(600 * time.Millisecond)
	view.Type("中")
	view.Key(0, native.KeyEnter)
	if !slices.Equal(values, []string{"beta", "gamma"}) {
		t.Fatalf("Unicode search executed the wrong operation: %v", values)
	}
	view.Key(0, native.KeyTab)
	view.Key(0, native.KeyEnd)
	view.Type(" edited")
	if draft != "Unsent draft edited" || !slices.Equal(values, []string{"beta", "gamma"}) {
		t.Fatalf("Tab lost the draft owner: %q / %v", draft, values)
	}
	if err := view.Click("Controlled operation"); err != nil {
		t.Fatal(err)
	}
	view.Key(0, native.KeyDown)
	view.Key(0, native.KeyEnter)
	if controlled != "alpha" || !slices.Equal(requests, []string{"beta"}) {
		t.Fatalf("controlled selection bypassed owner: %q / %v", controlled, requests)
	}
}

type toastTestClock struct {
	now    time.Time
	timers []*toastTestTimer
}

func (c *toastTestClock) clock() toastClock {
	return toastClock{now: func() time.Time { return c.now }, after: func(d time.Duration, f func()) func() {
		timer := &toastTestTimer{at: c.now.Add(d), fn: f}
		c.timers = append(c.timers, timer)
		return func() { timer.canceled = true }
	}}
}
func (c *toastTestClock) advance(d time.Duration) {
	until := c.now.Add(d)
	for {
		var next *toastTestTimer
		for _, timer := range c.timers {
			if !timer.canceled && !timer.at.After(until) && (next == nil || timer.at.Before(next.at)) {
				next = timer
			}
		}
		if next == nil {
			break
		}
		next.canceled = true
		c.now = next.at
		next.fn()
	}
	c.now = until
}

// A queued or paused recovery notification must not disappear before the user
// has had its display budget. Moving its host must not grant or remove time.
func TestToastDisplayBudgetSurvivesQueuePauseAndHostTransfer(t *testing.T) {
	clock := toastTestClock{now: time.Unix(1, 0)}
	store := newToastStore(nil, clock.clock())
	defer store.Close()
	detach := store.Attach()
	duration := time.Second
	for _, id := range []string{"queued", "second", "third", "front"} {
		store.Show(ToastError, id, ToastOptions{ID: id, Duration: &duration})
	}
	clock.advance(400 * time.Millisecond)
	store.SetPaused(true)
	clock.advance(time.Hour)
	if len(store.Snapshot()) != 4 {
		t.Fatal("paused recovery notification expired")
	}
	store.SetPaused(false)
	clock.advance(200 * time.Millisecond)
	detach()
	clock.advance(time.Hour)
	if len(store.Snapshot()) != 4 {
		t.Fatal("detached notifications consumed their budgets")
	}
	newHost := store.Attach()
	defer newHost()
	clock.advance(399 * time.Millisecond)
	if len(store.Snapshot()) != 4 {
		t.Fatal("host transfer shortened a display budget")
	}
	clock.advance(time.Millisecond)
	records := store.Snapshot()
	if len(records) != 1 || records[0].ID != "queued" {
		t.Fatal("queued recovery disappeared without ever being displayed")
	}
	clock.advance(999 * time.Millisecond)
	if len(store.Snapshot()) != 1 {
		t.Fatal("queue time consumed the newly displayed recovery's budget")
	}
	clock.advance(time.Millisecond)
	if len(store.Snapshot()) != 0 {
		t.Fatal("displayed notification's lifetime was restarted")
	}
}

// A disappearing/replaced notification must not execute the old recovery action.
func TestToastActionRejectsStaleRevisionAndDismissesCurrent(t *testing.T) {
	store := NewToastStore(nil)
	defer store.Close()
	action := ""
	store.Show(ToastError, "First", ToastOptions{ID: "recovery", Action: &ToastAction{Label: "Retry", OnClick: func() { action = "old" }}})
	old := store.Snapshot()[0].Revision
	store.Show(ToastError, "Current", ToastOptions{ID: "recovery", Action: &ToastAction{Label: "Retry", OnClick: func() { action = "current" }}})
	current := store.Snapshot()[0].Revision
	if store.RunAction("recovery", old) || action != "" {
		t.Fatal("outgoing notification executed a stale recovery")
	}
	if !store.RunAction("recovery", current) || action != "current" || len(store.Snapshot()) != 0 {
		t.Fatal("current recovery did not execute and dismiss atomically")
	}
}

// A rendered recovery notification must expose a reachable action and must not
// replace the draft editor when it is dismissed.
func TestToasterRecoveryActionRemainsReachable(t *testing.T) {
	theme := NewTheme(true, nil)
	store := NewToastStore(nil)
	defer store.Close()
	state := ToasterState{}
	runs := 0
	draft := "unsent"
	store.Show(ToastError, "Recovery", ToastOptions{ID: "recover", Description: "Draft remains available", Action: &ToastAction{Label: "Retry recovery", OnClick: func() { runs++ }}})
	view := native.NewTester(func(c *native.Context) {
		theme.Apply(c)
		theme.Input(c, &draft, FieldOptions{Label: "Draft"}).AutoFocus()
		theme.Toaster(c, store, &state, ToasterOptions{})
	}, 900, 600)
	view.Advance(300 * time.Millisecond)
	if err := view.Click("Retry recovery"); err != nil {
		t.Fatal(err)
	}
	if runs != 1 {
		t.Fatalf("recovery action was unreachable (card=%+v)", state.cards["recover"])
	}
	if draft != "unsent" || len(store.Snapshot()) != 0 {
		t.Fatal("recovery dismissal changed the draft or failed to dismiss")
	}
	view.Advance(250 * time.Millisecond)
	view.Type(" recovered")
	if draft != "unsent recovered" {
		t.Fatal("dismissing the focused recovery did not return to its live draft owner")
	}
}

// Moving off a visible toast must resume its remaining lifetime, even when
// the pointer is still within the wider notification stack.
func TestToasterResumesExpiryAfterPointerLeavesCard(t *testing.T) {
	theme := NewTheme(false, nil)
	clock := toastTestClock{now: time.Unix(1, 0)}
	store := newToastStore(nil, clock.clock())
	defer store.Close()
	detach := store.Attach()
	defer detach()
	duration := time.Second
	store.Show(ToastError, "Update failed", ToastOptions{Duration: &duration})
	var state ToasterState
	view := native.NewTester(func(ctx *native.Context) {
		theme.Apply(ctx)
		native.Box(ctx).Fill()
		theme.Toaster(ctx, store, &state, ToasterOptions{CloseLabel: "Close"})
	}, 640, 380)
	view.Advance(300 * time.Millisecond)
	clock.advance(300 * time.Millisecond)
	closeButton, ok := view.Find("Close")
	if !ok {
		t.Fatal("notification has no close target")
	}
	y := closeButton.Y + closeButton.H/2
	view.Move(closeButton.X+closeButton.W/2, y)
	clock.advance(2 * time.Second)
	if len(store.Snapshot()) == 0 {
		t.Fatal("notification expired while hovered")
	}
	view.Move(140, y)
	clock.advance(699 * time.Millisecond)
	if len(store.Snapshot()) == 0 {
		t.Fatal("notification lost its remaining display time")
	}
	clock.advance(time.Millisecond)
	if len(store.Snapshot()) != 0 {
		t.Fatal("notification stayed paused after the pointer left the card")
	}
}

// A click on a departing notification must not dismiss the next one behind it.
func TestExitingToastOwnsItsCloseTarget(t *testing.T) {
	theme := NewTheme(false, nil)
	store := NewToastStore(nil)
	defer store.Close()
	var state ToasterState
	// Equal titles make both close buttons occupy the same position.
	store.Show(ToastError, "Update failed", ToastOptions{ID: "next"})
	store.Show(ToastError, "Update failed", ToastOptions{ID: "front"})
	view := native.NewTester(func(ctx *native.Context) {
		theme.Apply(ctx)
		theme.Toaster(ctx, store, &state, ToasterOptions{CloseLabel: "Close"})
	}, 640, 380)
	view.Advance(250 * time.Millisecond)
	closeButton, ok := view.Find("Close")
	if !ok {
		t.Fatal("front notification has no close target")
	}
	x, y := closeButton.X+closeButton.W/2, closeButton.Y+closeButton.H/2
	store.Dismiss("front")
	view.Frame()
	view.Advance(20 * time.Millisecond)
	view.ClickAt(x, y)
	if records := store.Snapshot(); len(records) != 1 || records[0].ID != "next" {
		t.Fatal("click on the exiting notification dismissed its successor")
	}
	view.Advance(250 * time.Millisecond)
	view.ClickAt(x, y)
	if len(store.Snapshot()) != 0 {
		t.Fatal("successor's close target did not take ownership after the exit")
	}
}

func requireOwnershipClick(t *testing.T, view *native.Tester, label string) {
	t.Helper()
	if err := view.Click(label); err != nil {
		t.Fatal(err)
	}
}

// A controlled action button must request its next value without overriding a
// configuration owner's veto; disabled/loading states must not execute work.
func TestMotionActionsRetainControlledAndBusyOwnership(t *testing.T) {
	theme := NewTheme(true, nil)
	value, requested := "first", ""
	disabled, veto := false, false
	state := ActionSwapButtonState{}
	busy := ButtonLoading
	runs := 0
	view := native.NewTester(func(c *native.Context) {
		theme.Apply(c)
		native.Column(c).Children(func() {
			theme.ActionSwapButton(c, &state, ActionSwapButtonOptions{Value: &value, Items: []ActionSwapItem{{ID: "first", Label: "First"}, {ID: "second", Label: "Second"}}, Disabled: disabled, OnClick: func() bool { return !veto }, OnValueChange: func(next string, _ ActionSwapItem) { requested = next }})
			if theme.StatefulButton(c, StatefulButtonOptions{MotionButtonOptions: MotionButtonOptions{Label: "Execute"}, State: busy, LoadingText: "Executing"}).Clicked() {
				runs++
			}
		})
	}, 600, 300)
	requireOwnershipClick(t, view, "First")
	if value != "first" || requested != "second" {
		t.Fatal("action swap bypassed controlled ownership")
	}
	requested = ""
	veto = true
	view.Frame()
	requireOwnershipClick(t, view, "First")
	if requested != "" {
		t.Fatal("prevented click still cycled configuration")
	}
	disabled = true
	veto = false
	view.Frame()
	_ = view.Click("First")
	_ = view.Click("Executing")
	if requested != "" || runs != 0 {
		t.Fatal("disabled/busy action executed work")
	}
	busy = ButtonIdle
	view.Frame()
	requireOwnershipClick(t, view, "Execute")
	if runs != 1 {
		t.Fatal("settled action did not execute exactly once")
	}
}

// Filtering, keyboard movement and a disabled action must not dispatch a stale
// command, and hovering/clicking options must preserve the search editor owner.
func TestCommandSelectionCannotDispatchFilteredOrDisabledAction(t *testing.T) {
	theme := NewTheme(true, nil)
	state := CommandState{}
	query, chosen := "", ""
	disabled := false
	view := native.NewTester(func(c *native.Context) {
		theme.Apply(c)
		result := theme.Command(c, &state, &query, []CommandItem{
			{ID: "open", Value: "Open project", Label: "Open project"},
			{ID: "clone", Value: "Clone repository", Label: "Clone repository", Disabled: disabled},
			{ID: "delete", Value: "Remove project", Label: "Remove project", Disabled: true},
		}, CommandOptions{Label: "Commands", Loop: true, Empty: "No results"})
		if result != "" {
			chosen = result
		}
	}, 500, 400)
	clone, ok := view.Find("Clone repository")
	if !ok {
		t.Fatal("missing the second command")
	}
	view.Move(clone.X+clone.W/2, clone.Y+clone.H/2)
	view.Key(0, native.KeyEnter)
	if chosen != "clone" {
		t.Fatalf("Enter dispatched %q after moving the pointer onto Clone", chosen)
	}
	view.Key(0, native.KeyUp)
	view.Key(0, native.KeyEnter)
	if chosen != "open" {
		t.Fatalf("stationary pointer overrode keyboard navigation: %q", chosen)
	}
	chosen = ""
	view.Key(0, native.KeyDown)
	view.Key(0, native.KeyEnter)
	if chosen != "clone" {
		t.Fatalf("navigation dispatched the wrong command: %q", chosen)
	}
	chosen = ""
	view.Type("Remove")
	view.Key(0, native.KeyEnter)
	if chosen != "" {
		t.Fatalf("disabled or filtered-out command ran: %q", chosen)
	}
	view.Command("selectAll")
	view.Type("Clone")
	disabled = true
	view.Frame()
	view.Key(0, native.KeyEnter)
	if chosen != "" {
		t.Fatal("an action disabled after selection still ran")
	}
	view.Command("undo")
	if query != "Remove" {
		t.Fatalf("command navigation replaced the search undo owner: %q", query)
	}
}

// Collapsing navigation or resizing the window must not replace an active
// editor's input owner, losing its draft or undo history.
func TestWorkbenchNavigationRetainsEditorDraft(t *testing.T) {
	theme := NewTheme(true, nil)
	layout := app.NewShellLayout(true, 256, func(bool, float32) {})
	var state WorkbenchState
	draft := ""
	view := native.NewTester(func(c *native.Context) {
		theme.Apply(c)
		theme.Workbench(c, &state, WorkbenchOptions{Layout: layout, Translate: i18n.Translator{Locale: "en"}}, WorkbenchSlots{
			Sidebar: func() { native.Text(c, "Navigation") },
			Main:    func(app.ShellWidths) { theme.Input(c, &draft, FieldOptions{Label: "Editor draft"}).AutoFocus() },
			Status:  func() {},
		})
	}, 1100, 780)
	view.Type("unsaved document")
	layout.Toggle()
	view.Frame()
	view.Advance(250 * time.Millisecond)
	view.SetSize(750, 600)
	layout.Toggle()
	view.Frame()
	view.Advance(250 * time.Millisecond)
	if draft != "unsaved document" {
		t.Fatal("navigation discarded the draft")
	}
	view.Command("undo")
	if draft != "" {
		t.Fatal("navigation replaced the editor undo owner")
	}
}

// Temporary mobile navigation must not overwrite the user's desktop Sidebar
// preference, and its modal must not accept edits intended for the obscured draft.
func TestResponsiveSidebarKeepsDesktopPreferenceAndDraftOwnership(t *testing.T) {
	theme := NewTheme(true, nil)
	commits := 0
	layout := app.NewShellLayout(true, 300, func(bool, float32) { commits++ })
	state := WorkbenchState{}
	draft := "unsent"
	toggle := false
	view := native.NewTester(func(c *native.Context) {
		theme.Apply(c)
		theme.Workbench(c, &state, WorkbenchOptions{Layout: layout, Translate: i18n.Translator{Locale: "en"}, ToggleRequested: toggle}, WorkbenchSlots{
			Sidebar: func() { theme.Button(c, ButtonOptions{Label: "Navigation action"}) },
			Main:    func(app.ShellWidths) { theme.Input(c, &draft, FieldOptions{Label: "Owned draft"}).AutoFocus() },
			Status:  func() {},
		})
		toggle = false
	}, 1100, 780)
	for _, width := range []int{767, 560, 639, 640} {
		view.SetSize(width, 700)
		if !layout.Open || layout.Width != 300 || commits != 0 {
			t.Fatal("viewport change overwrote desktop preference")
		}
	}
	toggle = true
	view.Frame()
	view.Advance(250 * time.Millisecond)
	if !state.mobileOpen || !layout.Open || commits != 0 {
		t.Fatal("mobile navigation changed desktop preference")
	}
	_ = view.Click("Owned draft")
	view.Type("must not leak")
	if draft != "unsent" {
		t.Fatal("mobile navigation leaked input to the obscured draft")
	}
	view.Key(0, native.KeyEscape)
	view.Advance(250 * time.Millisecond)
	view.SetSize(1100, 780)
	view.Type(" retained")
	if draft != "unsent retained" || !layout.Open || layout.Width != 300 || commits != 0 {
		t.Fatalf("desktop restoration lost its input or preference owner: %q", draft)
	}
}

// Changing appearance while editing must not discard a user's draft or undo
// history. This exercises the native input owner, not its visual token values.
func TestAppearanceChangePreservesDraftUndo(t *testing.T) {
	theme := NewTheme(false, nil)
	draft := ""
	view := native.NewTester(func(c *native.Context) {
		theme.Apply(c)
		theme.Input(c, &draft, FieldOptions{Label: "Draft"})
	}, 400, 200)
	view.Key(0, native.KeyTab)
	view.Type("未提交的草稿")
	theme = NewTheme(true, nil)
	typography := design.DefaultTypography()
	typography.UISize = 16
	typography.UIFamilies = []string{"Menlo", "PingFang SC"}
	theme.SetTypography(typography)
	view.Frame()
	if draft != "未提交的草稿" {
		t.Fatalf("appearance changed draft: %q", draft)
	}
	view.Command("undo")
	if draft != "" {
		t.Fatalf("undo history lost across appearance change: %q", draft)
	}
}

// A rail requests selection and closure; it must never bypass a worktree's
// controlled selection or unsaved-document close decision.
func TestMorphingTabsPreservesWorktreeOwnership(t *testing.T) {
	items := []MorphingTab{{ID: "chat"}, {ID: "file"}, {ID: "fixed", Fixed: true, Unclosable: true}, {ID: "disabled", Disabled: true}}
	s := NewMorphingTabsState(items, nil)
	selected := "chat"
	var requested, closed string
	s.Sync(items, &selected, MorphingTabsCallbacks{OnValueChange: func(id string) { requested = id }, OnClose: func(id string) { closed = id }})
	s.Click("file")
	if requested != "file" || s.ActiveID() != "chat" {
		t.Fatal("rail overwrote controlled selection")
	}
	s.Close("file")
	if closed != "file" || !slices.Equal(s.Order(), []string{"chat", "file", "fixed", "disabled"}) {
		t.Fatal("rail removed a document before its owner accepted closure")
	}
	s.Close("fixed")
	if closed != "file" {
		t.Fatal("fixed navigation item requested document closure")
	}
	requested = ""
	s.Click("disabled")
	if requested != "" {
		t.Fatal("disabled tab requested activation")
	}
	selected = "file"
	s.Sync(items, &selected, MorphingTabsCallbacks{})
	if s.ActiveID() != "file" {
		t.Fatal("parent selection was not applied")
	}
	s.Sync(items, nil, MorphingTabsCallbacks{})
	if s.ActiveID() != "chat" {
		t.Fatal("controlled value destroyed the uncontrolled selection")
	}
}

// Reordering must not cross fixed navigation or select an unrelated document.
// Concurrent removal cancels captured order, so a late animation cannot restore
// a closed document or commit a different gesture using the same mouse pointer.
func TestMorphingTabsReorderPreservesDocumentOwnership(t *testing.T) {
	items := []MorphingTab{{ID: "fixed", Fixed: true}, {ID: "a"}, {ID: "b"}, {ID: "barrier", Fixed: true}, {ID: "c"}}
	initial := "a"
	s := NewMorphingTabsState(items, &initial)
	commits := 0
	var phases []string
	callbacks := MorphingTabsCallbacks{OnOrderChange: func(ids []string, id string) { commits++ }, OnDrag: func(e MorphingTabDragEvent) bool { phases = append(phases, e.Phase); return false }}
	s.Sync(items, nil, callbacks)
	s.Arrow("a", -1, true)
	if commits != 0 {
		t.Fatal("keyboard reorder crossed fixed navigation")
	}
	s.Arrow("a", 1, true)
	if commits != 1 || !slices.Equal(s.Order(), []string{"fixed", "b", "a", "barrier", "c"}) || s.ActiveID() != "a" {
		t.Fatal("keyboard reorder lost document identity")
	}
	s.Sync(items, nil, callbacks)
	if s.Order()[1] != "b" {
		t.Fatal("equivalent parent render erased local ordering")
	}
	slots := []MorphingTabSlot{{0, 176}, {180, 80}, {264, 176}, {444, 96}, {544, 60}}
	begin := func(id string) {
		t.Helper()
		if !s.BeginDrag(id, 1, 200, 0, native.Rect{H: 36}, slots) {
			t.Fatal("drag refused")
		}
	}
	begin("b")
	s.MoveDrag(1, 1500, 0)
	d, _ := s.DragSnapshot()
	s.FinishDrag(1, false)
	s.CompleteDrag(d.Generation)
	if !slices.Equal(s.Order(), []string{"fixed", "a", "b", "barrier", "c"}) {
		t.Fatal("pointer reorder crossed fixed navigation")
	}
	s.Click("b")
	if commits != 2 || s.ActiveID() != "a" {
		t.Fatal("reorder activated the dragged background document")
	}
	begin("b")
	s.MoveDrag(1, 0, 0)
	stale, _ := s.DragSnapshot()
	s.FinishDrag(1, false)
	// Removing a different document still invalidates the captured ordering.
	items = items[:4]
	s.Sync(items, nil, callbacks)
	s.CompleteDrag(stale.Generation)
	if commits != 2 || slices.Contains(s.Order(), "c") {
		t.Fatal("late completion restored a removed document")
	}
	slots = slots[:4]
	begin("a")
	s.MoveDrag(1, 600, 0)
	fresh, _ := s.DragSnapshot()
	s.FinishDrag(1, false)
	s.CompleteDrag(stale.Generation)
	if commits != 2 {
		t.Fatal("stale animation committed another gesture")
	}
	s.CompleteDrag(fresh.Generation)
	if commits != 3 {
		t.Fatal("current gesture did not commit")
	}
	if !slices.Contains(phases, "cancel") {
		t.Fatal("external coordinator never received cancellation")
	}
}

// A cross-region transfer belongs to the external coordinator. The source must
// not also persist a local reorder, and incoming slots are not real documents.
func TestMorphingTabsExternalTransferOwnership(t *testing.T) {
	items := []MorphingTab{{ID: "a"}, {ID: "b"}}
	s := NewMorphingTabsState(items, nil)
	commits := 0
	s.Sync(items, nil, MorphingTabsCallbacks{OnOrderChange: func([]string, string) { commits++ }, OnDrag: func(e MorphingTabDragEvent) bool { return e.Phase != "start" }})
	s.BeginDrag("a", 1, 0, 0, native.Rect{}, []MorphingTabSlot{{0, 176}, {180, 176}})
	s.MoveDrag(1, 300, 50)
	d, _ := s.DragSnapshot()
	s.FinishDrag(1, false)
	s.CompleteDrag(d.Generation)
	if commits != 0 || !slices.Equal(s.Order(), []string{"a", "b"}) {
		t.Fatal("external transfer also committed a local move")
	}
	in := &MorphingTabsInsertion{SessionID: "transfer", ID: "incoming", Index: 1}
	if s.ActiveInsertion(in) == nil || slices.Contains(s.Order(), "incoming") {
		t.Fatal("insertion placeholder became a document")
	}
	items = append(items, MorphingTab{ID: "incoming"})
	s.Sync(items, nil, MorphingTabsCallbacks{})
	if s.ActiveInsertion(in) != nil {
		t.Fatal("real transferred document left a duplicate reserved slot")
	}
}

// A reorder follows the pointer across the rail, not across the window: when
// the rail slides under a held tab, as beside an animating sidebar, the drop
// must not land in a slot the pointer never reached.
func TestMorphingTabsReorderFollowsMovingRail(t *testing.T) {
	items := []MorphingTab{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	s := NewMorphingTabsState(items, nil)
	var order []string
	s.Sync(items, nil, MorphingTabsCallbacks{OnOrderChange: func(ids []string, _ string) { order = ids }})
	s.BeginDrag("a", 1, 10, 0, native.Rect{W: 176, H: 36}, []MorphingTabSlot{{0, 176}, {180, 176}, {360, 176}})
	s.TrackRail(0)
	// The rail and the pointer both move 200 to the right: no move along the rail.
	s.TrackRail(200)
	s.MoveDrag(1, 210, 0)
	if d, _ := s.DragSnapshot(); d.TargetLeft != 0 {
		t.Fatalf("rail movement reordered the held tab to slot %v", d.TargetLeft)
	}
	// Now the pointer moves 190 along the rail: one slot to the right.
	s.MoveDrag(1, 400, 0)
	d, _ := s.DragSnapshot()
	s.FinishDrag(1, false)
	s.CompleteDrag(d.Generation)
	if !slices.Equal(order, []string{"b", "a", "c"}) {
		t.Fatalf("drop ignored the pointer's movement along the rail: %v", order)
	}
}

// Real tab input must preserve the worktree's selected document and close
// veto. A pointer reorder may move a background tab but must not activate it.
func TestMorphingTabsNativeInputOwnership(t *testing.T) {
	theme := NewTheme(false, nil)
	var rail MorphingTabsView
	selected, requested, closed := "a", "", ""
	order := []string{"a", "b", "c"}
	labels := map[string]string{"a": "a.go", "b": "b.go", "c": "a-much-longer-file-name.go"}
	commits := 0
	view := native.NewTester(func(c *native.Context) {
		theme.Apply(c)
		items := make([]MorphingTabsItem, len(order))
		for i, id := range order {
			items[i] = MorphingTabsItem{MorphingTab: MorphingTab{ID: id, Label: labels[id]}, Content: func(c *native.Context) { native.Text(c, "Content "+id) }}
		}
		theme.MorphingTabs(c, &rail, MorphingTabsOptions{Items: items, Value: &selected, Callbacks: MorphingTabsCallbacks{
			OnValueChange: func(id string) { requested = id }, OnClose: func(id string) { closed = id }, OnOrderChange: func(ids []string, id string) { order = ids; commits++ },
		}})
	}, 700, 300)
	view.Frame()
	if err := view.Click("Close a.go"); err == nil || closed != "" {
		t.Fatal("the unrevealed close button can close the active tab")
	}
	r, ok := view.Find(labels["b"])
	if !ok {
		t.Fatal("missing background tab")
	}
	view.Press(r.X+10, r.Y+r.H/2)
	view.Release(r.X+10, r.Y+r.H/2)
	if requested != "b" || rail.State.ActiveID() != "a" {
		t.Fatal("pointer changed controlled selection before worktree acceptance")
	}
	view.Key(0, native.KeyRight)
	if requested != "c" || rail.State.ActiveID() != "a" {
		t.Fatal("keyboard navigation bypassed controlled selection")
	}
	view.Advance(200 * time.Millisecond)
	if err := view.Click("Close b.go"); err != nil {
		t.Fatal(err)
	}
	if closed != "b" || rail.State.ActiveID() != "a" || len(order) != 3 {
		t.Fatal("close action bypassed worktree ownership")
	}
	r, _ = view.Find(labels["b"])
	neighbor, ok := view.Find(labels["c"])
	if !ok {
		t.Fatal("missing neighboring tab")
	}
	// Drop within the wide tab, well past the midpoint of the two drop positions.
	drop := neighbor.X + neighbor.W*.75
	view.Press(r.X+10, r.Y+r.H/2)
	view.Move(drop, r.Y+r.H/2)
	view.Release(drop, r.Y+r.H/2)
	for range 90 {
		view.Advance(16 * time.Millisecond)
	}
	if commits != 1 || !slices.Equal(order, []string{"a", "c", "b"}) || rail.State.ActiveID() != "a" {
		t.Fatalf("native drag changed wrong owner: order=%v commits=%d active=%q", order, commits, rail.State.ActiveID())
	}
	// A real pointer reports many small moves while the dragged tab follows it.
	// The drop must land where the pointer went, not where a lagging tab did.
	r, _ = view.Find(labels["a"])
	view.Press(r.X+10, r.Y+r.H/2)
	for step := float32(1); step <= 38; step++ {
		view.Move(r.X+10+step*8, r.Y+r.H/2)
		view.Advance(16 * time.Millisecond)
	}
	view.Release(r.X+10+38*8, r.Y+r.H/2)
	for range 90 {
		view.Advance(16 * time.Millisecond)
	}
	if commits != 2 || !slices.Equal(order, []string{"c", "b", "a"}) {
		t.Fatalf("stepwise drag dropped the tab where the pointer did not go: order=%v commits=%d", order, commits)
	}
	r, _ = view.Find(labels["b"])
	view.Press(r.X+10, r.Y+r.H/2)
	view.Move(r.X-200, r.Y+r.H/2)
	view.CancelPress()
	view.Advance(300 * time.Millisecond)
	if commits != 2 || !slices.Equal(order, []string{"c", "b", "a"}) {
		t.Fatal("system-canceled pointer gesture persisted a reorder")
	}
}

// Hovering a compressed tab must not let the close control take a selection
// click, and an explicit close must still target that tab.
func TestMorphingTabsCompressedSelectionDoesNotCloseDocument(t *testing.T) {
	theme := NewTheme(false, nil)
	var rail MorphingTabsView
	selected, requested, closed := "a", "", ""
	const shortLabel = "b.go"
	items := []MorphingTabsItem{{MorphingTab: MorphingTab{ID: "b", Label: shortLabel}}}
	for id := 'a'; id <= 'h'; id++ {
		if id != 'b' {
			items = append(items, MorphingTabsItem{MorphingTab: MorphingTab{ID: string(id), Label: "a-very-long-document-name-" + string(id) + ".go"}})
		}
	}
	view := native.NewTester(func(c *native.Context) {
		theme.Apply(c)
		theme.MorphingTabs(c, &rail, MorphingTabsOptions{Items: items, Value: &selected, Callbacks: MorphingTabsCallbacks{
			OnValueChange: func(id string) { requested = id }, OnClose: func(id string) { closed = id },
		}})
	}, 286, 220)
	view.Frame()
	tab, ok := view.AccessByRole(native.RoleTab, shortLabel)
	if !ok {
		t.Fatal("missing compressed tab")
	}
	view.Move(tab.Bounds.X+tab.Bounds.W/2, tab.Bounds.Y+tab.Bounds.H/2)
	if err := view.Click(shortLabel); err != nil || requested != "b" || closed != "" {
		t.Fatalf("clicking the hovered tab must select it without closing it: selected %q, closed %q, %v", requested, closed, err)
	}
	requested = ""
	view.Advance(200 * time.Millisecond)
	if err := view.Click("Close " + shortLabel); err != nil || closed != "b" || requested != "" {
		t.Fatalf("clicking close must affect only that document: selected %q, closed %q, %v", requested, closed, err)
	}
}

// Worktree-owned mounted content must retain its native editing model and
// undo history while the active tab's transient content enters, exits, or is
// withdrawn by the worktree during shutdown.
func TestMorphingTabsRetainsPanelOverlayDraft(t *testing.T) {
	theme := NewTheme(false, nil)
	var rail MorphingTabsView
	selected, draft := "a", ""
	panelAvailable := true
	view := native.NewTester(func(c *native.Context) {
		theme.Apply(c)
		var panelB func(*native.Context)
		if panelAvailable {
			panelB = func(c *native.Context) { native.Text(c, "Panel content B") }
		}
		theme.MorphingTabs(c, &rail, MorphingTabsOptions{Value: &selected, Items: []MorphingTabsItem{
			{MorphingTab: MorphingTab{ID: "a", Label: "Document a"}, Content: func(c *native.Context) { native.Text(c, "A") }},
			{MorphingTab: MorphingTab{ID: "b", Label: "Document b"}, Content: panelB},
		}, Callbacks: MorphingTabsCallbacks{OnValueChange: func(id string) { selected = id }}, PanelOverlay: func(c *native.Context) {
			native.Box(c).Absolute().Left(20).Right(20).Bottom(20).ZIndex(2).Children(func() { theme.Input(c, &draft, FieldOptions{Label: "Persistent draft"}) })
		}})
	}, 600, 300)
	view.Frame()
	if err := view.Click("Persistent draft"); err != nil {
		t.Fatal(err)
	}
	view.Type("unsaved work")
	if err := view.Click("Document b"); err != nil {
		t.Fatal(err)
	}
	view.Advance(300 * time.Millisecond)
	if selected != "b" || draft != "unsaved work" {
		t.Fatal("tab switch changed the persistent draft")
	}
	panelAvailable = false
	view.Frame()
	if _, present := view.Find("Panel content B"); present || draft != "unsaved work" {
		t.Fatal("withdrawing active panel content affected persistent work")
	}
	panelAvailable = true
	// The owner changed the content; render that update before advancing its transition.
	view.Frame()
	view.Advance(300 * time.Millisecond)
	if _, present := view.Find("Panel content B"); !present {
		t.Fatal("restoring active panel content after a canceled transition failed")
	}
	if err := view.Click("Persistent draft"); err != nil {
		t.Fatal(err)
	}
	view.Command("undo")
	if draft != "" {
		t.Fatal("tab transition recreated the persistent input and lost undo")
	}
}

// A visible field label must activate only its associated setting; a disabled
// control remains immutable even when the label is the pointer target.
func TestFieldLabelPreservesControlOwnership(t *testing.T) {
	theme := NewTheme(false, nil)
	enabled, locked := false, false
	view := native.NewTester(func(c *native.Context) {
		theme.Apply(c)
		theme.FieldGroup(c).Padding(20).Children(func() {
			theme.Field(c, FieldLayoutOptions{Horizontal: true}).Children(func() {
				enableLabel := theme.FieldLabel(c, "Allow edits", LabelOptions{})
				theme.Switch(c, &enabled, SwitchOptions{}).LabelledBy(enableLabel)
			})
			theme.Field(c, FieldLayoutOptions{Horizontal: true}).Children(func() {
				lockedLabel := theme.FieldLabel(c, "Locked setting", LabelOptions{Disabled: true})
				theme.Switch(c, &locked, SwitchOptions{Disabled: true}).LabelledBy(lockedLabel)
			})
		})
	}, 400, 200)
	clickLabel := func(name string) {
		r, ok := view.Find(name)
		if !ok {
			t.Fatalf("missing label %q", name)
		}
		view.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	}
	clickLabel("Allow edits")
	if !enabled || locked {
		t.Fatal("label failed to activate only its bound control")
	}
	clickLabel("Locked setting")
	if locked {
		t.Fatal("disabled setting changed through its visible label")
	}
}

// A modal must isolate background actions through dismissal and honor a caller's
// dirty/busy veto without clearing the draft owned by that caller.
func TestDialogPreservesModalActionOwnership(t *testing.T) {
	theme := NewTheme(false, nil)
	var dialog DialogState
	open, prevent := false, true
	draft := ""
	backgroundActions := 0
	view := native.NewTester(func(c *native.Context) {
		theme.Apply(c)
		native.Column(c).Children(func() {
			theme.DialogTrigger(c, &open, ButtonOptions{Label: "Edit draft"})
			if theme.Button(c, ButtonOptions{Label: "Background action"}).Clicked() {
				backgroundActions++
			}
		})
		theme.DialogContent(c, &dialog, &open, DialogOptions{Title: "Edit", AllowDismiss: func(DialogDismissReason) bool { return !prevent }}, func(panel native.Element) {
			theme.Input(c, &draft, FieldOptions{Label: "Dialog draft"})
		})
	}, 500, 400)
	if err := view.Click("Edit draft"); err != nil {
		t.Fatal(err)
	}
	view.Advance(200 * time.Millisecond)
	view.Type("unsaved draft")
	view.Key(0, native.KeyEscape)
	if !open || draft != "unsaved draft" {
		t.Fatal("dismissal bypassed the caller veto or lost its draft")
	}
	// The background action occupies the top-left, outside the centered dialog.
	r, ok := view.Find("Background action")
	if !ok {
		t.Fatal("missing background action")
	}
	view.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	if backgroundActions != 0 || !open {
		t.Fatal("modal allowed a background action or ignored outside-click veto")
	}
	prevent = false
	view.Key(0, native.KeyEscape)
	view.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	if backgroundActions != 0 {
		t.Fatal("dismissal click reached the background before modal exit")
	}
	view.Advance(200 * time.Millisecond)
	if open || draft != "unsaved draft" {
		t.Fatal("closing changed the caller's draft")
	}
	if err := view.Click("Background action"); err != nil {
		t.Fatal(err)
	}
	if backgroundActions != 1 {
		t.Fatal("background action did not recover after modal exit")
	}
}

// Dismissing a nested decision must not dismiss its owning edit session or
// execute the parent's action. Each layer retains its caller-owned draft.
func TestNestedDialogPreservesEditOwnership(t *testing.T) {
	theme := NewTheme(false, nil)
	var parent, child DialogState
	parentOpen, childOpen := true, false
	parentDraft, childDraft := "parent draft", "child draft"
	parentActions := 0
	view := native.NewTester(func(c *native.Context) {
		theme.Apply(c)
		theme.DialogSurface(c, &parent, &parentOpen, DialogOptions{Title: "Parent"}, nil, func(panel native.Element) {
			panel.Width(380).Height(240)
			theme.Input(c, &parentDraft, FieldOptions{Label: "Parent draft"})
			theme.DialogTrigger(c, &childOpen, ButtonOptions{Label: "Open decision"})
			if theme.Button(c, ButtonOptions{Label: "Parent action"}).Clicked() {
				parentActions++
			}
			theme.DialogSurface(c, &child, &childOpen, DialogOptions{Title: "Child"}, nil, func(panel native.Element) {
				panel.Width(200).Height(100)
				theme.Input(c, &childDraft, FieldOptions{Label: "Child draft"})
			})
		})
	}, 500, 400)
	if err := view.Click("Open decision"); err != nil {
		t.Fatal(err)
	}
	view.Type(" updated")
	parentAction, ok := view.Find("Parent action")
	if !ok {
		t.Fatal("missing parent action")
	}
	view.ClickAt(parentAction.X+2, parentAction.Y+parentAction.H/2)
	view.Frame()
	if !parentOpen || childOpen || parentActions != 0 {
		t.Fatal("outside dismissal executed an action in the parent dialog")
	}
	if err := view.Click("Open decision"); err != nil {
		t.Fatal(err)
	}
	view.Key(0, native.KeyEscape)
	view.Frame()
	if !parentOpen || childOpen || parentDraft != "parent draft" || childDraft == "child draft" || parentActions != 0 {
		t.Fatalf("nested dismissal changed the wrong owner: parent=%v child=%v drafts=%q/%q actions=%d", parentOpen, childOpen, parentDraft, childDraft, parentActions)
	}
	if err := view.Click("Parent action"); err != nil {
		t.Fatal(err)
	}
	if parentActions != 1 {
		t.Fatal("parent action did not recover after nested dismissal")
	}
	view.Key(0, native.KeyEscape)
	view.Frame()
	if parentOpen || parentDraft != "parent draft" {
		t.Fatal("parent dismissal failed or lost its draft")
	}
}

// A Chat Tab switch must not submit another Chat's draft or let the outgoing
// editor retain keyboard authority while its exit animation is still visible.
func TestMorphingTabsChatDraftSubmissionOwnership(t *testing.T) {
	theme := NewTheme(false, nil)
	var rail MorphingTabsView
	selected := "a"
	drafts := map[string]*string{"a": new(string), "b": new(string)}
	sent := map[string][]string{}
	view := native.NewTester(func(c *native.Context) {
		theme.Apply(c)
		items := []MorphingTabsItem{}
		for _, id := range []string{"a", "b"} {
			items = append(items, MorphingTabsItem{MorphingTab: MorphingTab{ID: id, Label: "Chat " + id}, Content: func(c *native.Context) {
				native.Column(c).Fill().Children(func() {
					theme.Textarea(c, drafts[id], FieldOptions{Label: "Draft " + id}).OnTextKey(func(key native.TextKey) bool {
						if key.Key != native.KeyEnter || key.Mods != 0 {
							return false
						}
						sent[id] = append(sent[id], key.Text())
						key.SetText("")
						return true
					})
				})
			}})
		}
		theme.MorphingTabs(c, &rail, MorphingTabsOptions{Items: items, Value: &selected, Callbacks: MorphingTabsCallbacks{OnValueChange: func(id string) { selected = id }}})
	}, 700, 350)
	view.Frame()
	if err := view.Click("Draft a"); err != nil {
		t.Fatal(err)
	}
	view.Type("draft for a")
	if err := view.Click("Chat b"); err != nil {
		t.Fatal(err)
	}
	view.Advance(300 * time.Millisecond)
	if err := view.Click("Draft b"); err != nil {
		t.Fatal(err)
	}
	view.Type("draft for b")
	view.Key(native.Shift, native.KeyEnter)
	view.Type("second line")
	if len(sent["a"]) != 0 || len(sent["b"]) != 0 || *drafts["a"] != "draft for a" {
		t.Fatal("switch or newline sent another Chat's draft")
	}
	view.Key(0, native.KeyEnter)
	if !slices.Equal(sent["b"], []string{"draft for b\nsecond line"}) || len(sent["a"]) != 0 || *drafts["a"] != "draft for a" {
		t.Fatal("Enter sent the wrong Chat or lost the unsent draft", sent)
	}
}

// Toggling the header while its Chat stays selected must keep the draft
// editor mounted and leave keyboard input with the same draft.
func TestMorphingTabsSingleTitlePreservesChatInput(t *testing.T) {
	theme := NewTheme(false, nil)
	var rail MorphingTabsView
	selected, draft := "chat", ""
	withFile, unmounted := false, false
	view := native.NewTester(func(ctx *native.Context) {
		theme.Apply(ctx)
		items := []MorphingTabsItem{{
			MorphingTab: MorphingTab{ID: "chat", Label: "Conversation", Fixed: true},
			Content: func(ctx *native.Context) {
				theme.Input(ctx, &draft, FieldOptions{Label: "Draft"}).OnUnmount(func() { unmounted = true })
			},
		}}
		if withFile {
			items = append(items, MorphingTabsItem{MorphingTab: MorphingTab{ID: "file", Label: "File"}})
		}
		theme.MorphingTabs(ctx, &rail, MorphingTabsOptions{Items: items, Value: &selected, SingleTitleID: "chat"})
	}, 560, 380)
	if err := view.Click("Draft"); err != nil {
		t.Fatal(err)
	}
	view.Type("unsent")
	for range 3 {
		withFile = !withFile
		view.Frame()
		view.Advance(32 * time.Millisecond)
	}
	view.SetPreferences(native.Preferences{ReduceMotion: true})
	withFile = false
	view.Frame()
	view.Type(" draft")
	if unmounted || !view.Focused("Draft") || draft != "unsent draft" {
		t.Fatal("switching the header interrupted or replaced the Chat draft", draft)
	}
}

// The first send opens a tab for the same Chat. It must not interrupt input
// for a follow-up draft or render another welcome page behind that Chat.
func TestMorphingTabsPromotionPreservesChatInput(t *testing.T) {
	theme := NewTheme(false, nil)
	var rail MorphingTabsView
	var selected *string
	var items []MorphingTabsItem
	draft := ""
	drawChat := func(c *native.Context) {
		theme.Input(c.Key("composer"), &draft, FieldOptions{Label: "Composer"})
	}
	view := native.NewTester(func(c *native.Context) {
		theme.Apply(c)
		theme.MorphingTabs(c, &rail, MorphingTabsOptions{
			Items: items, Value: selected, EmptyContentIdentity: "thread",
			EmptyContent: func(c *native.Context) {
				if selected != nil {
					native.Text(c, "New welcome page")
					return
				}
				drawChat(c)
			},
		})
	}, 700, 350)
	if err := view.Click("Composer"); err != nil {
		t.Fatal(err)
	}
	view.Type("Follow-up draft")
	tabID := "chat-tab"
	selected = &tabID
	items = []MorphingTabsItem{{
		MorphingTab: MorphingTab{ID: tabID, Label: "Chat"},
		Content:     drawChat, ContentIdentity: "thread", KeepPreviousPanel: true,
	}}
	view.Frame()
	if !view.Focused("Composer") || view.HasText("New welcome page") || draft != "Follow-up draft" {
		t.Fatalf("promotion interrupted the follow-up draft: %q, %v", draft, view.Texts())
	}
	view.Command("undo")
	if draft != "" {
		t.Fatalf("promotion lost the Composer's undo history: %q", draft)
	}
}

// A dismissed model menu cannot keep modal input ownership and prevent editing
// the next unsent draft while its visual exit is still present.
func TestDismissedPopoverReleasesDraftInputOwnership(t *testing.T) {
	theme := NewTheme(true, nil)
	var state MorphPopoverState
	var effort SegmentedSliderState
	var fast FastModeState
	boost := false
	open := false
	draft := ""
	view := native.NewTester(func(ctx *native.Context) {
		theme.Apply(ctx)
		native.Column(ctx).Fill().Children(func() {
			theme.Input(ctx, &draft, FieldOptions{Label: "Next draft"})
			anchor := theme.Button(ctx, ButtonOptions{Label: "Models"})
			if anchor.Clicked() {
				open = true
			}
			theme.MorphPopover(ctx, &state, anchor, &open, 240, "Model choice", func() {
				native.Column(ctx).FillWidth().Children(func() {
					if theme.FastModeToggle(ctx, &fast, boost, "Fast mode", "Fast", "Fast").Clicked() {
						boost = !boost
					}
					theme.SegmentedSlider(ctx, &effort, []SegmentedSliderStep{{Value: "low", Label: "Low"}, {Value: "high", Label: "High"}}, "low", "Reasoning effort", false, boost, "none", "")
					if theme.Button(ctx, ButtonOptions{Label: "Choose model"}).Clicked() {
						open = false
					}
				})
			}, MorphPopoverOptions{Radius: 16, CollisionPadding: 12, TrapFocus: true})
		})
	}, 500, 400)
	requireOwnershipClick(t, view, "Models")
	view.Advance(400 * time.Millisecond)
	requireOwnershipClick(t, view, "Choose model")
	view.Frame()
	requireOwnershipClick(t, view, "Next draft")
	view.Type("preserved after model selection")
	view.Advance(400 * time.Millisecond)
	if draft != "preserved after model selection" {
		t.Fatal("dismissed menu retained input authority over the next draft", draft)
	}
	view.Command("undo")
	if draft != "" {
		t.Fatal("menu exit replaced the next draft's undo owner")
	}
}

// A confirmation's initial Enter must never remove a project, and a busy
// mutation cannot be dismissed before its owner reports success or failure.
func TestAlertConfirmationCannotDefaultToDestructiveAction(t *testing.T) {
	theme := NewTheme(true, nil)
	var state DialogState
	open, busy := false, false
	view := native.NewTester(func(ctx *native.Context) {
		theme.Apply(ctx)
		theme.AlertDialogTrigger(ctx, &open, ButtonOptions{Label: "Remove project"})
		options := AlertDialogOptions{Title: "Confirm removal", AllowDismiss: func(DialogDismissReason) bool { return !busy }}
		theme.AlertDialogContent(ctx, &state, &open, options, func(native.Element) {
			theme.AlertDialogHeader(ctx, options, nil, func() {
				theme.AlertDialogTitle(ctx, "Confirm removal")
				theme.AlertDialogDescription(ctx, "Keep files on disk")
			})
			theme.AlertDialogFooter(ctx, options).Children(func() {
				theme.AlertDialogCancel(ctx, &open, options, ButtonOptions{Label: "Cancel removal", Disabled: busy})
				if theme.AlertDialogAction(ctx, &open, options, ButtonOptions{Label: "Proceed removal", Variant: ButtonDestructive, Disabled: busy}, true).Clicked() {
					busy = true
				}
			})
		})
	}, 700, 500)
	requireOwnershipClick(t, view, "Remove project")
	view.Advance(150 * time.Millisecond)
	view.Key(0, native.KeyEnter)
	view.Advance(150 * time.Millisecond)
	if open || busy {
		t.Fatal("initial Enter accepted a destructive action")
	}
	requireOwnershipClick(t, view, "Remove project")
	view.Advance(150 * time.Millisecond)
	requireOwnershipClick(t, view, "Proceed removal")
	view.Key(0, native.KeyEscape)
	if !open || !busy {
		t.Fatal("pending removal lost its modal owner")
	}
	// The owning mutation fails; its project remains and cancellation becomes available.
	busy = false
	view.Frame()
	requireOwnershipClick(t, view, "Cancel removal")
	view.Advance(150 * time.Millisecond)
	if open {
		t.Fatal("failed removal could not be canceled")
	}
}

// Clicking an addon focuses the existing input rather than replacing its draft
// or undo history; a button inside that addon keeps its own action ownership.
func TestInputGroupAddonRetainsDraftAndUndoOwner(t *testing.T) {
	theme := NewTheme(false, nil)
	draft := ""
	marked := false
	view := native.NewTester(func(ctx *native.Context) {
		theme.Apply(ctx)
		theme.InputGroup(ctx, InputGroupOptions{Label: "Draft group"}, func(group *InputGroupContent) {
			group.Addon(InlineStart, func() { native.Text(ctx, "Path") }).Label("Path addon")
			group.Input(&draft, FieldOptions{Label: "Draft"})
			group.Addon(InlineEnd, func() {
				if theme.InputGroupButton(ctx, ButtonOptions{Label: "Mark draft"}).Clicked() {
					marked = !marked
				}
			})
		})
	}, 500, 150)
	requireOwnershipClick(t, view, "Draft")
	view.Type("keep draft")
	requireOwnershipClick(t, view, "Path addon")
	view.Type(" suffix")
	if draft != "keep draft suffix" {
		t.Fatal("addon did not retain the existing text owner", draft)
	}
	requireOwnershipClick(t, view, "Mark draft")
	if !marked || draft != "keep draft suffix" {
		t.Fatal("addon button action was lost or changed draft")
	}
	requireOwnershipClick(t, view, "Path addon")
	view.Command("undo")
	if draft != "keep draft" {
		t.Fatal("addon replaced the draft undo owner", draft)
	}
}
