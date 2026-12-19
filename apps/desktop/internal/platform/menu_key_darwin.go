//go:build darwin && cgo

package platform

/*
#cgo LDFLAGS: -framework Cocoa
#include <stdbool.h>

bool HearthMenuKey(bool *repeated);
*/
import "C"

// MenuKey reports whether a key press, not a click, chose the menu item whose
// action is running, and whether the key is held down.
func MenuKey() (pressed, repeated bool) {
	var held C.bool
	pressed = bool(C.HearthMenuKey(&held))
	return pressed, bool(held)
}
