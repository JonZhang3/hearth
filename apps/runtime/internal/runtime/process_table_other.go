//go:build !darwin && !linux && !windows

package runtime

import "context"

// processTable is unavailable here; the session check runs ps.
func processTable() ([]processRow, bool) { return nil, false }

// listeningSockets is unavailable here, so no Worktree offers servers.
func listeningSockets(context.Context) ([]webListener, error) { return nil, nil }

func processDirectories(context.Context, []int) map[int]string { return nil }

func processStartMicros(int) int64 { return 0 }

func listenerArguments(int) []string { return nil }

// processEnvironment is not read on this platform.
func processEnvironment(int) []string { return nil }
