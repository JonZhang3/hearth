package ui

import (
	"slices"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/design"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	native "github.com/egoist/mygo/ui"
)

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

func requireOwnershipClick(t *testing.T, view *native.Tester, label string) {
	t.Helper()
	if err := view.Click(label); err != nil {
		t.Fatal(err)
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
