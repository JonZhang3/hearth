package runtime

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

var mcpJSONCTokens = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|//[^\r\n]*|/\*(?s:.*?)\*/`)
var mcpJSONCTrailing = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|,[ \r\n\t]*[}\]]`)

// Mask comments and trailing commas in place so JSON decoder offsets can edit
// the original document without rewriting unrelated fields or comments.
func maskMcpJSONC(raw []byte) []byte {
	masked := maskMcpJSONCComments(raw)
	for _, span := range mcpJSONCTrailing.FindAllIndex(masked, -1) {
		if masked[span[0]] == ',' {
			masked[span[0]] = ' '
		}
	}
	return masked
}

func maskMcpJSONCComments(raw []byte) []byte {
	masked := bytes.Clone(raw)
	for _, span := range mcpJSONCTokens.FindAllIndex(masked, -1) {
		if masked[span[0]] != '/' {
			continue
		}
		for i := span[0]; i < span[1]; i++ {
			if masked[i] != '\n' && masked[i] != '\r' {
				masked[i] = ' '
			}
		}
	}
	return masked
}

type mcpFieldSpan struct {
	name              string
	start, value, end int
}

func mcpObjectSpans(jsonData []byte) ([]mcpFieldSpan, int, error) {
	decoder := json.NewDecoder(bytes.NewReader(jsonData))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, 0, mcpError("MCP_CONFIG_INVALID")
	}
	var spans []mcpFieldSpan
	keys := map[string]bool{}
	for decoder.More() {
		start := int(decoder.InputOffset())
		for start < len(jsonData) && bytes.ContainsRune([]byte(" ,\r\n\t"), rune(jsonData[start])) {
			start++
		}
		token, err := decoder.Token()
		name, ok := token.(string)
		if err != nil || !ok || keys[name] {
			return nil, 0, mcpError("MCP_CONFIG_INVALID")
		}
		keys[name] = true
		value := int(decoder.InputOffset())
		for value < len(jsonData) && bytes.ContainsRune([]byte(" :\r\n\t"), rune(jsonData[value])) {
			value++
		}
		var skip json.RawMessage
		if err = decoder.Decode(&skip); err != nil {
			return nil, 0, mcpError("MCP_CONFIG_INVALID")
		}
		spans = append(spans, mcpFieldSpan{name, start, value, int(decoder.InputOffset())})
	}
	if token, err := decoder.Token(); err != nil || token != json.Delim('}') {
		return nil, 0, mcpError("MCP_CONFIG_INVALID")
	}
	return spans, int(decoder.InputOffset()) - 1, nil
}

func patchMcpDocument(raw []byte, jsonc bool, field, name string, value json.RawMessage) ([]byte, error) {
	masked := raw
	if jsonc {
		masked = maskMcpJSONC(raw)
	}
	root, end, err := mcpObjectSpans(masked)
	if err != nil {
		return nil, err
	}
	replace := func(start, end int, value []byte) []byte {
		result := append(bytes.Clone(raw[:start]), value...)
		return append(result, raw[end:]...)
	}
	for _, group := range root {
		if group.name != field {
			continue
		}
		children, closing, err := mcpObjectSpans(masked[group.value:group.end])
		if err != nil {
			return nil, err
		}
		for i, child := range children {
			if child.name != name {
				continue
			}
			if value != nil {
				return replace(group.value+child.value, group.value+child.end, value), nil
			}
			from, to := group.value+child.start, group.value+child.end
			// Remove the delimiter separately so comments outside the entry survive.
			comma := -1
			if i+1 < len(children) {
				rel := bytes.IndexByte(masked[to:group.value+children[i+1].start], ',')
				if rel >= 0 {
					comma = to + rel
				}
			} else if i > 0 {
				prev := group.value + children[i-1].end
				rel := bytes.IndexByte(masked[prev:from], ',')
				if rel >= 0 {
					comma = prev + rel
				}
			}
			if len(children) == 1 && jsonc {
				tail := maskMcpJSONCComments(raw[to : group.value+closing])
				if rel := bytes.IndexByte(tail, ','); rel >= 0 {
					comma = to + rel
				}
			}
			result := replace(from, to, nil)
			if comma >= to {
				comma -= to - from
			}
			if comma >= 0 {
				result = append(result[:comma], result[comma+1:]...)
			}
			return validateMcpPatch(result, jsonc)
		}
		if value == nil {
			return raw, nil
		}
		key, _ := json.Marshal(name)
		entry := append(append(key, ':', ' '), value...)
		if len(children) > 0 {
			// Line the new entry up with the entry before it.
			indent := []byte("  ")
			last := group.value + children[len(children)-1].start
			line := bytes.LastIndexByte(raw[:last], '\n') + 1
			if len(bytes.Trim(raw[line:last], " \t")) == 0 {
				indent = raw[line:last]
			}
			entry = append(append([]byte(",\n"), indent...), entry...)
			pos := group.value + children[len(children)-1].end
			return validateMcpPatch(replace(pos, pos, entry), jsonc)
		}
		end = group.value + closing
		return validateMcpPatch(replace(end, end, entry), jsonc)
	}
	if value == nil {
		return raw, nil
	}
	data, _ := json.Marshal(mcpEntries{name: value})
	key, _ := json.Marshal(field)
	entry := append(append(key, ':', ' '), data...)
	if len(root) > 0 {
		end = root[len(root)-1].end
		entry = append([]byte(",\n  "), entry...)
	}
	return validateMcpPatch(replace(end, end, entry), jsonc)
}

func validateMcpPatch(result []byte, jsonc bool) ([]byte, error) {
	data := result
	if jsonc {
		data = maskMcpJSONC(data)
	}
	if !json.Valid(data) {
		return nil, mcpError("MCP_CONFIG_INVALID")
	}
	return result, nil
}

// openCodeInlineConfig is the configuration OpenCode reads from env, a JSON
// document that may hold comments. Edit it with patchMcpDocument: OpenCode
// applies permission rules in written order, which encoding a map would lose.
func openCodeInlineConfig(env map[string]string) []byte {
	if text := env["OPENCODE_CONFIG_CONTENT"]; strings.TrimSpace(text) != "" {
		return []byte(text)
	}
	return []byte("{}")
}

// denyOpenCodeSkills adds a rule that denies the named Skills after the user's
// own rules, as OpenCode applies the last match. The rule has a wildcard key of
// its own. The user's "skill" rule may be a single word such as "deny", which
// writing to that key would replace, allowing every other Skill.
func denyOpenCodeSkills(names []string, env map[string]string) error {
	if len(names) == 0 {
		return nil
	}
	const key = "skill**"
	denied := map[string]string{}
	for _, name := range names {
		denied[name] = "deny"
	}
	rules := json.RawMessage(mcpJSON(denied))
	// OpenCode merges this variable last, and ignores it unless it is an object.
	if text := []byte(env["OPENCODE_PERMISSION"]); json.Valid(text) {
		if spans, end, err := mcpObjectSpans(text); err == nil {
			entry := mcpJSON(key) + ":" + string(rules)
			if len(spans) > 0 {
				entry = "," + entry
			}
			env["OPENCODE_PERMISSION"] = string(text[:end]) + entry + string(text[end:])
			return nil
		}
	}
	inline := openCodeInlineConfig(env)
	masked := maskMcpJSONC(inline)
	spans, _, err := mcpObjectSpans(masked)
	if err != nil {
		return err
	}
	for _, span := range spans {
		// One word applies to everything. Spell it out to add a rule after it.
		var word string
		if span.name == "permission" && json.Unmarshal(masked[span.value:span.end], &word) == nil && word != "" {
			inline = slices.Concat(inline[:span.value], []byte(mcpJSON(map[string]string{"*": word})), inline[span.end:])
		}
	}
	inline, err = patchMcpDocument(inline, true, "permission", key, rules)
	if err != nil {
		return err
	}
	env["OPENCODE_CONFIG_CONTENT"] = string(inline)
	return nil
}
