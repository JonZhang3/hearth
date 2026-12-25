//go:build !darwin && !windows

package runtime

// codexProcessCandidates is unavailable here; the rollout check scans with lsof.
func codexProcessCandidates() ([]int, bool) { return nil, false }

// inspectOpenCodexRollout is unavailable here; the rollout check uses lsof.
func inspectOpenCodexRollout(string) string { return "unknown" }
