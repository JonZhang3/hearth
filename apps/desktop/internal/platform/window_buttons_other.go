//go:build !darwin || !cgo

package platform

// SetWindowButtonsHidden does nothing: only macOS draws its window buttons
// over the content of Hearth's window.
func SetWindowButtonsHidden(uintptr, bool) {}
