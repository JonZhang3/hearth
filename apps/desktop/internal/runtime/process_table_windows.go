package runtime

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"strings"
	"unsafe"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/processes"
	"golang.org/x/sys/windows"
)

var procGetExtendedTcpTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

// processTable lists every process with its executable path. Windows keeps
// a parent's PID after the parent exits and may give that PID to a later
// process, so a parent counts only when it is known to have started first.
// The table carries no argv; listenerArguments reads it where needed.
func processTable() ([]processRow, bool) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, false
	}
	defer func() { _ = windows.CloseHandle(snapshot) }()
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	if err := windows.Process32First(snapshot, &entry); err != nil {
		return nil, false
	}
	var rows []processRow
	starts := map[int]int64{}
	for {
		row := processRow{pid: int(entry.ProcessID), ppid: int(entry.ParentProcessID)}
		row.exe, starts[row.pid] = windowsProcessImage(entry.ProcessID)
		if row.exe == "" {
			row.exe = windows.UTF16ToString(entry.ExeFile[:])
		}
		row.args = []string{row.exe}
		rows = append(rows, row)
		if err := windows.Process32Next(snapshot, &entry); err != nil {
			break
		}
	}
	dropUnconfirmedParents(rows, starts)
	return rows, true
}

// dropUnconfirmedParents clears each parent not known to have started before
// its child. A process that hides its start, as the system's do, could
// otherwise close a loop of parents that whoever follows them never leaves.
func dropUnconfirmedParents(rows []processRow, starts map[int]int64) {
	for i, row := range rows {
		child, parent := starts[row.pid], starts[row.ppid]
		if child == 0 || parent == 0 || parent > child {
			rows[i].ppid = 0
		}
	}
}

// windowsProcessImage returns a process's executable path and start time,
// or what of them the process lets this user read.
func windowsProcessImage(pid uint32) (string, int64) {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", 0
	}
	defer func() { _ = windows.CloseHandle(process) }()
	var created, exited, kernel, user windows.Filetime
	start := int64(0)
	if windows.GetProcessTimes(process, &created, &exited, &kernel, &user) == nil {
		start = created.Nanoseconds() / 1000
	}
	buffer := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(buffer))
	if windows.QueryFullProcessImageName(process, 0, &buffer[0], &size) != nil {
		return "", start
	}
	return windows.UTF16ToString(buffer[:size]), start
}

// listeningSockets reads the listening TCP sockets of both address families
// with their owning processes.
func listeningSockets(context.Context) ([]webListener, error) {
	const tcpTableOwnerPIDListener = 3
	var listeners []webListener
	for _, family := range []uint32{windows.AF_INET, windows.AF_INET6} {
		table, err := windowsTCPTable(family, tcpTableOwnerPIDListener)
		if err != nil {
			return nil, err
		}
		listeners = append(listeners, parseWindowsListeners(table, family == windows.AF_INET6)...)
	}
	return listeners, nil
}

// windowsTCPTable fetches a TCP table, growing the buffer while sockets open
// between asking its size and reading it.
func windowsTCPTable(family uint32, class uintptr) ([]byte, error) {
	size := uint32(16 << 10)
	for range 4 {
		buffer := make([]byte, size)
		status, _, _ := procGetExtendedTcpTable.Call(uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&size)), 0, uintptr(family), class, 0)
		switch windows.Errno(status) {
		case windows.ERROR_SUCCESS:
			return buffer[:size], nil
		case windows.ERROR_INSUFFICIENT_BUFFER:
			continue
		default:
			return nil, windows.Errno(status)
		}
	}
	return nil, errors.New("the TCP table kept growing")
}

// parseWindowsListeners reads MIB_TCPTABLE_OWNER_PID or its IPv6 form: a row
// count, then fixed rows. Addresses and ports are in network order; the port
// fills the low two bytes of its 32-bit field.
func parseWindowsListeners(table []byte, ipv6 bool) []webListener {
	if len(table) < 4 {
		return nil
	}
	count := int(binary.LittleEndian.Uint32(table))
	rowSize, address, port, pid := 24, 4, 8, 20
	if ipv6 {
		// ucLocalAddr[16], dwLocalScopeId, dwLocalPort, ucRemoteAddr[16],
		// dwRemoteScopeId, dwRemotePort, dwState, dwOwningPid.
		rowSize, address, port, pid = 56, 0, 20, 52
	}
	var listeners []webListener
	for i := range count {
		row := table[4+i*rowSize:]
		if len(row) < rowSize {
			break
		}
		var ip net.IP
		if ipv6 {
			ip = net.IP(append([]byte(nil), row[address:address+16]...))
		} else {
			ip = net.IPv4(row[address], row[address+1], row[address+2], row[address+3])
		}
		host := ip.String()
		if ip.IsUnspecified() {
			host = "*"
		}
		listeners = append(listeners, webListener{
			pid: int(binary.LittleEndian.Uint32(row[pid:])), host: host,
			port: int(binary.BigEndian.Uint16(row[port:])),
		})
	}
	return listeners
}

// processDirectories returns the working directory of each process that
// lets this user read its memory.
func processDirectories(_ context.Context, pids []int) map[int]string {
	dirs := map[int]string{}
	for _, pid := range pids {
		if dir := windowsProcessDirectory(pid); dir != "" {
			// A directory other than a drive's root ends in a separator.
			if len(dir) > 3 {
				dir = strings.TrimSuffix(dir, `\`)
			}
			dirs[pid] = dir
		}
	}
	return dirs
}

// processStartMicros returns when pid started, or zero when it is unknown.
func processStartMicros(pid int) int64 {
	_, start := windowsProcessImage(uint32(pid))
	return start
}

// listenerArguments reads a process's argv, which names the script an
// interpreter runs.
func listenerArguments(pid int) []string {
	line := processes.CommandLine(pid)
	if line == "" {
		return nil
	}
	args, err := windows.DecomposeCommandLine(line)
	if err != nil {
		return nil
	}
	return args
}

// windowsProcessDirectory reads a process's working directory from its process
// parameters, which its PEB points to.
func windowsProcessDirectory(pid int) string {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ, false, uint32(pid))
	if err != nil {
		return ""
	}
	defer func() { _ = windows.CloseHandle(process) }()
	read := func(address uintptr, into unsafe.Pointer, size uintptr) bool {
		return address != 0 && windows.ReadProcessMemory(process, address, (*byte)(into), size, nil) == nil
	}
	var basic windows.PROCESS_BASIC_INFORMATION
	if windows.NtQueryInformationProcess(process, windows.ProcessBasicInformation, unsafe.Pointer(&basic), uint32(unsafe.Sizeof(basic)), nil) != nil {
		return ""
	}
	var peb windows.PEB
	if !read(uintptr(unsafe.Pointer(basic.PebBaseAddress)), unsafe.Pointer(&peb), unsafe.Sizeof(peb)) {
		return ""
	}
	var parameters windows.RTL_USER_PROCESS_PARAMETERS
	if !read(uintptr(unsafe.Pointer(peb.ProcessParameters)), unsafe.Pointer(&parameters), unsafe.Sizeof(parameters)) {
		return ""
	}
	path := parameters.CurrentDirectory.DosPath
	if path.Length == 0 {
		return ""
	}
	buffer := make([]uint16, path.Length/2)
	if !read(uintptr(unsafe.Pointer(path.Buffer)), unsafe.Pointer(&buffer[0]), uintptr(path.Length)) {
		return ""
	}
	return windows.UTF16ToString(buffer)
}

// processEnvironment is not read on this platform.
func processEnvironment(int) []string { return nil }
