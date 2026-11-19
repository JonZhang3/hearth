//go:build windows

package mcphost

import (
	"os"

	"golang.org/x/sys/windows"
)

func inheritedMcpFile(fd uintptr, name string) *os.File {
	_ = windows.SetHandleInformation(windows.Handle(fd), windows.HANDLE_FLAG_INHERIT, 0)
	return os.NewFile(fd, name)
}
