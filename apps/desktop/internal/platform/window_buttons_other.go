//go:build !darwin || !cgo

package platform

// SetWindowButtonsHidden does nothing: only macOS lets Hearth hide
// the window buttons.
func SetWindowButtonsHidden(uintptr, bool) {}
