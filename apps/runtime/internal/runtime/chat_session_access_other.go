//go:build !darwin && !windows

package runtime

// processCandidates is unavailable here; the session file check scans with lsof.
func processCandidates(string) ([]int, bool) { return nil, false }

// inspectOpenSessionFile is unavailable here; the session file check uses lsof.
func inspectOpenSessionFile(string, string) string { return "unknown" }
