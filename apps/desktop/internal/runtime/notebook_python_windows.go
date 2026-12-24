package runtime

import (
	"encoding/binary"
	"strings"

	"golang.org/x/sys/windows"
)

// storePlaceholder reports a python.exe or python3.exe that Windows puts on PATH
// itself. It is no Python: it only names the Microsoft Store, and it stays when
// a Python is installed that brings no python3.
func storePlaceholder(path string) bool {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	file, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(file) }()
	data := make([]byte, windows.MAXIMUM_REPARSE_DATA_BUFFER_SIZE)
	var size uint32
	if windows.DeviceIoControl(file, windows.FSCTL_GET_REPARSE_POINT, nil, 0, &data[0], uint32(len(data)), &size, nil) != nil {
		return false
	}
	// An app alias: tag, length and version, then the package it belongs to. A
	// Python from the Store has one too, of its own package.
	const tagAppExecLink, header = 0x8000001B, 12
	if size < header || binary.LittleEndian.Uint32(data) != tagAppExecLink {
		return false
	}
	units := make([]uint16, 0, (size-header)/2)
	for i := uint32(header); i+1 < size; i += 2 {
		units = append(units, binary.LittleEndian.Uint16(data[i:]))
	}
	return strings.HasPrefix(windows.UTF16ToString(units), "Microsoft.DesktopAppInstaller_")
}
