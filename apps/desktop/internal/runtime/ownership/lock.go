// Package ownership prevents separate Runtime processes from controlling the same data root.
package ownership

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

var ErrInUse = errors.New("Runtime data directory is already in use")

// Lock owns a persistent lock file. Never unlink this file: another process may
// already hold its inode, and replacing it would create a second independent lock.
type Lock struct {
	file *os.File
	once sync.Once
	err  error
}

// Acquire takes a non-blocking operating-system lock before storage or Providers
// are opened. Process exit releases ownership without stale PID-file recovery.
func Acquire(path string) (*Lock, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("data root must be absolute")
	}
	if err := os.MkdirAll(path, 0700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	file, err := root.OpenFile(".runtime.lock", os.O_CREATE|os.O_RDWR|lockOpenFlags, 0600)
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			_ = file.Close()
		}
	}()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("Runtime lock must be a regular file")
	}
	if err := acquireFile(file); err != nil {
		return nil, err
	}
	success = true
	return &Lock{file: file}, nil
}

// Close releases ownership only after execution and storage have shut down.
func (l *Lock) Close() error {
	l.once.Do(func() { l.err = errors.Join(releaseFile(l.file), l.file.Close()) })
	return l.err
}
