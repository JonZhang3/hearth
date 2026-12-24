package processes

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// readWindows takes every process from one system snapshot, which needs no
// access to the processes themselves.
func readWindows(ctx context.Context) ([]Sample, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	snapshot, err := windowsSnapshot()
	if err != nil {
		return nil, err
	}
	rows := []Sample{}
	for offset := uint32(0); ; {
		entry := (*windows.SYSTEM_PROCESS_INFORMATION)(unsafe.Pointer(&snapshot[offset]))
		// The idle process has no PID and, like some system ones, no creation time.
		if entry.UniqueProcessID != 0 && entry.CreateTime > 0 {
			cpu, memory := float64(entry.KernelTime+entry.UserTime)/1e4, float64(entry.WorkingSetSize)
			row := Sample{
				PID: int(entry.UniqueProcessID), ParentPID: int(entry.InheritedFromUniqueProcessID),
				StartedAt: strconv.FormatInt(entry.CreateTime, 10), Name: processName(entry.ImageName.String()),
				CPUMs: &cpu, Memory: &memory,
			}
			if strings.EqualFold(row.Name, "hearth-cef.exe") {
				row.RendererToken = windowsRendererToken(uint32(row.PID), entry.CreateTime)
			}
			rows = append(rows, row)
		}
		if entry.NextEntryOffset == 0 {
			break
		}
		offset += entry.NextEntryOffset
	}
	if len(rows) == 0 {
		return nil, errors.New("Process sampling returned no usable rows.")
	}
	return rows, nil
}

// windowsSnapshot grows the buffer while processes start between asking its
// size and reading it.
func windowsSnapshot() ([]byte, error) {
	size := uint32(512 << 10)
	for range 8 {
		buffer := make([]byte, size)
		var needed uint32
		err := windows.NtQuerySystemInformation(windows.SystemProcessInformation, unsafe.Pointer(&buffer[0]), size, &needed)
		if err == nil {
			return buffer, nil
		}
		if !errors.Is(err, windows.STATUS_INFO_LENGTH_MISMATCH) {
			return nil, err
		}
		size = max(size, needed) + 64<<10
	}
	return nil, errors.New("the process table kept growing")
}

// windowsRendererToken reads only the private launch switch of a CEF process,
// if pid is still the one created at the sampled time.
func windowsRendererToken(pid uint32, created int64) string {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer func() { _ = windows.CloseHandle(process) }()
	var start, exit, kernel, user windows.Filetime
	if windows.GetProcessTimes(process, &start, &exit, &kernel, &user) != nil || int64(start.HighDateTime)<<32|int64(start.LowDateTime) != created {
		return ""
	}
	for _, arg := range strings.Fields(commandLine(process)) {
		if token, ok := strings.CutPrefix(arg, "--hearth-renderer="); ok {
			return token
		}
	}
	return ""
}

// CommandLine reads the command line of pid, or nothing if it is not known.
// Unlike the memory of a process, Windows also tells it about one that runs as
// administrator.
func CommandLine(pid int) string {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return ""
	}
	defer func() { _ = windows.CloseHandle(process) }()
	return commandLine(process)
}

func commandLine(process windows.Handle) string {
	// It has at most 32767 characters and follows its header.
	buffer := make([]byte, 64<<10+int(unsafe.Sizeof(windows.NTUnicodeString{})))
	if windows.NtQueryInformationProcess(process, windows.ProcessCommandLineInformation, unsafe.Pointer(&buffer[0]), uint32(len(buffer)), nil) != nil {
		return ""
	}
	return (*windows.NTUnicodeString)(unsafe.Pointer(&buffer[0])).String()
}
