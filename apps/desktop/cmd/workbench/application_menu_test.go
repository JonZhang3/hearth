package main

import (
	"runtime"
	"testing"

	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	n "github.com/egoist/mygo/ui"
)

// A native accelerator takes its key before the focused control. A menu that
// owned a key the code editor uses, or one that types text, would run another
// command instead of editing the file.
func TestMenuLeavesEditingKeysToTheEditor(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("only the macOS menu leaves keys to the focused control")
	}
	d := &desktop{}
	for name, binding := range map[string]shortcuts.Binding{
		"typed text":     {Key: n.KeyA, Mods: shortcuts.ModShift},
		"typed symbol":   {Key: n.KeyL, Mods: shortcuts.ModAlt},
		"word movement":  {Key: n.KeyLeft, Mods: shortcuts.ModAlt},
		"line movement":  {Key: n.KeyLeft, Mods: shortcuts.ModMeta},
		"editor outdent": {Key: n.KeyBracketLeft, Mods: shortcuts.ModMeta},
	} {
		d.keymap.overrides = shortcuts.Overrides{shortcuts.NewChat: binding}
		if d.menuOwnsKey(shortcuts.NewChat) {
			t.Errorf("the menu takes a key for %s", name)
		}
	}
	d.keymap.overrides = nil
	for _, id := range []shortcuts.CommandID{shortcuts.NewChat, shortcuts.TabClose} {
		if !d.menuOwnsKey(id) {
			t.Errorf("the menu lost the default key of %s", id)
		}
	}
}
