package platform

import (
	"encoding/binary"
	"errors"
	"golang.org/x/sys/windows"
	"unsafe"
)

var fileClipboardUser = windows.NewLazySystemDLL("user32.dll")
var fileClipboardKernel = windows.NewLazySystemDLL("kernel32.dll")

// CopyNativeFile transfers a Unicode CF_HDROP allocation to the system clipboard.
func CopyNativeFile(path string) error {
	words, err := windows.UTF16FromString(path)
	if err != nil {
		return err
	}
	words = append(words, 0)
	opened, _, err := fileClipboardUser.NewProc("OpenClipboard").Call(0)
	if opened == 0 {
		return err
	}
	defer fileClipboardUser.NewProc("CloseClipboard").Call()
	memory, _, err := fileClipboardKernel.NewProc("GlobalAlloc").Call(2, uintptr(20+len(words)*2))
	if memory == 0 {
		return err
	}
	owned := true
	defer func() {
		if owned {
			fileClipboardKernel.NewProc("GlobalFree").Call(memory)
		}
	}()
	pointer, _, err := fileClipboardKernel.NewProc("GlobalLock").Call(memory)
	if pointer == 0 {
		return err
	}
	raw := unsafe.Slice((*byte)(unsafe.Pointer(pointer)), 20+len(words)*2)
	clear(raw)
	binary.LittleEndian.PutUint32(raw, 20)
	binary.LittleEndian.PutUint32(raw[16:], 1)
	for i, w := range words {
		binary.LittleEndian.PutUint16(raw[20+i*2:], w)
	}
	fileClipboardKernel.NewProc("GlobalUnlock").Call(memory)
	empty, _, err := fileClipboardUser.NewProc("EmptyClipboard").Call()
	if empty == 0 {
		return err
	}
	result, _, err := fileClipboardUser.NewProc("SetClipboardData").Call(15, memory)
	if result == 0 {
		if err == nil {
			return errors.New("Could not copy file")
		}
		return err
	}
	owned = false
	return nil
}
