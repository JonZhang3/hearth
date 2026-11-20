package runtime

import (
	"errors"

	"golang.org/x/sys/unix"
)

func publishSQLiteDatabase(staged, path string) error {
	err := unix.RenamexNp(staged, path, unix.RENAME_EXCL)
	if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.ENOSYS) {
		return errors.ErrUnsupported
	}
	return err
}
