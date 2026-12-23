//go:build darwin || linux

package runtime

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// ResolveStartupPath takes over the PATH of the user's login shell. Neither a
// desktop application nor a command run over SSH starts with it, so Providers
// installed for the user would be missing. The marker separates the result from
// banners printed by interactive profiles. On failure PATH stays as it is.
func ResolveStartupPath(parent context.Context, home string) error {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	shell := DefaultLoginShell()
	const marker = "__HEARTH_AGENT_ENV__"
	cmd := exec.CommandContext(ctx, shell, "-l", "-i", "-c", `/bin/sh -c 'printf "__HEARTH_AGENT_ENV__%s\000" "$PATH"'`)
	cmd.Dir = home
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 250 * time.Millisecond
	var output bytes.Buffer
	cmd.Stdout = startupProbeOutput{buffer: &output, cancel: cancel}
	cmd.Stderr = io.Discard
	if err := errors.Join(cmd.Run(), ctx.Err()); err != nil {
		return err
	}
	raw := output.String()
	index := strings.LastIndex(raw, marker)
	if index < 0 {
		return errors.New("the login shell did not report its PATH")
	}
	path, _, complete := strings.Cut(raw[index+len(marker):], "\x00")
	if !complete || path == "" || strings.IndexFunc(path, func(r rune) bool { return r < ' ' || r == 127 }) >= 0 {
		return errors.New("the login shell reported an invalid PATH")
	}
	return os.Setenv("PATH", path)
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
