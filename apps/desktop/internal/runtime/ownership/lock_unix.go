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

// releaseFile unlocks explicitly, because closing alone is not enough: a child
// process being started holds a copy of the descriptor, and with it the lock,
// until its exec.
func releaseFile(file *os.File) error {
	return syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
}
