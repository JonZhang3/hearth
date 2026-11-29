package runtime

import (
	"bytes"
	"encoding/binary"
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

// processTable lists every process with its executable path and argv.
// Reading the kernel's tables in process takes a few milliseconds; starting
// ps takes about fifty.
func processTable() ([]processRow, bool) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, false
	}
	rows := make([]processRow, 0, len(procs))
	for _, proc := range procs {
		row := processRow{pid: int(proc.Proc.P_pid), ppid: int(proc.Eproc.Ppid)}
		row.exe, row.args = processArguments(row.pid)
		if row.exe == "" {
			// Without its arguments (another user's process) ps shows the name.
			row.exe = unix.ByteSliceToString(proc.Proc.P_comm[:])
			row.args = []string{row.exe}
		}
		rows = append(rows, row)
	}
	return rows, true
}

// processArguments reads a process's executable path and argv from
// KERN_PROCARGS2: argc, the NUL-terminated path, padding NULs, then argc
// NUL-terminated arguments.
func processArguments(pid int) (string, []string) {
	raw, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(raw) < 4 {
		return "", nil
	}
	argc := int(binary.LittleEndian.Uint32(raw[:4]))
	path, rest, ok := bytes.Cut(raw[4:], []byte{0})
	if !ok {
		return "", nil
	}
	args := strings.Split(string(bytes.TrimLeft(rest, "\x00")), "\x00")
	return string(path), args[:min(argc, len(args))]
}
