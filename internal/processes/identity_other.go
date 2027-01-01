//go:build !darwin

package processes

// ChildStartMicros is required only on hosts with the native CEF bridge.
func ChildStartMicros(int, int) int64 { return 0 }

// StartMicros is unavailable here; callers treat zero as unknown.
func StartMicros(int) (int64, int) { return 0, 0 }
