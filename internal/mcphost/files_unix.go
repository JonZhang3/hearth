//go:build unix

package mcphost

import (
	"os"
	"syscall"
)

func inheritedMcpFile(fd uintptr, name string) *os.File {
	syscall.CloseOnExec(int(fd))
	// Pollable pipes allow the Runtime to stop waiting on an unavailable
	// credential store without leaving locks held forever.
	_ = syscall.SetNonblock(int(fd), true)
	return os.NewFile(fd, name)
}
