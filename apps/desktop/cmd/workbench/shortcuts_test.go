package main

import (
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
