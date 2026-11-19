//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// resolveStartupPath imports only PATH, matching Electron's Runtime. The
// marker separates the result from banners printed by interactive profiles.
func resolveStartupPath(parent context.Context, home string) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	shell := strings.TrimSpace(os.Getenv("SHELL"))
	if !filepath.IsAbs(shell) {
		shell = "/bin/sh"
		if runtime.GOOS == "darwin" {
			shell = "/bin/zsh"
		}
	}
	const marker = "__HEARTH_AGENT_ENV__"
	cmd := exec.CommandContext(ctx, shell, "-l", "-i", "-c", `/bin/sh -c 'printf "__HEARTH_AGENT_ENV__%s\000" "$PATH"'`)
	cmd.Dir = home
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 250 * time.Millisecond
	var output bytes.Buffer
	cmd.Stdout = startupProbeOutput{buffer: &output, cancel: cancel}
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil || ctx.Err() != nil {
		return
	}
	raw := output.String()
	index := strings.LastIndex(raw, marker)
	if index < 0 {
		return
	}
	path, _, complete := strings.Cut(raw[index+len(marker):], "\x00")
	if complete && path != "" && strings.IndexFunc(path, func(r rune) bool { return r < ' ' || r == 127 }) < 0 {
		_ = os.Setenv("PATH", path)
	}
}

type startupProbeOutput struct {
	buffer *bytes.Buffer
	cancel context.CancelFunc
}

func (output startupProbeOutput) Write(p []byte) (int, error) {
	if output.buffer.Len()+len(p) > 64*1024 {
		output.cancel()
		return 0, io.ErrShortWrite
	}
	return output.buffer.Write(p)
}
