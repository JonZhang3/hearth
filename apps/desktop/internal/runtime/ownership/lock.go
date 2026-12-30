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

const lockName = ".runtime.lock"

// temporaryAttempts bounds how often AcquireTemporary starts over. Each time,
// another owner must have released the same lock in between.
const temporaryAttempts = 10

// Lock owns a lock file. The file of Acquire is persistent and must never be
// unlinked: another process may already hold its inode, and replacing it would
// create a second independent lock. AcquireTemporary allows for that.
type Lock struct {
	file *os.File
	// temporary is the directory to remove on Close, or empty.
	temporary string
	once      sync.Once
	err       error
}

// Acquire takes a non-blocking operating-system lock before storage or Providers
// are opened. Process exit releases ownership without stale PID-file recovery.
// The lock file stays in path for good.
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
	file, err := root.OpenFile(lockName, os.O_CREATE|os.O_RDWR|lockOpenFlags, 0600)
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

// AcquireTemporary is Acquire for a path that holds nothing but its lock: Close
// removes both. Everyone who locks the same path must use it. The owner unlinks
// the file while holding it, so a lock counts only if its file is still the one
// at path. Otherwise a former owner removed it after it was opened here, and a
// third process may already own its replacement.
func AcquireTemporary(path string) (*Lock, error) {
	err := ErrInUse
	for range temporaryAttempts {
		var lock *Lock
		if lock, err = Acquire(path); err == nil {
			if lock.current(path) {
				lock.temporary = path
				return lock, nil
			}
			_ = lock.Close()
			err = ErrInUse
			continue
		}
		if errors.Is(err, ErrInUse) {
			return nil, err
		}
		// The directory can disappear at any step of opening the file, which
		// systems report in different ways. A lasting failure repeats itself.
	}
	return nil, err
}

// current tells whether the locked file is the one path names now.
func (l *Lock) current(path string) bool {
	held, err := l.file.Stat()
	if err != nil {
		return false
	}
	named, err := os.Lstat(filepath.Join(path, lockName))
	return err == nil && os.SameFile(held, named)
}

// Close releases ownership only after execution and storage have shut down.
// Failing to remove a temporary lock is no error: the file left behind is free
// and can be locked again.
func (l *Lock) Close() error {
	l.once.Do(func() {
		// Unlink before releasing: afterwards the file may have a new owner.
		if l.temporary != "" && l.current(l.temporary) {
			// Root removes an open file at once on Windows too.
			if root, err := os.OpenRoot(l.temporary); err == nil {
				_ = root.Remove(lockName)
				_ = root.Close()
			}
		}
		l.err = errors.Join(releaseFile(l.file), l.file.Close())
		if l.temporary != "" {
			// Fails, as it should, when a new owner has put its file there.
			_ = os.Remove(l.temporary)
		}
	})
	return l.err
}
