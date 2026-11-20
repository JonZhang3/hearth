package runtime

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

var (
	nativeTOMLTable = regexp.MustCompile(`^\s*\[([^\]]+)\]\s*(?:#.*)?$`)
	nativeTOMLHooks = regexp.MustCompile(`^(\s*hooks\s*=\s*)(?:true|false)(\s*(?:#.*)?)$`)
	nativeTOMLTrust = regexp.MustCompile(`^\s*\[\s*hooks\s*\.\s*state\s*\.\s*("(?:\\.|[^"\\])*"|'[^']*')\s*\]\s*(?:#.*)?$`)
	nativeTrustHash = regexp.MustCompile(`^\s*trusted_hash\s*=\s*"([^"]+)"\s*(?:#.*)?$`)
)

// Only contents between a paired set of markers belong to the managed block.
// If Codex or a user removes an end marker, retain all the TOML that follows.
func stripNativeCodexTrustBlocks(content string) string {
	if !strings.Contains(content, nativeHookMarker) {
		return content
	}
	var result, pending strings.Builder
	var state nativeTOMLScan
	inside := false
	for _, line := range strings.SplitAfter(content, "\n") {
		value := strings.TrimRight(line, "\r\n")
		if state.multiline == 0 && state.arrayDepth == 0 {
			switch value {
			case "# BEGIN " + nativeHookMarker:
				result.WriteString(pending.String())
				pending.Reset()
				inside = true
				continue
			case "# END " + nativeHookMarker:
				pending.Reset()
				inside = false
				continue
			}
		}
		if inside {
			pending.WriteString(line)
		} else {
			result.WriteString(line)
		}
		state.scan(value)
	}
	result.WriteString(pending.String())
	return result.String()
}

// Codex can rewrite managed trust entries without their original comments.
// Match the old command's hash and event before removing such an entry.
func removeNativeCodexCommandTrust(content, hooksPath string, hashes map[string]map[string]bool) string {
	if len(hashes) == 0 {
		return content
	}
	lines := strings.SplitAfter(content, "\n")
	var result strings.Builder
	var state nativeTOMLScan
	var candidate, event string
	for _, line := range lines {
		value := strings.TrimRight(line, "\r\n")
		if candidate != "" {
			if match := nativeTrustHash.FindStringSubmatch(value); match != nil && hashes[event][match[1]] {
				candidate = ""
				continue
			}
			// Preserve unknown trust decisions and their original formatting.
			result.WriteString(candidate)
			candidate = ""
		}
		if state.multiline == 0 && state.arrayDepth == 0 {
			if match := nativeTOMLTrust.FindStringSubmatch(value); match != nil {
				var key string
				if match[1][0] == '\'' {
					key = match[1][1 : len(match[1])-1]
				} else {
					_ = json.Unmarshal([]byte(match[1]), &key)
				}
				if suffix, ok := strings.CutPrefix(key, hooksPath+":"); ok {
					label, _, _ := strings.Cut(suffix, ":")
					if len(hashes[label]) != 0 {
						candidate, event = line, label
						continue
					}
				}
			}
		}
		result.WriteString(line)
		state.scan(value)
	}
	result.WriteString(candidate)
	return result.String()
}

func nativeCodexTrustKeys(content string) map[string]bool {
	keys := make(map[string]bool)
	var state nativeTOMLScan
	for _, line := range strings.Split(content, "\n") {
		if state.multiline == 0 && state.arrayDepth == 0 {
			if match := nativeTOMLTrust.FindStringSubmatch(line); match != nil {
				quoted := match[1]
				var key string
				if quoted[0] == '\'' {
					key = quoted[1 : len(quoted)-1]
				} else {
					_ = json.Unmarshal([]byte(quoted), &key)
				}
				keys[key] = true
			}
		}
		state.scan(line)
	}
	return keys
}

type nativeTOMLScan struct {
	multiline  byte
	arrayDepth int
}

// enableNativeCodexHooksFeature follows the source's structural-line scan so a
// header-looking line inside an array or multiline value is never modified.
func enableNativeCodexHooksFeature(content string) string {
	eol := "\n"
	if strings.Contains(content, "\r\n") {
		eol = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	var state nativeTOMLScan
	table := ""
	header, value, end := -1, -1, len(lines)
	for i, line := range lines {
		if state.multiline == 0 && state.arrayDepth == 0 {
			if match := nativeTOMLTable.FindStringSubmatch(line); len(match) > 0 {
				if table == "features" && end == len(lines) {
					end = i
				}
				table = strings.TrimSpace(match[1])
				if table == "features" && header < 0 {
					header = i
				}
			} else if nativeTOMLHooks.MatchString(line) {
				switch table {
				case "features":
					if value < 0 {
						value = i
					}
				case "":
					lines[i] = ""
				}
			}
		}
		state.scan(line)
	}
	switch {
	case value >= 0:
		lines[value] = nativeTOMLHooks.ReplaceAllString(lines[value], "${1}true${2}")
	case header >= 0:
		lines = slices.Insert(lines, end, "hooks = true")
	default:
		for len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, "[features]", "hooks = true")
	}
	return strings.TrimRight(strings.Join(lines, eol), " \t\r\n") + eol
}

func (s *nativeTOMLScan) scan(line string) {
	for i := 0; i < len(line); {
		c := line[i]
		if s.multiline != 0 {
			if s.multiline == '"' && c == '\\' {
				i += 2
				continue
			}
			if c == s.multiline && i+2 < len(line) && line[i+1] == c && line[i+2] == c {
				s.multiline = 0
				i += 3
				continue
			}
			i++
			continue
		}
		switch c {
		case '#':
			return
		case '"', '\'':
			if i+2 < len(line) && line[i+1] == c && line[i+2] == c {
				s.multiline = c
				i += 3
				continue
			}
			i++
			for i < len(line) && line[i] != c {
				if c == '"' && line[i] == '\\' {
					i += 2
				} else {
					i++
				}
			}
		case '[':
			s.arrayDepth++
		case ']':
			s.arrayDepth = max(0, s.arrayDepth-1)
		}
		i++
	}
}
