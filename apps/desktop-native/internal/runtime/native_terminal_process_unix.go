//go:build darwin || linux

package runtime

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
)

func nativeTerminalProcessDirectory(ctx context.Context, pid int) string {
	if pid <= 0 {
		return ""
	}
	if runtime.GOOS == "linux" {
		cwd, _ := os.Readlink("/proc/" + strconv.Itoa(pid) + "/cwd")
		return cwd
	}
	query, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	out, err := exec.CommandContext(query, "/usr/sbin/lsof", "-a", "-p", strconv.Itoa(pid), "-d", "cwd", "-Fn0").Output()
	if err != nil {
		return ""
	}
	for _, field := range strings.Split(string(out), "\x00") {
		if strings.HasPrefix(field, "n/") {
			return field[1:]
		}
	}
	return ""
}

func signalNativeTerminalProcess(ctx context.Context, term *terminal.Terminal, name string) error {
	var sig syscall.Signal
	switch name {
	case "interrupt":
		sig = syscall.SIGINT
	case "terminate":
		sig = syscall.SIGTERM
	default:
		return errors.New("unsupported terminal signal")
	}
	pid := term.ProcessID()
	if pid <= 0 {
		return errors.New("terminal process has exited")
	}
	out, err := exec.CommandContext(ctx, "/bin/ps", "-o", "tpgid=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return err
	}
	group, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || group <= 1 || group == syscall.Getpgrp() || term.ProcessID() != pid {
		return errors.New("terminal foreground process is unavailable")
	}
	return syscall.Kill(-group, sig)
}

// The interactive shell owns the foreground group at the prompt. Jobs in a
// different foreground group require confirmation; background jobs do not.
func inspectNativeTerminalProcess(ctx context.Context, pid int) (string, bool) {
	if pid <= 0 {
		return "", false
	}
	for range 5 {
		check, cancel := context.WithTimeout(ctx, time.Second)
		out, err := exec.CommandContext(check, "/bin/ps", "-o", "tpgid=,comm=", "-p", strconv.Itoa(pid)).Output()
		cancel()
		if err != nil {
			break
		}
		line := strings.TrimSpace(string(out))
		groupText, name, _ := strings.Cut(line, " ")
		group, err := strconv.Atoi(groupText)
		if err == nil && group > 0 {
			name = strings.TrimSpace(name)
			if name != "" {
				name = strings.TrimPrefix(filepath.Base(name), "-")
			}
			return name, group != pid
		}
		select {
		case <-ctx.Done():
			return "", true
		case <-time.After(20 * time.Millisecond):
		}
	}
	// An unavailable process table is not evidence that the shell is idle.
	return "", true
}
