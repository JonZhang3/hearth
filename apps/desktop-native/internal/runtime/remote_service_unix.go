//go:build !windows

package runtime

import (
	"errors"
	"golang.org/x/sys/unix"
	"os"
	"syscall"
)

func checkRemotePrivatePath(path string, directory bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || info.IsDir() != directory || info.Mode().Perm()&0077 != 0 {
		return errors.New("remote service path must be private and cannot be a symbolic link")
	}
	if !directory && !info.Mode().IsRegular() {
		return errors.New("invalid remote service file")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Getuid() {
		return errors.New("remote service path belongs to another user")
	}
	return nil
}
func lockRemoteService(path string) (func(), error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := checkRemotePrivatePath(path, false); err != nil {
		_ = file.Close()
		return nil, err
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = file.Close()
		return nil, errors.New("remote service is already running")
	}
	return func() { _ = unix.Flock(int(file.Fd()), unix.LOCK_UN); _ = file.Close() }, nil
}
