package platform

import (
	"os"
	"os/exec"

	"golang.org/x/sys/windows"
)

var allowSetForegroundWindow = windows.NewLazySystemDLL("user32.dll").NewProc("AllowSetForegroundWindow")

// RunAnotherInstance starts this program once more, beside this process, and
// returns when the new one has ended. The click that asked for it lets this
// process come to the front, which it passes on: the new window would open
// behind the one in front.
func RunAnotherInstance(arguments []string) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	const anyProcess = ^uintptr(0) // ASFW_ANY
	_, _, _ = allowSetForegroundWindow.Call(anyProcess)
	return exec.Command(executable, arguments...).Run()
}
