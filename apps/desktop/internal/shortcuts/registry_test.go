package shortcuts

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

// A rebinding that collides with another command in an overlapping scope
// would run the wrong action, so the recorder must report the collision.
func TestRecordedBindingThatWouldRunAnotherCommandIsReported(t *testing.T) {
	quickOpen := Default(QuickOpen, Darwin)
	if got := Conflicts(NewChat, quickOpen, Darwin, nil); !slices.Contains(got, QuickOpen) {
		t.Fatalf("conflicts = %v, want quick open", got)
	}
	// Local scopes do not collide with each other: Cmd+L is both chat focus
	// and the browser address bar in the original keymap.
	if got := Conflicts(ChatFocus, Default(BrowserAddress, Darwin), Darwin, nil); len(got) != 0 {
		t.Fatalf("chat and browser scopes collided: %v", got)
	}
}

// A synced or hand-edited preference file must not install a keymap where one
// key runs two commands, nor override read-only clipboard keys.
func TestStoredKeymapDropsCollidingAndReadOnlyOverrides(t *testing.T) {
	stored := map[string][]StoredBinding{
		"tab.chat":     {{Type: "keyboard", Key: "p", Modifiers: []string{"meta"}}},
		"editor.copy":  {{Type: "keyboard", Key: "k", Modifiers: []string{"meta"}}},
		"tab.terminal": {{Type: "keyboard", Key: "y", Modifiers: []string{"meta", "alt"}}},
		"tab.browser":  nil,
	}
	got := Sanitize(Load(stored), Darwin)
	if _, ok := got[NewChat]; ok {
		t.Fatal("colliding override survived")
	}
	if _, ok := got[EditorCopy]; ok {
		t.Fatal("read-only override survived")
	}
	if got[NewTerminal] != (Binding{Key: ui.KeyY, Mods: ModMeta | ModAlt}) {
		t.Fatalf("valid override = %+v", got[NewTerminal])
	}
	if b, ok := got[NewBrowser]; !ok || b.Key != ui.KeyUnknown {
		t.Fatal("explicit unassignment was lost")
	}
	if round := Sanitize(Load(Store(got)), Darwin); len(round) != len(got) {
		t.Fatalf("round trip changed keymap: %v", round)
	}
}

// No default may collide with another command in an overlapping scope on any
// platform; one key would otherwise run two different actions.
func TestDefaultKeymapsHaveNoCollisions(t *testing.T) {
	for _, p := range []Platform{Darwin, Windows, Linux} {
		for _, command := range Commands() {
			b := Default(command.ID, p)
			if b.Key == ui.KeyUnknown || command.Scope == TerminalLink {
				continue
			}
			if got := Conflicts(command.ID, b, p, nil); len(got) != 0 {
				t.Errorf("%s %s collides with %v", p, command.ID, got)
			}
		}
	}
}
