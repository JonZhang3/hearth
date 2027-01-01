//go:build !windows

package remotecontrol

import (
	"runtime"
	"syscall"

	"golang.org/x/sys/unix"
)

// shareSearchPort lets the Runtimes of several users hear the same searches.
func shareSearchPort(_, _ string, raw syscall.RawConn) error {
	option := unix.SO_REUSEADDR
	if runtime.GOOS == "darwin" {
		option = unix.SO_REUSEPORT // There the other one shares no broadcasts.
	}
	var failure error
	err := raw.Control(func(socket uintptr) {
		failure = unix.SetsockoptInt(int(socket), unix.SOL_SOCKET, option, 1)
	})
	if err != nil {
		return err
	}
	return failure
}
