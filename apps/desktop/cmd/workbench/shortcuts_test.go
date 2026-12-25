package main

import (
	"runtime"
	"slices"
	"testing"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// The key that indents a line in a focused editor must edit the file, not
// leave it for another Chat, whose default key is the same.
func TestFocusedEditorKeepsItsEditingKeys(t *testing.T) {
	d := &desktop{preferences: &app.PreferenceStore{}}
	d.syncShortcutPreferences()
	code := &editor.State{Buffer: editor.NewBuffer("line")}
	window := n.NewTester(func(ctx *n.Context) {
		d.dispatchWindowShortcuts(ctx)
		if editor.View(ctx.Key("file"), code).Fill().AutoFocus().Focused() {
			d.keymap.editorFocusSeen = true
		}
	}, 400, 300)
	for _, chord := range shortcuts.Keys(d.shortcutBinding(shortcuts.ChatNext)) {
		window.Key(chord.Mods, chord.Key)
	}
	if text := code.Buffer.String(); text == "line" {
		t.Error("the editor did not indent the line")
	}
}

// A focused shell receives its own keys. If a window command or the menu took
// Control-W, deleting a word would close the Terminal and end its process.
func TestFocusedTerminalKeepsShellKeys(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("macOS commands use Command, which the shell never reads")
	}
	d := &desktop{preferences: &app.PreferenceStore{}}
	d.syncShortcutPreferences()
	var typed []n.Key
	window := n.NewTester(func(ctx *n.Context) {
		d.dispatchWindowShortcuts(ctx)
		shell := n.Box(ctx.Key("shell")).Fill().Focusable().AutoFocus().HandleInput(func(ev n.InputEvent) bool {
			if ev.Kind == n.InputKeyDown && ev.Key != n.KeyUnknown {
				typed = append(typed, ev.Key)
			}
			return true
		})
		d.keymap.terminalFocusSeen = shell.Focused()
	}, 400, 300)
	window.Frame() // The dispatch sees the focus of the previous frame.
	window.Key(n.Ctrl, n.KeyW)
	window.Key(n.Ctrl|n.Shift, n.KeyA)
	if want := []n.Key{n.KeyW, n.KeyA}; !slices.Equal(typed, want) {
		t.Errorf("the shell received %v, want %v", typed, want)
	}
	if d.menuOwnsKey(shortcuts.TabClose) || d.menuOwnsKey(shortcuts.NewChat) {
		t.Error("the menu takes a key before the shell")
	}
}

// Control-Tab leads back to the Chat used last, also when it shares its
// Worktree with the current one or its Project is collapsed. Any other choice
// would open the wrong Chat, and the next message would go there.
func TestRecentChatLeadsBackAcrossWorktrees(t *testing.T) {
	d := &desktop{preferences: &app.PreferenceStore{}, data: &app.ActivatedProjects{}, theme: &u.Theme{}}
	d.syncShortcutPreferences()
	d.sidebarChats.active = map[string]c.ChatSummary{}
	for _, project := range []string{"a", "b"} {
		d.data.Projects = append(d.data.Projects, c.ProjectWithWorktrees{Project: c.Project{ID: project},
			Worktrees: []c.Worktree{{ID: project, ProjectID: project, Availability: "available"}}})
	}
	d.collapsed = map[string]bool{"b": true}
	// The latest activity is not the latest visit.
	for thread, chat := range map[string]struct{ worktree, sortAt string }{"a1": {"a", "1"}, "a2": {"a", "2"}, "b1": {"b", "3"}} {
		tab := thread
		d.sidebarChats.active["chat:"+thread] = c.ChatSummary{Kind: "chat", ThreadID: thread, WorktreeID: chat.worktree, TabID: &tab, SortAt: chat.sortAt}
	}
	visit := func(worktree, thread string) {
		view, err := core.CreateChatView(worktree, thread, core.DefaultViewSidebarWidth)
		if err != nil {
			t.Fatal(err)
		}
		view.Tabs = []c.ViewTab{&c.ChatTab{ViewTabBase: c.ViewTabBase{ID: thread}, WorktreeID: worktree, ThreadID: thread}}
		d.data.Session = view
		d.observeChatVisit()
	}
	window := n.NewTester(func(ctx *n.Context) { d.dispatchWindowShortcuts(ctx) }, 400, 300)
	for _, step := range []struct{ worktree, thread, want string }{
		{"b", "b1", ""}, {"a", "a1", "b1"}, {"a", "a2", "a1"}, {"a", "a1", "a2"}, {"b", "b1", "a1"},
	} {
		visit(step.worktree, step.thread)
		if step.want == "" {
			continue
		}
		window.Key(n.Ctrl, n.KeyTab)
		s := &d.keymap.switcher
		if !s.open || s.entries[s.selected].ThreadID != step.want {
			t.Fatalf("from %s the switcher is open=%v at %d of %v, want %s", step.thread, s.open, s.selected, s.entries, step.want)
		}
		s.open, s.entries = false, nil
	}
}
