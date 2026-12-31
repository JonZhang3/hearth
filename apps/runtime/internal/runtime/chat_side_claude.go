package runtime

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Check the actual tool inventory before acknowledging a side chat turn.
func validateClaudeSideSession(event map[string]any, thread string) error {
	tools, ok := event["tools"].([]any)
	if !ok || event["permissionMode"] != "default" {
		return fmt.Errorf("Claude did not confirm read-only side chat permissions")
	}
	reader := "mcp__hearth_side_" + strings.ReplaceAll(thread, "-", "") + "__read_thread"
	found := false
	for _, name := range tools {
		switch name {
		case reader:
			found = true
		case "Read", "Grep", "Glob":
		default:
			return fmt.Errorf("Claude exposed an unexpected side chat tool: %v", name)
		}
	}
	if !found {
		return fmt.Errorf("Claude did not load the main chat reader")
	}
	return nil
}

// Reject paths outside the worktree, including paths through symbolic links.
func claudeSideToolAllowed(name, thread, cwd string, input map[string]any) bool {
	if name == "mcp__hearth_side_"+strings.ReplaceAll(thread, "-", "")+"__read_thread" {
		return true
	}
	var path string
	switch name {
	case "Read":
		path = chatProviderString(input, "file_path")
		if path == "" {
			return false
		}
	case "Glob", "Grep":
		path = chatProviderString(input, "path")
	default:
		return false
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	root, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return false
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, real)
	return err == nil && filepath.IsLocal(rel)
}
