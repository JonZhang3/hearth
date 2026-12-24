package platform

import (
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shellLinkClass       = windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	shellLinkInterface   = windows.GUID{Data1: 0x000214F9, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	persistFileInterface = windows.GUID{Data1: 0x0000010B, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	procCoCreateInstance = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
)

// comObject calls a COM interface by the position of its method.
type comObject struct{ methods *[8]uintptr }

const (
	comQueryInterface = 0
	comRelease        = 2
	shellLinkGetPath  = 3 // IShellLinkW
	persistFileLoad   = 5 // IPersistFile
)

func (o *comObject) call(method int, args ...uintptr) error {
	result, _, _ := syscall.SyscallN(o.methods[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	if int32(result) < 0 {
		return syscall.Errno(result)
	}
	return nil
}

// readShortcutTargets returns the programs that .lnk files start. It leaves out
// a file it cannot read, and one that starts no file, as a Store app's.
func readShortcutTargets(paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// S_FALSE, for a thread that has COM already, must be balanced as well.
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err != nil && err != syscall.Errno(windows.S_FALSE) {
		return nil
	}
	defer windows.CoUninitialize()
	const inProcess = 1 // CLSCTX_INPROC_SERVER
	var link, file *comObject
	if result, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&shellLinkClass)), 0, inProcess, uintptr(unsafe.Pointer(&shellLinkInterface)), uintptr(unsafe.Pointer(&link))); int32(result) < 0 {
		return nil
	}
	defer func() { _ = link.call(comRelease) }()
	if link.call(comQueryInterface, uintptr(unsafe.Pointer(&persistFileInterface)), uintptr(unsafe.Pointer(&file))) != nil {
		return nil
	}
	defer func() { _ = file.call(comRelease) }()
	var targets []string
	for _, path := range paths {
		name, err := windows.UTF16PtrFromString(path)
		if err != nil {
			continue
		}
		var target [windows.MAX_LONG_PATH]uint16
		if file.call(persistFileLoad, uintptr(unsafe.Pointer(name)), 0) != nil ||
			link.call(shellLinkGetPath, uintptr(unsafe.Pointer(&target[0])), uintptr(len(target)), 0, 0) != nil {
			continue
		}
		if value := windows.UTF16ToString(target[:]); value != "" {
			targets = append(targets, value)
		}
	}
	return targets
}
