package runtime

import (
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// processCandidates is unavailable here; Windows names a file's processes.
func processCandidates(string) ([]int, bool) { return nil, false }

// inspectOpenSessionFile tells whether a process that this Runtime did not start,
// with program in its name, has the session file open. It is "unknown" where Windows does not say,
// such as on a network drive.
func inspectOpenSessionFile(path, program string) string {
	var users []int
	var rows []processRow
	var err error
	listed := false
	own := ownProvidersDuring(func() {
		if users, err = fileProcesses(path); err == nil && len(users) > 0 {
			rows, listed = processTable()
		}
	})
	if err != nil {
		return "unknown"
	}
	if len(users) == 0 {
		return "available"
	}
	if !listed {
		return "unknown"
	}
	// npm starts Codex from a Node process, which is the one Hearth knows.
	for _, row := range processesOutside(rows, func(pid int) bool { return own[pid] }) {
		if slices.Contains(users, row.pid) && strings.Contains(executableName(row.exe), program) {
			return "occupied"
		}
	}
	return "available"
}

// fileProcesses lists the processes that have the file at path open.
func fileProcesses(path string) ([]int, error) {
	// FileProcessIdsUsingFileInformation of FILE_INFORMATION_CLASS.
	const fileProcessIDs = 47
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	// Reading attributes only works whatever the other processes share.
	file, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = windows.CloseHandle(file) }()
	for size := 64; ; size *= 2 {
		// FILE_PROCESS_IDS_USING_FILE_INFORMATION: a 32-bit count, then the PIDs.
		list := make([]uintptr, 1+size)
		var status windows.IO_STATUS_BLOCK
		err := windows.NtQueryInformationFile(file, &status, (*byte)(unsafe.Pointer(&list[0])), uint32(len(list))*uint32(unsafe.Sizeof(list[0])), fileProcessIDs)
		if err == windows.STATUS_INFO_LENGTH_MISMATCH && size < 1<<16 {
			continue
		}
		if err != nil {
			return nil, err
		}
		pids := make([]int, *(*uint32)(unsafe.Pointer(&list[0])))
		for i := range pids {
			pids[i] = int(list[1+i])
		}
		return pids, nil
	}
}
