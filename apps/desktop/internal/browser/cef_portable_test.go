//go:build (windows && (amd64 || arm64)) || (linux && (amd64 || arm64))

package browser

import (
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"
)

// A browser host that hangs must not keep the desktop from quitting.
func TestShutdownEndsAHostThatDoesNotExit(t *testing.T) {
	if os.Getenv("HEARTH_TEST_HUNG_HOST") != "" {
		time.Sleep(time.Minute)
		return
	}
	t.Parallel()
	host := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	host.Env = append(os.Environ(), "HEARTH_TEST_HUNG_HOST=1")
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	e := &portableEngine{process: host.Process, writer: sync.NewCond(new(sync.Mutex)), done: make(chan struct{})}
	go func() {
		_ = host.Wait()
		close(e.done)
	}()
	closed := make(chan struct{})
	go func() {
		e.Shutdown()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(2 * hostExitLimit):
		_ = host.Process.Kill()
		t.Fatal("quitting still waits for a hung browser host")
	}
}
