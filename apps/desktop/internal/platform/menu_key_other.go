//go:build !darwin || !cgo

package platform

// MenuKey reports a key press that chose a menu item; only macOS tells it
// from a click.
func MenuKey() (pressed, repeated bool) { return false, false }
