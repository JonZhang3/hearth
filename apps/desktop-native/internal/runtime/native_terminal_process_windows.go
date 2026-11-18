package runtime

import (
	"context"
	"errors"
	"unsafe"

	"github.com/egoist/mygo/plugins/terminal"
	"golang.org/x/sys/windows"
)

func nativeTerminalProcessDirectory(context.Context, int) string { return "" }

func signalNativeTerminalProcess(_ context.Context, term *terminal.Terminal, name string) error {
	if name != "interrupt" || term.ProcessID() <= 0 {
		return errors.New("terminal signal is unavailable")
	}
	term.Send([]byte{3})
	return nil
}

// ConPTY has no Unix foreground process group. A descendant of the shell
// requires confirmation, matching the Electron Runtime on Windows.
func inspectNativeTerminalProcess(ctx context.Context, pid int) (string, bool) {
	if pid <= 0 {
		return "", false
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return "", true
	}
	defer func() { _ = windows.CloseHandle(snapshot) }()
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	var name string
	foundChild := false
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if ctx.Err() != nil {
			return "", true
		}
		if entry.ProcessID == uint32(pid) {
			name = windows.UTF16ToString(entry.ExeFile[:])
		}
		if entry.ParentProcessID == uint32(pid) {
			foundChild = true
		}
	}
	return name, foundChild || name == "" || err != windows.ERROR_NO_MORE_FILES
}
