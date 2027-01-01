//go:build !windows

package runtime

func storePlaceholder(string) bool { return false }
