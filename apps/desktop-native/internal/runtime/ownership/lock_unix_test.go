//go:build darwin || linux

package ownership

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Workspace aliases must not bypass ownership of the same Runtime data directory.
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
