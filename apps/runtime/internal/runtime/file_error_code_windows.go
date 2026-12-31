package runtime

import (
	"errors"

	"golang.org/x/sys/windows"
)

// fileErrorCode names a file failure by its number, because Windows can word
// its messages in the language of the system.
func fileErrorCode(err error) string {
	var number windows.Errno
	if !errors.As(err, &number) {
		return ""
	}
	switch number {
	case windows.ERROR_SHARING_VIOLATION, windows.ERROR_LOCK_VIOLATION:
		return "FILE_IN_USE"
	case windows.ERROR_INVALID_NAME:
		return "FILE_NAME_INVALID"
	case windows.ERROR_ACCESS_DENIED:
		return "EACCES"
	case windows.ERROR_DISK_FULL:
		return "ENOSPC"
	}
	return ""
}
