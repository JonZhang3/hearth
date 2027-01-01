package runtime

import (
	"encoding/json"
	"regexp"
	"strings"
)

var (
	nativeTOMLTrust = regexp.MustCompile(`^\s*\[\s*hooks\s*\.\s*state\s*\.\s*("(?:\\.|[^"\\])*"|'[^']*')\s*\]\s*(?:#.*)?$`)
	nativeTrustHash = regexp.MustCompile(`^\s*trusted_hash\s*=\s*"([^"]+)"\s*(?:#.*)?$`)
)

// Codex rewrites config.toml and can move the end marker past unrelated
// tables. Between the markers, remove only trust tables whose hash an
// installation wrote; stop at any other content and keep it.
func stripNativeCodexTrustBlocks(content, hooksPath string, owned func(label, hash string) bool) string {
	if !strings.Contains(content, hookMarker) {
		return content
	}
	var result strings.Builder
	var state nativeTOMLScan
	inside := false
	header, label := "", ""
	for _, line := range strings.SplitAfter(content, "\n") {
		value := strings.TrimRight(line, "\r\n")
		structural := state.multiline == 0 && state.arrayDepth == 0
		if header != "" {
			if match := nativeTrustHash.FindStringSubmatch(value); structural && match != nil && owned(label, match[1]) {
				header = ""
				continue
			}
			// Keep another trust decision, such as one Codex recorded itself.
			result.WriteString(header)
			header = ""
			if match := nativeTrustHash.FindStringSubmatch(value); !structural || match == nil {
				inside = false
			}
		} else if structural && inside {
			if match := nativeTOMLTrust.FindStringSubmatch(value); match != nil {
				if key := nativeTOMLKey(match[1]); strings.HasPrefix(key, hooksPath+":") {
					header, label = line, strings.SplitN(strings.TrimPrefix(key, hooksPath+":"), ":", 2)[0]
					continue
				}
			}
			if value != "" && value != "# END "+hookMarker {
				inside = false
			}
		}
		if structural && header == "" {
			switch value {
			case "# BEGIN " + hookMarker:
				inside = true
				continue
			case "# END " + hookMarker:
				inside = false
				continue
			}
		}
		result.WriteString(line)
		state.scan(value)
	}
	result.WriteString(header)
	return result.String()
}

func nativeTOMLKey(quoted string) string {
	if quoted[0] == '\'' {
		return quoted[1 : len(quoted)-1]
	}
	var key string
	_ = json.Unmarshal([]byte(quoted), &key)
	return key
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

type nativeTOMLScan struct {
	multiline  byte
	arrayDepth int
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
