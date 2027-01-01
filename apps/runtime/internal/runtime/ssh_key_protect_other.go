//go:build !windows

package runtime

import "os"

// protectManagedKeys leaves the directory of a private key to its user alone.
func protectManagedKeys(dir string) error { return os.Chmod(dir, 0700) }
