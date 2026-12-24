package platform

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shellLinkClass       = windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	shellLinkInterface   = windows.GUID{Data1: 0x000214F9, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	persistFileInterface = windows.GUID{Data1: 0x0000010B, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	procCoCreateInstance = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
)

const (
	shellLinkGetPath = 3 // IShellLinkW
	persistFileLoad  = 5 // IPersistFile
)

// readShortcutTargets returns the programs that .lnk files start. It leaves out
// a file it cannot read, and one that starts no file, as a Store app's.
func readShortcutTargets(paths []string) []string {
	var targets []string
	_ = withCOM(func() error {
		const inProcess = 1 // CLSCTX_INPROC_SERVER
		var link *comObject
		result, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&shellLinkClass)), 0, inProcess, uintptr(unsafe.Pointer(&shellLinkInterface)), uintptr(unsafe.Pointer(&link)))
		if err := comResult(result); err != nil {
			return err
		}
		defer link.release()
		file, err := link.as(&persistFileInterface)
		if err != nil {
			return err
		}
		defer file.release()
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
		return nil
	})
	return targets
}
