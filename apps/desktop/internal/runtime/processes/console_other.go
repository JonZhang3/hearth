//go:build !windows

package processes

// HoldConsole returns nil: a PTY's session, not a console, holds its programs.
func HoldConsole(int) func() { return nil }
