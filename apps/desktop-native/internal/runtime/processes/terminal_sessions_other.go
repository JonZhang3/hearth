//go:build !darwin && !linux

package processes

import (
	"context"
	"errors"
)

// TerminalSession reports no Unix PTY session on this platform.
func TerminalSession(_ int) int { return 0 }

// ActiveTerminalSessions is only available for Unix PTY sessions.
func ActiveTerminalSessions(context.Context, map[int]bool) (map[int]bool, error) {
	return nil, errors.New("Unix terminal session inspection is unavailable")
}

// InspectTerminalTasks is only available for Unix PTY sessions.
func InspectTerminalTasks(context.Context, map[int]bool) ([]TerminalTask, error) {
	return nil, errors.New("Unix terminal session inspection is unavailable")
}

// ForceTerminalTask is only available for Unix PTY sessions.
func ForceTerminalTask(TerminalTask) error {
	return errors.New("Unix terminal sessions are unavailable")
}
