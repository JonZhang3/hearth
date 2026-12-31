//go:build !windows

package runtime

import "os"

func createAccountLink(target, link string) error { return os.Symlink(target, link) }
