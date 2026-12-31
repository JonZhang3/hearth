//go:build !windows

package providers

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"syscall"
)

// RunProbeCommandResult preserves both streams and nonzero exit status. It uses
// the same POSIX spawn resolution as other adapter commands, without substituting
// maintenance-command output limits or detached login process-group semantics.
func RunProbeCommandResult(ctx context.Context, name string, args []string, options ProbeCommandOptions) (ProbeCommandResult, error) {
	var result ProbeCommandResult
	_, err := runCommandLaunch(name, args, CommandOptions{Cwd: options.Cwd, Env: options.Env}, func(name, path string, args []string, _ CommandOptions) (CommandOutput, error) {
		command := &exec.Cmd{Path: path, Args: append([]string{name}, args...), Dir: options.Cwd, Env: append([]string{}, options.Env...)}
		var stdout, stderr bytes.Buffer
		command.Stdout = &stdout
		command.Stderr = &stderr
		if err := command.Start(); err != nil {
			return CommandOutput{}, err
		}
		finished := make(chan error, 1)
		go func() { finished <- command.Wait() }()
		if ctx.Err() != nil {
			_ = command.Process.Signal(syscall.SIGTERM)
			return CommandOutput{}, ctx.Err()
		}
		var err error
		select {
		case <-ctx.Done():
			_ = command.Process.Signal(syscall.SIGTERM)
			return CommandOutput{}, ctx.Err()
		case err = <-finished:
		}
		result = ProbeCommandResult{Stdout: decodeCommandUTF8(stdout.Bytes()), Stderr: decodeCommandUTF8(stderr.Bytes())}
		if err != nil {
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				return CommandOutput{}, err
			}
			result.ExitCode = exit.ExitCode()
		}
		return CommandOutput{}, nil
	})
	if err != nil {
		message := err.Error()
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			message = "The operation was aborted"
		}
		return ProbeCommandResult{}, &ProbeCommandError{Code: "PROVIDER_NOT_INSTALLED", Message: message, Provider: options.Kind}
	}
	return result, nil
}
