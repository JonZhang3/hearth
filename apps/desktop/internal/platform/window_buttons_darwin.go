//go:build darwin && cgo

package platform

/*
#cgo LDFLAGS: -framework Cocoa
#include <stdbool.h>
#include <stdint.h>

void HearthSetWindowButtonsHidden(uintptr_t handle, bool hidden);
*/
import "C"

// SetWindowButtonsHidden hides or shows the close, minimize and zoom buttons
// of the NSWindow handle, while something covers its title bar.
func SetWindowButtonsHidden(handle uintptr, hidden bool) {
	if handle != 0 {
		C.HearthSetWindowButtonsHidden(C.uintptr_t(handle), C.bool(hidden))
	}
}
