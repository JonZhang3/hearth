package main

import (
	"testing"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/shortcuts"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// Rebinding editor find must move the code editor's own key: the old key no
// longer opens the find bar and the new one does, while untouched commands
// keep the editor defaults.
func TestEditorFindRebindingMovesTheEditorKey(t *testing.T) {
	d := &desktop{}
	if got := d.editorShortcutBindings(); len(got) != 0 {
		t.Fatalf("default keymap changed editor bindings: %+v", got)
	}
	d.keymap.overrides = shortcuts.Overrides{shortcuts.EditorFind: {Key: n.KeyJ, Mods: shortcuts.ModCtrl | shortcuts.ModAlt}}
	var oldRemoved, newAdded bool
	for _, binding := range d.editorShortcutBindings() {
		if binding.Command == editor.NoCommand && binding.Key == n.KeyF && binding.Mods == n.Cmd {
			oldRemoved = true
		}
		if binding.Command == editor.Find && binding.Key == n.KeyJ && binding.Mods == n.Ctrl|n.Alt {
			newAdded = true
		}
		if binding.Command == editor.FindReplace {
			t.Fatal("replace changed although it was not rebound")
		}
	}
	if !oldRemoved || !newAdded {
		t.Fatalf("old removed=%v new added=%v", oldRemoved, newAdded)
	}
}
