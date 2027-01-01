package processes

import (
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// consoleCloseGrace lets programs handle the close of their console. It is
// longer than the PTY gives its own process, and shorter than callers wait for
// a Terminal to stop.
const consoleCloseGrace = 3 * time.Second

// HoldConsole finds the console of a Terminal's process, and must be called
// before that console closes. The function it returns, nil without a console,
// waits for the closed console to end and ends the programs that stay in it: one
// that is just starting can miss the close. Programs that left the console, as
// windowed ones do, go on.
func HoldConsole(pid int) func() {
	if pid <= 0 {
		return nil
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return nil
	}
	hostID := consoleHost(process)
	_ = windows.CloseHandle(process)
	if hostID == 0 {
		return nil
	}
	// The open handle also keeps the host's ID from being used again.
	host, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, hostID)
	if err != nil {
		return nil
	}
	// A pseudo console's host is a child of the process that created it. Any
	// other host means that pid has exited and names a stranger's process.
	var basic windows.PROCESS_BASIC_INFORMATION
	if windows.NtQueryInformationProcess(host, windows.ProcessBasicInformation, unsafe.Pointer(&basic), uint32(unsafe.Sizeof(basic)), nil) != nil ||
		basic.InheritedFromUniqueProcessId != uintptr(os.Getpid()) {
		_ = windows.CloseHandle(host)
		return nil
	}
	return func() {
		defer func() { _ = windows.CloseHandle(host) }()
		// The host ends with the last program of its closed console.
		wait := consoleCloseGrace
		for range 10 {
			if event, _ := windows.WaitForSingleObject(host, uint32(wait.Milliseconds())); event != uint32(windows.WAIT_TIMEOUT) {
				return
			}
			// One of them may start another meanwhile, so look again.
			endConsolePrograms(hostID)
			wait = 100 * time.Millisecond
		}
	}
}

// endConsolePrograms ends every process attached to the console of hostID.
func endConsolePrograms(hostID uint32) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer func() { _ = windows.CloseHandle(snapshot) }()
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if entry.ProcessID == hostID {
			continue
		}
		process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE, false, entry.ProcessID)
		if err != nil {
			continue
		}
		if consoleHost(process) == hostID {
			_ = windows.TerminateProcess(process, 1)
		}
		_ = windows.CloseHandle(process)
	}
}

// consoleHost returns the ID of the process that hosts the console of process,
// or 0 if it has none.
func consoleHost(process windows.Handle) uint32 {
	var host uintptr
	if windows.NtQueryInformationProcess(process, windows.ProcessConsoleHostProcess, unsafe.Pointer(&host), uint32(unsafe.Sizeof(host)), nil) != nil {
		return 0
	}
	return uint32(host &^ 3) // The two low bits are flags.
}
