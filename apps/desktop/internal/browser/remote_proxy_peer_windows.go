package browser

import (
	"encoding/binary"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const tcpTableOwnerPIDConnections = 4

var procGetExtendedTcpTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

// browserSocket asks Windows which process owns the connection.
func browserSocket(from, to int) bool {
	size := uint32(64 << 10)
	for range 4 {
		table := make([]byte, size)
		status, _, _ := procGetExtendedTcpTable.Call(uintptr(unsafe.Pointer(&table[0])), uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, tcpTableOwnerPIDConnections, 0)
		if windows.Errno(status) == windows.ERROR_INSUFFICIENT_BUFFER {
			continue
		}
		if status != 0 {
			return false
		}
		// MIB_TCPROW_OWNER_PID: state, local address and port, remote address
		// and port, process. Ports are in network order.
		const rowSize = 24
		rows := table[4:]
		for range binary.LittleEndian.Uint32(table) {
			if len(rows) < rowSize {
				return false
			}
			if int(binary.BigEndian.Uint16(rows[8:])) == from && int(binary.BigEndian.Uint16(rows[16:])) == to {
				pid := binary.LittleEndian.Uint32(rows[20:])
				return int(pid) == os.Getpid() || strings.EqualFold(processImage(pid), helperPath())
			}
			rows = rows[rowSize:]
		}
		return false
	}
	return false
}

func processImage(pid uint32) string {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer func() { _ = windows.CloseHandle(process) }()
	buffer := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(buffer))
	if windows.QueryFullProcessImageName(process, 0, &buffer[0], &size) != nil {
		return ""
	}
	return windows.UTF16ToString(buffer[:size])
}
