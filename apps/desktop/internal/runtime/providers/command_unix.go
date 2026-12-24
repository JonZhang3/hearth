//go:build !windows

package providers

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// RunSelectedCommand launches an already resolved executable without a shell.
// Like execProviderCommand, overflow discards the offending stream chunk and
// sends SIGTERM; timeout also sends SIGTERM, without inventing forced-kill policy.
// Spawn/PATH/shim resolution remains the caller's separate responsibility.
func RunSelectedCommand(selected Executable, args []string, options CommandOptions) (CommandOutput, error) {
	if !filepath.IsAbs(selected.Path) || !filepath.IsAbs(options.Cwd) {
		return CommandOutput{}, errors.New("absolute selected executable and working directory required")
	}
	if options.MaxBuffer < 0 || options.Timeout < 0 {
		return CommandOutput{}, errors.New("invalid Provider command limits")
	}
	return runProviderProcess(selected.Path, selected.Path, args, options)
}

func runProviderProcess(name, path string, args []string, options CommandOptions) (CommandOutput, error) {
	command := &exec.Cmd{Path: path, Args: append([]string{name}, args...)}
	command.Dir = options.Cwd
	command.Env = append([]string{}, options.Env...)
	var failureMu sync.Mutex
	var failure error
	fail := func(name string) {
		failureMu.Lock()
		if failure == nil {
			failure = fmt.Errorf("Provider command %s exceeded the output limit.", name)
		}
		failureMu.Unlock()
		_ = command.Process.Signal(syscall.SIGTERM)
	}
	stdout := &providerCommandCapture{name: "stdout", maximum: options.MaxBuffer, overflow: fail}
	stderr := &providerCommandCapture{name: "stderr", maximum: options.MaxBuffer, overflow: fail}
	command.Stdout = stdout
	command.Stderr = stderr
	if err := command.Start(); err != nil {
		return CommandOutput{}, err
	}
	var timer *time.Timer
	if options.Timeout > 0 {
		timer = time.AfterFunc(options.Timeout, func() { _ = command.Process.Signal(syscall.SIGTERM) })
	}
	err := command.Wait()
	if timer != nil {
		timer.Stop()
	}
	output := CommandOutput{Stdout: decodeCommandUTF8(stdout.data.Bytes()), Stderr: decodeCommandUTF8(stderr.data.Bytes())}
	failureMu.Lock()
	limitFailure := failure
	failureMu.Unlock()
	if limitFailure != nil {
		return output, limitFailure
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			reason := fmt.Sprint(exit.ExitCode())
			if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
				reason = unix.SignalName(status.Signal())
			}
			return output, fmt.Errorf("%s exited with %s.", name, reason)
		}
		return output, err
	}
	return output, nil
}

// RunCommand implements the POSIX spawn lookup used by cross-spawn, which is
// distinct from install discovery: PATH quotes remain literal and empty entries
// refer to cwd. It does not add a shell fallback for executable text.
func RunCommand(name string, args []string, options CommandOptions) (CommandOutput, error) {
	return runCommandLaunch(name, args, options, runProviderProcess)
}

func runCommandLaunch(name string, args []string, options CommandOptions, launch func(string, string, []string, CommandOptions) (CommandOutput, error)) (CommandOutput, error) {
	if name == "" || !filepath.IsAbs(options.Cwd) {
		return CommandOutput{}, errors.New("command and absolute working directory required")
	}
	if options.MaxBuffer < 0 || options.Timeout < 0 {
		return CommandOutput{}, errors.New("invalid Provider command limits")
	}
	join := func(base, value string) string {
		if filepath.IsAbs(value) {
			return value
		}
		return strings.TrimSuffix(base, "/") + "/" + value
	}
	candidates := []string{}
	if strings.Contains(name, "/") {
		candidates = append(candidates, join(options.Cwd, name))
	} else {
		path, present := executableEnvironment(options.Env, "PATH")
		if !present {
			path = "/usr/bin:/bin"
		}
		for _, directory := range strings.Split(path, ":") {
			candidates = append(candidates, join(join(options.Cwd, directory), name))
		}
	}
	denied := false
	for _, candidate := range candidates {
		output, err := launch(name, candidate, args, options)
		if err == nil {
			return output, nil
		}
		var startup *os.PathError
		if !errors.As(err, &startup) {
			return output, err
		}
		switch {
		case errors.Is(err, syscall.EACCES):
			denied = true
		case errors.Is(err, syscall.ENOENT), errors.Is(err, syscall.ENOTDIR):
		default:
			return output, providerSpawnFailure(name, err)
		}
	}
	if denied {
		return CommandOutput{}, providerSpawnFailure(name, syscall.EACCES)
	}
	return CommandOutput{}, executableMissing(name)
}

// installedFile is path: npm links to the file of a package here.
func installedFile(path string) string { return path }

// executableMissing keeps the text of a failed spawn, by which callers also
// recognize it, and is an ErrExecutableNotFound.
type executableMissing string

func (name executableMissing) Error() string { return "spawn " + string(name) + " ENOENT" }
func (executableMissing) Unwrap() error      { return ErrExecutableNotFound }

func providerSpawnFailure(name string, err error) error {
	names := []struct {
		errno syscall.Errno
		name  string
	}{
		{syscall.EACCES, "EACCES"}, {syscall.EAGAIN, "EAGAIN"}, {syscall.EMFILE, "EMFILE"}, {syscall.ENFILE, "ENFILE"}, {syscall.ENOENT, "ENOENT"},
		{syscall.ENOEXEC, "ENOEXEC"}, {syscall.ENOTDIR, "ENOTDIR"}, {syscall.E2BIG, "E2BIG"}, {syscall.EINVAL, "EINVAL"}, {syscall.ENOMEM, "ENOMEM"}, {syscall.ELOOP, "ELOOP"}, {syscall.ENAMETOOLONG, "ENAMETOOLONG"}, {syscall.ETXTBSY, "ETXTBSY"},
	}
	for i, item := range names {
		if errors.Is(err, item.errno) {
			if i < 5 {
				return fmt.Errorf("spawn %s %s", name, item.name)
			}
			return fmt.Errorf("spawn %s", item.name)
		}
	}
	return fmt.Errorf("spawn %s: %w", name, err)
}

// LaunchProviderProcess applies spawn lookup to an externally owned long-lived
// transport. The callback must return only startup failure, not eventual exit.
func LaunchProviderProcess(name, cwd string, env []string, launch func(Launch) error) error {
	if launch == nil {
		return errors.New("Provider process launcher is required")
	}
	_, err := runCommandLaunch(name, nil, CommandOptions{Cwd: cwd, Env: env}, func(_ string, path string, _ []string, _ CommandOptions) (CommandOutput, error) {
		return CommandOutput{}, launch(Launch{Path: path})
	})
	return err
}
