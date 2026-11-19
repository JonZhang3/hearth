//go:build !darwin

package processes

// ChildStartMicros is required only on hosts with the native CEF bridge.
func ChildStartMicros(int, int) int64 { return 0 }
