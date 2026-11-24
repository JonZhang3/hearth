package runtime

import (
	"strings"

	"golang.org/x/sys/unix"
)

// codexProcessCandidates lists the running processes whose command names
// Codex, so the rollout check only asks lsof about those. Reading the process
// table takes a few milliseconds; a full lsof scan takes over a hundred.
func codexProcessCandidates() ([]int, bool) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, false
	}
	var pids []int
	for _, proc := range procs {
		name := unix.ByteSliceToString(proc.Proc.P_comm[:])
		if strings.Contains(strings.ToLower(name), "codex") {
			pids = append(pids, int(proc.Proc.P_pid))
		}
	}
	return pids, true
}
