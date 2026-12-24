package main

import (
	"runtime"
	"slices"
	"testing"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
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
