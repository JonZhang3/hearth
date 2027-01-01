//go:build !darwin

package runtime

// systemMemoryPressure has no portable signal here; idle processes rely on
// their limit and timeout alone.
func systemMemoryPressure() bool { return false }
