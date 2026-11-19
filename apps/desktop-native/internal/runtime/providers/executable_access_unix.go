//go:build !windows

package providers

import "syscall"

// Match access(X_OK), including filesystem ACLs and the original directory
// selection behavior; discovery must not silently switch to a later PATH entry.
func providerExecutableAccess(path string) error { return syscall.Access(path, 1) }
