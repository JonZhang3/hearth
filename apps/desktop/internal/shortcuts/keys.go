package shortcuts

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

// keyInfo names a key for storage (the KeyboardEvent.key spelling,
// so preferences stay readable), display and native menu accelerators.
type keyInfo struct {
	key           ui.Key
	stored, label string
	accelerator   string
}

var keyTable = func() []keyInfo {
	table := []keyInfo{
		{KeyDigit, "Digit", "1–9", ""},
		{ui.KeyEnter, "Enter", "Enter", "Enter"},
		{ui.KeyEscape, "Escape", "Esc", "Escape"},
		{ui.KeyBackspace, "Backspace", "Backspace", "Backspace"},
		{ui.KeyTab, "Tab", "Tab", "Tab"},
		{ui.KeySpace, " ", "Space", "Space"},
		{ui.KeyDelete, "Delete", "Delete", "Delete"},
		{ui.KeyInsert, "Insert", "Insert", "Insert"},
		{ui.KeyHome, "Home", "Home", "Home"},
		{ui.KeyEnd, "End", "End", "End"},
		{ui.KeyPageUp, "PageUp", "PageUp", "PageUp"},
		{ui.KeyPageDown, "PageDown", "PageDown", "PageDown"},
		{ui.KeyLeft, "ArrowLeft", "←", "Left"},
		{ui.KeyRight, "ArrowRight", "→", "Right"},
		{ui.KeyUp, "ArrowUp", "↑", "Up"},
		{ui.KeyDown, "ArrowDown", "↓", "Down"},
		{ui.KeyMinus, "-", "-", "-"},
		{ui.KeyEqual, "+", "+", "="},
		{ui.KeyComma, ",", ",", ","},
		{ui.KeyPeriod, ".", ".", "."},
		{ui.KeySlash, "/", "/", "/"},
		{ui.KeySemicolon, ";", ";", ";"},
		{ui.KeyQuote, "'", "'", "'"},
		{ui.KeyBracketLeft, "[", "[", "["},
		{ui.KeyBracketRight, "]", "]", "]"},
		{ui.KeyBackslash, "\\", "\\", "\\"},
		{ui.KeyBackquote, "`", "`", "`"},
	}
	for i := range 10 {
		s := string(rune('0' + i))
		table = append(table, keyInfo{ui.Key0 + ui.Key(i), s, s, s})
	}
	for i := range 26 {
		lower, upper := string(rune('a'+i)), string(rune('A'+i))
		table = append(table, keyInfo{ui.KeyA + ui.Key(i), lower, upper, upper})
	}
	for i := range 12 {
		s := "F" + string(rune('1'+i%9))
		if i >= 9 {
			s = "F1" + string(rune('0'+i-9))
		}
		table = append(table, keyInfo{ui.KeyF1 + ui.Key(i), s, s, s})
	}
	return table
}()

func lookupKey(k ui.Key) (keyInfo, bool) {
	for _, info := range keyTable {
		if info.key == k {
			return info, true
		}
	}
	return keyInfo{}, false
}

func keyLabel(k ui.Key) string {
	if info, ok := lookupKey(k); ok {
		return info.label
	}
	return "?"
}

func keyName(k ui.Key) string {
	info, _ := lookupKey(k)
	return info.accelerator
}

// Character is the layout character a key types without modifiers, or 0 for
// keys that have none, such as arrows and function keys.
func Character(k ui.Key) rune {
	info, ok := lookupKey(k)
	if !ok || k == KeyDigit || len([]rune(info.stored)) != 1 {
		return 0
	}
	if k == ui.KeyEqual {
		return '='
	}
	return []rune(info.stored)[0]
}

// Recordable reports whether k can be stored as a shortcut key.
func Recordable(k ui.Key) bool {
	_, ok := lookupKey(k)
	return ok && k != KeyDigit
}

// StoredBinding is the persisted shortcut format.
type StoredBinding struct {
	Type      string   `json:"type"`
	Key       string   `json:"key"`
	Modifiers []string `json:"modifiers"`
}

