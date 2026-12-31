//go:build darwin || linux

package ownership

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Worktree aliases must not bypass ownership of the same Runtime data directory.
func TestDirectoryAliasSharesOwnership(t *testing.T) {
	parent := t.TempDir()
	path := filepath.Join(parent, "data")
	lock, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	alias := filepath.Join(parent, "alias")
	if err := os.Symlink(path, alias); err != nil {
		t.Fatal(err)
	}
	duplicate, err := Acquire(alias)
	if duplicate != nil {
		_ = duplicate.Close()
	}
	if !errors.Is(err, ErrInUse) {
		t.Fatal("directory alias bypassed ownership", err)
	}
}

// A process being started holds a copy of every descriptor until its exec. It must
// not keep a released lock, or the next turn of a Chat is refused as occupied.
func TestReleaseDespiteACopiedDescriptor(t *testing.T) {
	path := t.TempDir()
	lock, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	copied, err := syscall.Dup(int(lock.file.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = syscall.Close(copied) }()
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := Acquire(path)
	if err != nil {
		t.Fatal("released lock still held", err)
	}
	_ = next.Close()
}
