package remotecontrol

import (
	"syscall"

	"golang.org/x/sys/windows"
)

// shareSearchPort lets the Runtimes of several users hear the same searches.
func shareSearchPort(_, _ string, raw syscall.RawConn) error {
	var failure error
	err := raw.Control(func(socket uintptr) {
		failure = windows.SetsockoptInt(windows.Handle(socket), windows.SOL_SOCKET, windows.SO_REUSEADDR, 1)
	})
	if err != nil {
		return err
	}
	return failure
}
