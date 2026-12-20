package runtime

import "golang.org/x/sys/unix"

// cloneFile copies a file without copying its content: the two share blocks
// until either changes. It fails where the file system cannot.
func cloneFile(source, target string) error {
	return unix.Clonefile(source, target, unix.CLONE_NOFOLLOW)
}
