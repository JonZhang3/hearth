package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// nameGrokSession gives the session that a Terminal begins an ID of Hearth's, unless
// the user's arguments choose one.
func nameGrokSession(args []string) []string {
	if slices.ContainsFunc(args, func(arg string) bool {
		name, _, _ := strings.Cut(arg, "=")
		return slices.Contains([]string{"-s", "--session-id", "-r", "--resume", "-c", "--continue", "--fork"}, name)
	}) {
		return args
	}
	return append(slices.Clone(args), "--session-id", uuid.NewString())
}

// grokNamedSession is the ID that the arguments of a Terminal give its session.
func grokNamedSession(args []string) string {
	if i := slices.Index(args, "--session-id"); i >= 0 && i+1 < len(args) && uuid.Validate(args[i+1]) == nil {
		return args[i+1]
	}
	return ""
}

// grokSessionOnScreen is the session that a Grok shows which began with the given one.
// It lists the sessions that each process opened, the latest last.
func grokSessionOnScreen(directory, session string) string {
	raw, err := os.ReadFile(filepath.Join(directory, "active_sessions.json"))
	var open []struct {
		SessionID string `json:"session_id"`
		PID       int
	}
	if err != nil || json.Unmarshal(raw, &open) != nil {
		return session
	}
	process := 0
	for _, entry := range open {
		if entry.SessionID == session {
			process = entry.PID
		}
	}
	for _, entry := range slices.Backward(open) {
		if process != 0 && entry.PID == process && uuid.Validate(entry.SessionID) == nil {
			return entry.SessionID
		}
	}
	return session
}

// grokSessionTitle reads the title that Grok gave a session.
func grokSessionTitle(directory, session string) string {
	for _, file := range grokSessionFiles(directory, session) {
		folder := filepath.Dir(file)
		if filepath.Base(folder) == "session-leases" {
			folder = filepath.Join(directory, "agent-host", "sessions", session)
		}
		for _, name := range []string{"summary.json", "meta.json"} {
			raw, err := os.ReadFile(filepath.Join(folder, name))
			var saved struct {
				Title     string
				Generated string `json:"generated_title"`
			}
			if err == nil && json.Unmarshal(raw, &saved) == nil && saved.Title+saved.Generated != "" {
				return saved.Title + saved.Generated
			}
		}
	}
	return ""
}
