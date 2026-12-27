package ownership

import (
	"os"
	"syscall"
	"unsafe"
)

const lockOpenFlags = 0

var lockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")

func acquireFile(file *os.File) error {
	// Exclusive, fail immediately, first byte. Locking beyond EOF is supported.
	var overlapped syscall.Overlapped
	result, _, err := lockFileEx.Call(file.Fd(), 3, 0, 1, 0, uintptr(unsafe.Pointer(&overlapped)))
	if result != 0 {
		return nil
	}
	if err == syscall.Errno(33) {
		return ErrInUse
	} // ERROR_LOCK_VIOLATION
	return err
}

// releaseFile leaves the release to Close: children do not inherit the handle.
func releaseFile(*os.File) error { return nil }
