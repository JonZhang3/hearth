//go:build !windows

package runtime

// fileErrorCode is empty where the system's messages are always in English.
func fileErrorCode(error) string { return "" }
