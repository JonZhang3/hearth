package shortcuts

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

var platforms = []Platform{Darwin, Windows, Linux}

// A user's keymap survives a restart: every binding Settings accepts reads
// back from the text keybindings.json holds.
func TestOverridesSurviveTheKeybindingsFile(t *testing.T) {
	t.Parallel()
	for _, p := range platforms {
		check := func(id CommandID, b Binding) {
			t.Helper()
			text := FormatStored(Store(Overrides{id: b})[string(id)][0], p)
			stored, ok := ParseStored(text)
			if got := Load(map[string][]StoredBinding{string(id): {stored}})[id]; !ok || got != b {
				t.Errorf("%s: %s saved as %q reads back as %+v, want %+v", p, id, text, got, b)
			}
		}
		for _, id := range []CommandID{TabIndex, ChatIndex} {
			check(id, Binding{Key: KeyDigit, Mods: ModCtrl | ModAlt})
		}
		for _, info := range keyTable {
			if Recordable(info.key) {
				check(QuickOpen, Binding{Key: info.key, Mods: ModCtrl | ModShift})
			}
		}
	}
	// A hand-written file may name the key without Shift.
	if stored, ok := ParseStored("ctrl+="); !ok || Load(map[string][]StoredBinding{"x": {stored}})["x"].Key != ui.KeyEqual {
		t.Error("ctrl+= is not the = key")
	}
}

// One key never runs two commands: the defaults of overlapping scopes differ,
// and an override that takes a key in use, or one macOS keeps, is dropped.
func TestNoKeyRunsTwoCommands(t *testing.T) {
	t.Parallel()
	for _, p := range platforms {
		for _, command := range commands {
			if b := Default(command.ID, p); len(Conflicts(command.ID, b, p, nil)) > 0 || Reserved(b, p) {
				t.Errorf("%s: the default of %s is taken", p, command.ID)
			}
		}
		// A page zooms with the keys of the interface, so one side must let go:
		// the interface while a browser has the focus, unless its key is its own.
		for _, zoom := range []CommandID{InterfaceZoomIn, InterfaceZoomOut, InterfaceZoomReset} {
			if own := (Overrides{zoom: {Key: ui.KeyF8, Mods: ModCtrl}}); !YieldsToBrowser(zoom, p, nil) || YieldsToBrowser(zoom, p, own) {
				t.Errorf("%s: %s and the page zoom do not share their key", p, zoom)
			}
		}
		if kept := Sanitize(Overrides{NewChat: Default(TabClose, p)}, p); len(kept) != 0 {
			t.Errorf("%s: New Chat took the key of Close Tab", p)
		}
	}
	if kept := Sanitize(Overrides{NewChat: {Key: ui.KeyQ, Mods: ModMeta}}, Darwin); len(kept) != 0 {
		t.Error("New Chat took Command-Q from Quit")
	}
}
