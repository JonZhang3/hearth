//go:build darwin || linux

package ownership

import (
	"errors"
	"os"
	"syscall"
)

const lockOpenFlags = syscall.O_NONBLOCK | syscall.O_NOFOLLOW

func acquireFile(file *os.File) error {
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return ErrInUse
	}
	return err
}
