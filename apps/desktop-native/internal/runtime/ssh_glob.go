package runtime

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// NativeSSHIncludeGlob is the filesystem walker for config Includes.
// Platform-specific acceptance evidence is tracked separately from this binding.
func NativeSSHIncludeGlob(pattern string) ([]string, error) {
	patterns := expandSSHGlobBraces(pattern)
	result := []string{}
	seen := map[string]bool{}
	for _, expanded := range patterns {
		matches, err := nativeSSHGlobWalk(expanded)
		if err != nil {
			return nil, err
		}
		for _, match := range matches {
			if !seen[match] {
				seen[match] = true
				result = append(result, match)
			}
		}
	}
	return result, nil
}
func nativeSSHGlobWalk(pattern string) ([]string, error) {
	pattern = filepath.ToSlash(pattern)

	volume := filepath.VolumeName(filepath.FromSlash(pattern))
	rest := strings.TrimPrefix(pattern, filepath.ToSlash(volume))
	root := volume + string(filepath.Separator)
	if !strings.HasPrefix(rest, "/") {
		root = "."
	}
	parts := strings.Split(strings.TrimPrefix(rest, "/"), "/")
	result := []string{}
	found := map[string]bool{}
	seen := map[string]bool{}
	add := func(path string) {
		if !found[path] {
			found[path] = true
			result = append(result, path)
		}
	}
	var visit func(string, int) error
	visit = func(path string, index int) error {
		key := fmt.Sprintf("%d:%s", index, path)
		if seen[key] {
			return nil
		}
		seen[key] = true
		if index == len(parts) {
			if _, err := os.Lstat(path); err == nil {
				add(path)
			}
			return nil
		}
		part := parts[index]
		if part == "**" {
			if err := visit(path, index+1); err != nil {
				return err
			}
			entries, err := os.ReadDir(path)
			if err != nil {
				return nil
			}
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), ".") {
					continue
				}
				child := filepath.Join(path, entry.Name())
				if entry.IsDir() {
					if err := visit(child, index); err != nil {
						return err
					}
				} else if index == len(parts)-1 {
					add(child)
				}
			}
			return nil
		}
		if !strings.ContainsAny(part, "*?[") && !strings.Contains(part, "@(") && !strings.Contains(part, "+(") && !strings.Contains(part, "!(") {
			child := filepath.Join(path, part)
			// Explicit path components may traverse symlinks; globstar never recursively
			// follows them. A trailing separator only admits a directory.
			if part == "" {
				info, err := os.Stat(path)
				if err == nil && info.IsDir() {
					add(path)
				}
				return nil
			}
			return visit(child, index+1)
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return nil
		}
		for _, entry := range entries {
			matched, err := matchSSHGlobSegment(part, entry.Name())
			if err != nil {
				return err
			}
			if matched {
				if index+1 < len(parts) && !entry.IsDir() {
					continue
				}
				if err := visit(filepath.Join(path, entry.Name()), index+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := visit(root, 0); err != nil {
		return nil, err
	}
	return result, nil
}
func matchSSHGlobSegment(pattern, name string) (bool, error) {
	return matchSSHGlobGroups(pattern, name), nil
}

var sshBraceRange = regexp.MustCompile(`^(-?[0-9]+|[a-zA-Z])\.\.(-?[0-9]+|[a-zA-Z])(?:\.\.(-?[0-9]+))?$`)

func expandSSHGlobBraces(pattern string) []string {
	return expandGlobBraces(pattern, math.MaxInt)
}

// expandGlobBraces bounds the number of alternatives considered by a caller.
func expandGlobBraces(pattern string, limit int) []string {
	if limit <= 0 {
		return nil
	}
	start := -1
	depth := 0
	for index, ch := range pattern {
		if ch == '{' {
			if depth == 0 {
				start = index
			}
			depth++
		}
		if ch != '}' || depth == 0 {
			continue
		}
		depth--
		if depth != 0 {
			continue
		}
		body := pattern[start+1 : index]
		parts := []string{}
		nested := 0
		begin := 0
		for i, c := range body {
			switch c {
			case '{':
				nested++
			case '}':
				nested--
			case ',':
				if nested == 0 {
					parts = append(parts, body[begin:i])
					begin = i + 1
				}
			}
		}
		if len(parts) > 0 {
			parts = append(parts, body[begin:])
		} else if match := sshBraceRange.FindStringSubmatch(body); match != nil {
			from, e1 := strconv.Atoi(match[1])
			to, e2 := strconv.Atoi(match[2])
			letters := len(match[1]) == 1 && len(match[2]) == 1 && ((match[1][0] >= 'a' && match[1][0] <= 'z') || (match[1][0] >= 'A' && match[1][0] <= 'Z')) && ((match[2][0] >= 'a' && match[2][0] <= 'z') || (match[2][0] >= 'A' && match[2][0] <= 'Z'))
			if !letters && (e1 != nil || e2 != nil) {
				continue
			}
			if (e1 == nil) != (e2 == nil) {
				continue
			}
			if letters {
				from = int(match[1][0])
				to = int(match[2][0])
			}
			step := 1
			if match[3] != "" {
				step, _ = strconv.Atoi(match[3])
				if step < 0 {
					step = -step
				}
				if step == 0 {
					step = 1
				}
			}
			descending := from > to
			if descending {
				step = -step
			}
			padded := !letters && (strings.HasPrefix(match[1], "0") && len(match[1]) > 1 || strings.HasPrefix(match[2], "0") && len(match[2]) > 1 || strings.HasPrefix(match[1], "-0") || strings.HasPrefix(match[2], "-0"))
			width := max(len(match[1]), len(match[2]))
			for value := from; (!descending && value <= to) || (descending && value >= to); value += step {
				part := strconv.Itoa(value)
				if letters {
					part = string(rune(value))
					if part == `\` {
						part = ""
					}
				} else if padded {
					if value < 0 {
						part = "-" + strings.Repeat("0", max(0, width-len(part))) + strings.TrimPrefix(part, "-")
					} else {
						part = strings.Repeat("0", max(0, width-len(part))) + part
					}
				}
				parts = append(parts, part)
				next := value + step
				if value == to || len(parts) >= limit || (step > 0 && next <= value) || (step < 0 && next >= value) {
					break
				}
			}
		}
		if len(parts) == 0 {
			continue
		}
		result := []string{}
		for _, part := range parts {
			result = append(result, expandGlobBraces(pattern[:start]+part+pattern[index+1:], limit-len(result))...)
			if len(result) >= limit {
				break
			}
		}
		return result
	}
	return []string{pattern}
}
