package ownership

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestOwnershipChild(t *testing.T) {
	path := os.Getenv("HEARTH_OWNERSHIP_TEST_ROOT")
	if path == "" {
		return
	}
	lock, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	fmt.Println("owned")
	_, _ = io.Copy(io.Discard, os.Stdin)
}

// requireInUse fails unless another owner holds path.
func requireInUse(t *testing.T, path, failure string) {
	t.Helper()
	lock, err := Acquire(path)
	if lock != nil {
		_ = lock.Close()
	}
	if !errors.Is(err, ErrInUse) {
		t.Fatal(failure, err)
	}
}

// Multiple runtimes must never own the same history, including through a path
// alias. Releasing ownership must not replace the lock inode another process sees.
func TestExclusiveOwnershipAndReopen(t *testing.T) {
	path := t.TempDir()
	first, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Close() }()
	for _, candidate := range []string{path, filepath.Join(path, ".")} {
		requireInUse(t, candidate, "duplicate Runtime accepted")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = second.Close() }()
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	requireInUse(t, path, "old owner's repeated Close released new owner")
}

// A crash must release kernel ownership without deleting a stale file or relying
// on a PID that may already identify an unrelated process.
func TestProcessDeathReleasesOwnership(t *testing.T) {
	path := t.TempDir()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, executable, "-test.run=^TestOwnershipChild$")
	command.Env = append(os.Environ(), "HEARTH_OWNERSHIP_TEST_ROOT="+path)
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = input.Close() }()
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	command.Stderr = os.Stderr
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill(); _ = command.Wait() })
	line, err := bufio.NewReader(output).ReadString('\n')
	if err != nil || line != "owned\n" {
		t.Fatalf("child owner missing: %q %v", line, err)
	}
	requireInUse(t, path, "concurrent processes acquired same root")
	if err := command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = command.Wait()
	next, err := Acquire(path)
	if err != nil {
		t.Fatal("crash left permanent ownership", err)
	}
	defer func() { _ = next.Close() }()
}

// Removing a lock on Close must never let two owners in: one that opened the
// file just before it was unlinked, and one that created its replacement.
func TestTemporaryLockStaysExclusiveWhileRemoved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session")
	var owners, acquired atomic.Int32
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			for range 500 {
				lock, err := AcquireTemporary(path)
				if errors.Is(err, ErrInUse) {
					continue
				}
				if err != nil {
					t.Error(err)
					return
				}
				acquired.Add(1)
				if owners.Add(1) != 1 {
					t.Error("two owners at once")
				}
				// Long enough for a second owner to show up.
				time.Sleep(50 * time.Microsecond)
				owners.Add(-1)
				if err := lock.Close(); err != nil {
					t.Error(err)
				}
			}
		})
	}
	group.Wait()
	if acquired.Load() == 0 {
		t.Fatal("no owner got the lock")
	}
	// A last owner clears what a crash or a contended Close left.
	lock, err := AcquireTemporary(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("closed lock was kept", err)
	}
}
