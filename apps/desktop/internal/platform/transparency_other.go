//go:build !linux

package platform

// TransparentWindows reports whether the desktop shows what is behind a
// transparent window, and whether windows know where they are on it.
func TransparentWindows() (supported, placed bool) { return true, true }
