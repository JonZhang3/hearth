package platform

import (
	"os/exec"
	"runtime"
	"testing"
	"time"
)

func lidWith(script string, timeout time.Duration) *LidInhibitor {
	l := NewLidInhibitor(nil)
	l.timeout = timeout
	l.command = func() *exec.Cmd { return exec.Command("/bin/sh", "-c", script) }
	return l
}

func waitLidState(t *testing.T, l *LidInhibitor, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if l.Status().State == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("lid state = %+v, want %s", l.Status(), want)
}

// The lid policy may only report requested once logind's helper echoed the
// acknowledgement; a started process, a silent helper, a missing service or
// a refused authorization must surface their original reasons instead.
func TestLidInhibitorReportsOnlyAcknowledgedRequests(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("only Linux has logind; its helper is a POSIX shell script here")
	}
	acknowledged := lidWith("cat", time.Second)
	acknowledged.Start()
	waitLidState(t, acknowledged, "requested")
	acknowledged.Stop()
	if got := acknowledged.Status().State; got != "off" {
		t.Fatalf("release state = %s", got)
	}

	silent := lidWith("sleep 5", 100*time.Millisecond)
	silent.Start()
	if got := silent.Status().State; got != "requesting" {
		t.Fatalf("started helper reported %s before acknowledgement", got)
	}
	waitLidState(t, silent, "failed")
	if reason := *silent.Status().Error; reason != "service" {
		t.Fatalf("timeout reason = %s", reason)
	}

	denied := lidWith("echo 'Access denied' >&2; exit 1", time.Second)
	denied.Start()
	waitLidState(t, denied, "failed")
	if reason := *denied.Status().Error; reason != "permission" {
		t.Fatalf("denied reason = %s", reason)
	}
	// A refused authorization is not retried silently.
	denied.Start()
	if denied.Status().State != "failed" {
		t.Fatal("permission failure was retried without user action")
	}

	missing := NewLidInhibitor(nil)
	missing.timeout = time.Second
	missing.command = func() *exec.Cmd { return exec.Command("/nonexistent/systemd-inhibit") }
	missing.Start()
	if st := missing.Status(); st.State != "failed" || *st.Error != "unavailable" {
		t.Fatalf("missing service = %+v", st)
	}
}
