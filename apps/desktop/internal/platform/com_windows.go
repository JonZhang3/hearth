package platform

import (
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// comObject calls a COM or Windows Runtime interface by the position of its
// method. Its owner must release it.
type comObject struct{ methods *[16]uintptr }

const (
	comQueryInterface = 0
	comRelease        = 2
)

// Arguments that point to Go values stay where they are until it returns.
//
//go:uintptrescapes
func (o *comObject) call(method int, args ...uintptr) error {
	result, _, _ := syscall.SyscallN(o.methods[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return comResult(result)
}

func (o *comObject) release() { _ = o.call(comRelease) }

// as returns another interface of the same object.
func (o *comObject) as(id *windows.GUID) (*comObject, error) {
	var other *comObject
	err := o.call(comQueryInterface, uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(&other)))
	return other, err
}

func comResult(result uintptr) error {
	if int32(result) < 0 {
		return syscall.Errno(uint32(result))
	}
	return nil
}

// withCOM runs work on a thread that may use COM and the Windows Runtime.
func withCOM(work func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// S_FALSE, for a thread that has COM already, must be balanced as well.
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil && err != syscall.Errno(windows.S_FALSE) {
		return err
	}
	defer windows.CoUninitialize()
	return work()
}