// Store converts overrides into one persisted chord per command; nil unassigns.
func Store(o Overrides) map[string][]StoredBinding {
	out := make(map[string][]StoredBinding, len(o))
	for id, b := range o {
		if b.Key == ui.KeyUnknown {
			out[string(id)] = nil
			continue
		}
		info, ok := lookupKey(b.Key)
		if !ok {
			continue
		}
		stored := StoredBinding{Type: "keyboard", Key: info.stored, Modifiers: []string{}}
		for i, mod := range modifiers {
			if b.Mods&(1<<i) != 0 {
				stored.Modifiers = append(stored.Modifiers, mod.stored)
			}
		}
		out[string(id)] = []StoredBinding{stored}
	}
	return out
}

// Load parses persisted overrides, discarding unknown keys and modifiers.
// The result still needs Sanitize for read-only commands and collisions.
func Load(raw map[string][]StoredBinding) Overrides {
	out := Overrides{}
	for id, chord := range raw {
		if chord == nil {
			out[CommandID(id)] = Binding{}
			continue
		}
		if len(chord) != 1 || chord[0].Type != "keyboard" {
			continue
		}
		var b Binding
		for _, info := range keyTable {
			if info.stored == chord[0].Key || len(chord[0].Key) == 1 && strings.EqualFold(info.stored, chord[0].Key) {
				b.Key = info.key
				break
			}
		}
		if chord[0].Key == "=" {
			b.Key = ui.KeyEqual
		}
		valid := b.Key != ui.KeyUnknown
		seen := map[string]bool{}
		for _, m := range chord[0].Modifiers {
			index := slices.IndexFunc(modifiers[:], func(mod modifier) bool { return mod.stored == m })
			if index < 0 || seen[m] {
				valid = false
				break
			}
			seen[m] = true
			b.Mods |= 1 << index
		}
		if valid {
			out[CommandID(id)] = b
		}
	}
	return out
}

// keyNames spells stored keys that cannot stand between "+" separators.
var keyNames = map[string]string{" ": "Space", "+": "Plus"}

// FormatStored writes a stored chord as the readable text of keybindings.json,
// such as "cmd+shift+p". Super is "cmd" on macOS and "super" elsewhere.
func FormatStored(b StoredBinding, p Platform) string {
	parts := make([]string, 0, len(b.Modifiers)+1)
	// The usual order: Cmd or Super, Ctrl, Alt, Shift.
	order := []string{"meta", "ctrl", "alt", "shift"}
	mods := slices.Clone(b.Modifiers)
	slices.SortFunc(mods, func(x, y string) int { return slices.Index(order, x) - slices.Index(order, y) })
	for _, m := range mods {
		if m == "meta" {
			m = "super"
			if p == Darwin {
				m = "cmd"
			}
		}
		parts = append(parts, m)
	}
	key := b.Key
	if name, ok := keyNames[key]; ok {
		key = name
	}
	return strings.Join(append(parts, strings.ToLower(key)), "+")
}

// ParseStored reads FormatStored text, ignoring case and accepting the usual
// modifier aliases. The result still needs Load to check the key.
func ParseStored(text string) (StoredBinding, bool) {
	parts := strings.Split(strings.TrimSpace(text), "+")
	key := parts[len(parts)-1]
	if key == "" {
		return StoredBinding{}, false
	}
	stored := StoredBinding{Type: "keyboard", Key: key, Modifiers: []string{}}
	for stored, name := range keyNames {
		if strings.EqualFold(key, name) {
			key = stored
		}
	}
	if key == "=" {
		// The key is stored by the character it types with Shift.
		key = "+"
	}
	found := false
	for _, info := range keyTable {
		if strings.EqualFold(info.stored, key) {
			stored.Key, found = info.stored, true
		}
	}
	if !found {
		return StoredBinding{}, false
	}
	aliases := map[string]string{"ctrl": "ctrl", "control": "ctrl", "alt": "alt", "option": "alt", "opt": "alt", "shift": "shift",
		"cmd": "meta", "command": "meta", "super": "meta", "meta": "meta", "win": "meta"}
	for _, m := range parts[:len(parts)-1] {
		name, ok := aliases[strings.ToLower(strings.TrimSpace(m))]
		if !ok || slices.Contains(stored.Modifiers, name) {
			return StoredBinding{}, false
		}
		stored.Modifiers = append(stored.Modifiers, name)
	}
	// Keep the stored modifier order so the same chord always reads the same.
	slices.SortFunc(stored.Modifiers, func(a, b string) int {
		return slices.IndexFunc(modifiers[:], func(m modifier) bool { return m.stored == a }) -
			slices.IndexFunc(modifiers[:], func(m modifier) bool { return m.stored == b })
	})
	return stored, true
}
