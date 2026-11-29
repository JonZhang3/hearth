package platform

import (
	"bufio"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

const lidAcknowledgement = "hearth-power-ready"

// LidInhibitor keeps the logind lock tied to this host's pipe, including when
// Settings is unmounted. Starting a process alone is not an acknowledgement.
type LidInhibitor struct {
	mu        sync.Mutex
	child     *exec.Cmd
	input     io.WriteCloser
	timer     *time.Timer
	status    c.PowerRequest
	permanent bool
	retryAt   time.Time
	changed   func()
	// command is nil where logind does not exist; timeout bounds the
	// acknowledgement. Tests replace both to drive a stand-in helper.
	command func() *exec.Cmd
	timeout time.Duration
}

func NewLidInhibitor(changed func()) *LidInhibitor {
	l := &LidInhibitor{changed: changed, status: c.PowerRequest{State: "off"}, timeout: 5 * time.Second}
	if runtime.GOOS == "linux" {
		l.command = func() *exec.Cmd {
			cmd := exec.Command("systemd-inhibit", "--no-ask-password", "--what=sleep:handle-lid-switch", "--mode=block", "--who=Hearth", "--why=Agent tasks are running", "/bin/cat")
			cmd.Env = append(os.Environ(), "LC_ALL=C")
			return cmd
		}
	}
	return l
}
func (l *LidInhibitor) Status() c.PowerRequest {
	l.mu.Lock()
	defer l.mu.Unlock()
	value := l.status
	if value.Error != nil {
		reason := *value.Error
		value.Error = &reason
	}
	return value
}
func (l *LidInhibitor) ResetFailure() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.permanent = false
	l.retryAt = time.Time{}
}
func (l *LidInhibitor) Start() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.command == nil {
		l.status = c.PowerRequest{State: "unsupported"}
		return
	}
	if l.child != nil || l.permanent || time.Now().Before(l.retryAt) {
		return
	}
	cmd := l.command()
	input, err := cmd.StdinPipe()
	if err != nil {
		l.failLocked(nil, "service")
		return
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		_ = input.Close()
		l.failLocked(nil, "service")
		return
	}
	// cmd.Wait drains stderr before returning. The bounded writer prevents a
	// misbehaving service from growing the host's memory without limit.
	diagnostic := &lidDiagnostic{}
	cmd.Stderr = diagnostic
	if err = cmd.Start(); err != nil {
		_ = input.Close()
		_ = output.Close()
		reason := "service"
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			reason = "unavailable"
		}
		l.failLocked(nil, reason)
		return
	}
	l.child = cmd
	l.input = input
	l.status = c.PowerRequest{State: "requesting"}
	l.timer = time.AfterFunc(l.timeout, func() { l.mu.Lock(); defer l.mu.Unlock(); l.failLocked(cmd, "service") })
	go func() {
		scanner := bufio.NewScanner(io.LimitReader(output, 1024))
		for scanner.Scan() {
			if strings.Contains(scanner.Text(), lidAcknowledgement) {
				l.mu.Lock()
				if l.child == cmd && l.status.State == "requesting" {
					l.stopTimerLocked()
					l.status = c.PowerRequest{State: "requested"}
					l.notifyLocked()
				}
				l.mu.Unlock()
			}
		}
		// Drain EOF before Wait, which closes the command's stdout pipe.
		_, _ = io.Copy(io.Discard, output)
		_ = cmd.Wait()
		reason := "service"
		if lidPermissionFailure.MatchString(diagnostic.String()) {
			reason = "permission"
		}
		l.mu.Lock()
		defer l.mu.Unlock()
		l.failLocked(cmd, reason)
	}()
	go func() { _, _ = io.WriteString(input, lidAcknowledgement+"\n") }()
}
func (l *LidInhibitor) Stop() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.stopTimerLocked()
	l.child = nil
	if l.input != nil {
		_ = l.input.Close()
		l.input = nil
	}
	l.retryAt = time.Time{}
	if !l.permanent {
		l.status = c.PowerRequest{State: "off"}
	}
}
func (l *LidInhibitor) stopTimerLocked() {
	if l.timer != nil {
		l.timer.Stop()
		l.timer = nil
	}
}
func (l *LidInhibitor) failLocked(cmd *exec.Cmd, reason string) {
	if cmd != nil && l.child != cmd {
		return
	}
	l.stopTimerLocked()
	l.child = nil
	if l.input != nil {
		_ = l.input.Close()
		l.input = nil
	}
	l.permanent = reason == "unavailable" || reason == "permission"
	l.retryAt = time.Now().Add(30 * time.Second)
	l.status = c.PowerRequest{State: "failed", Error: &reason}
	l.notifyLocked()
}
func (l *LidInhibitor) notifyLocked() {
	// PowerService may hold its own policy lock while calling Start/Stop.
	if l.changed != nil {
		go l.changed()
	}
}

var lidPermissionFailure = regexp.MustCompile(`(?i)access denied|permission denied|not authorized|authentication.*required|interactive authentication`)

type lidDiagnostic struct {
	mu   sync.Mutex
	text string
}

func (d *lidDiagnostic) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.text += string(p)
	if len(d.text) > 4096 {
		d.text = d.text[len(d.text)-4096:]
	}
	return len(p), nil
}
func (d *lidDiagnostic) String() string { d.mu.Lock(); defer d.mu.Unlock(); return d.text }
