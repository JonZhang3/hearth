package runtime

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

// processCandidates lists the running processes with program in their command
// names, so the session file check only asks lsof about those. Reading the process
// table takes a few milliseconds; a full lsof scan takes over a hundred.
func processCandidates(program string) ([]int, bool) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, false
	}
	var pids []int
	for _, proc := range procs {
		name := unix.ByteSliceToString(proc.Proc.P_comm[:])
		if strings.Contains(strings.ToLower(name), program) {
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

// processArguments reads a process's executable path and argv.
func processArguments(pid int) (string, []string) {
	path, args, _ := processStart(pid)
	return path, args
}

// processEnvironment reads the environment a process of this user started with.
func processEnvironment(pid int) []string {
	_, _, environment := processStart(pid)
	return environment
}

// processStart reads KERN_PROCARGS2: argc, the NUL-terminated path, padding
// NULs, argc NUL-terminated arguments, then the environment and an empty
// string.
func processStart(pid int) (path string, args, environment []string) {
	raw, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(raw) < 4 {
		return "", nil, nil
	}
	argc := int(binary.LittleEndian.Uint32(raw[:4]))
	name, rest, ok := bytes.Cut(raw[4:], []byte{0})
	if !ok {
		return "", nil, nil
	}
	values := strings.Split(string(bytes.TrimLeft(rest, "\x00")), "\x00")
	argc = min(argc, len(values))
	args, environment = values[:argc], values[argc:]
	if end := slices.Index(environment, ""); end >= 0 {
		environment = environment[:end]
	}
	return string(name), args, environment
}

// inspectOpenSessionFile is unavailable here; the session file check uses lsof.
func inspectOpenSessionFile(string, string) string { return "unknown" }
