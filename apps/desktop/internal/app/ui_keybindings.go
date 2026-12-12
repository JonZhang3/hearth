package app

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
)

// keybindingPlatforms names each platform's group in keybindings.json. A
// synced file never applies one platform's chords on another.
var keybindingPlatforms = map[string]shortcuts.Platform{"macos": shortcuts.Darwin, "windows": shortcuts.Windows, "linux": shortcuts.Linux}

func keybindingGroup(p shortcuts.Platform) string {
	for name, platform := range keybindingPlatforms {
		if platform == p {
			return name
		}
	}
	return ""
}

// keybinding is one entry of keybindings.json. A null key unassigns the
// command.
type keybinding struct {
	Command string  `json:"command"`
	Key     *string `json:"key"`
}

// readKeybindings reads every platform's overrides. An entry it cannot read
// is reported and skipped; the others still apply.
func readKeybindings(raw []byte) (map[shortcuts.Platform]map[string][]shortcuts.StoredBinding, []string, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, nil, fmt.Errorf("keybindings.json is not valid JSON: %w", err)
	}
	result := map[shortcuts.Platform]map[string][]shortcuts.StoredBinding{}
	var problems []string
	for _, name := range sortedKeys(doc) {
		platform, ok := keybindingPlatforms[name]
		if !ok {
			problems = append(problems, "keybindings."+name+": expected macos, windows or linux")
			continue
		}
		var entries []json.RawMessage
		if json.Unmarshal(doc[name], &entries) != nil {
			problems = append(problems, "keybindings."+name+": expected a list")
			continue
		}
		group := map[string][]shortcuts.StoredBinding{}
		for _, raw := range entries {
			var entry keybinding
			if json.Unmarshal(raw, &entry) != nil || entry.Command == "" {
				problems = append(problems, "keybindings."+name+": invalid entry")
				continue
			}
			if _, known := shortcuts.Lookup(shortcuts.CommandID(entry.Command)); !known {
				problems = append(problems, "keybindings."+name+"."+entry.Command+": unknown command")
				continue
			}
			if entry.Key == nil {
				group[entry.Command] = nil
				continue
			}
			binding, ok := shortcuts.ParseStored(*entry.Key)
			if !ok {
				problems = append(problems, "keybindings."+name+"."+entry.Command+": invalid key")
				continue
			}
			group[entry.Command] = []shortcuts.StoredBinding{binding}
		}
		result[platform] = group
	}
	return result, problems, nil
}

// keybindingList writes one platform's overrides in a stable order.
func keybindingList(p shortcuts.Platform, group map[string][]shortcuts.StoredBinding) []keybinding {
	list := make([]keybinding, 0, len(group))
	for _, command := range sortedKeys(group) {
		entry := keybinding{Command: command}
		if chord := group[command]; len(chord) == 1 {
			key := shortcuts.FormatStored(chord[0], p)
			entry.Key = &key
		} else if chord != nil {
			continue
		}
		list = append(list, entry)
	}
	return list
}

// replaceKeybindingGroup changes one platform's group of a keybindings.json
// and keeps the other groups as they are written.
func replaceKeybindingGroup(raw []byte, p shortcuts.Platform, list []keybinding) ([]byte, error) {
	doc := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &doc); err != nil {
			return nil, fmt.Errorf("keybindings.json is not valid JSON: %w", err)
		}
	}
	name := keybindingGroup(p)
	if len(list) == 0 {
		delete(doc, name)
	} else {
		encoded, err := json.Marshal(list)
		if err != nil {
			return nil, err
		}
		doc[name] = encoded
	}
	if len(doc) == 0 {
		return nil, nil
	}
	ordered := sortedKeys(doc)
	var out bytes.Buffer
	out.WriteString("{\n")
	for i, key := range ordered {
		var entries []json.RawMessage
		quoted, _ := json.Marshal(key)
		if json.Unmarshal(doc[key], &entries) != nil {
			fmt.Fprintf(&out, "  %s: %s", quoted, doc[key])
		} else {
			fmt.Fprintf(&out, "  %s: [", quoted)
			for j, entry := range entries {
				var compact bytes.Buffer
				_ = json.Compact(&compact, entry)
				sep := ","
				if j == len(entries)-1 {
					sep = ""
				}
				fmt.Fprintf(&out, "\n    %s%s", spacedJSON(compact.Bytes()), sep)
			}
			if len(entries) > 0 {
				out.WriteString("\n  ")
			}
			out.WriteString("]")
		}
		if i < len(ordered)-1 {
			out.WriteString(",")
		}
		out.WriteString("\n")
	}
	out.WriteString("}\n")
	return out.Bytes(), nil
}

// spacedJSON writes {"command":"x","key":"y"} as { "command": "x", "key": "y" }.
func spacedJSON(compact []byte) []byte {
	var fields map[string]json.RawMessage
	var entry keybinding
	if json.Unmarshal(compact, &fields) != nil || len(fields) != 2 || json.Unmarshal(compact, &entry) != nil {
		return compact
	}
	command, _ := json.Marshal(entry.Command)
	key := []byte("null")
	if entry.Key != nil {
		key, _ = json.Marshal(*entry.Key)
	}
	return fmt.Appendf(nil, `{ "command": %s, "key": %s }`, command, key)
}
