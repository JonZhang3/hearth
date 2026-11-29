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
		second, err := Acquire(candidate)
		if second != nil {
			_ = second.Close()
		}
		if !errors.Is(err, ErrInUse) {
			t.Fatalf("duplicate Runtime accepted: %v", err)
		}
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
	third, err := Acquire(path)
	if third != nil {
		_ = third.Close()
	}
	if !errors.Is(err, ErrInUse) {
		t.Fatal("old owner's repeated Close released new owner", err)
	}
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
	duplicate, err := Acquire(path)
	if duplicate != nil {
		_ = duplicate.Close()
	}
	if !errors.Is(err, ErrInUse) {
		t.Fatal("concurrent processes acquired same root", err)
	}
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
