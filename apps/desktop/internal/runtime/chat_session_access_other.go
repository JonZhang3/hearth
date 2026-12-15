//go:build !darwin

package runtime

// codexProcessCandidates is unavailable here; the rollout check scans with lsof.
func codexProcessCandidates() ([]int, bool) { return nil, false }
