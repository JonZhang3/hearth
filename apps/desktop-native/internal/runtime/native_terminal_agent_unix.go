//go:build darwin || linux

package runtime

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func runNativeTerminalAgent(dir string, launch nativeTerminalAgentLaunch) error {
	hangup := make(chan os.Signal, 1)
	signal.Notify(hangup, syscall.SIGHUP)
	defer signal.Stop(hangup)
	// The PTY sends these signals to the entire foreground group. Allow the
	// Provider to handle them and keep the runner alive until it has reaped it.
	foreground := make(chan os.Signal, 1)
	signal.Notify(foreground, syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT)
	defer signal.Stop(foreground)

	child := exec.Command(launch.Command[0], launch.Command[1:]...)
	child.Env = launch.Environment
	for _, fallback := range []string{"TERM=xterm-256color", "COLORTERM=truecolor", "LANG=en_US.UTF-8"} {
		key, _, _ := strings.Cut(fallback, "=")
		if !slices.ContainsFunc(child.Env, func(entry string) bool { return strings.HasPrefix(entry, key+"=") }) {
			child.Env = append(child.Env, fallback)
		}
	}
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := child.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "Unable to start the agent process: %v\r\n", err)
	}
	exitCode := 1
	if child.Process != nil {
		pidPath := filepath.Join(dir, "agent-pid")
		_ = os.WriteFile(pidPath, []byte(strconv.Itoa(child.Process.Pid)), 0600)
		_ = child.Wait()
		_ = os.Remove(pidPath)
		exitCode = child.ProcessState.ExitCode()
		if status, ok := child.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			exitCode = 128 + int(status.Signal())
		}
	}
	select {
	case <-hangup:
		return nil
	default:
	}
	if _, err := unix.IoctlGetWinsize(int(os.Stdin.Fd()), unix.TIOCGWINSZ); err != nil {
		return nil
	}
	signal.Stop(foreground)
	if err := os.WriteFile(filepath.Join(dir, "shell"), nil, 0600); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(os.Stdout, "\033]133;D;%d\007\r\n\033[2m── agent process ended (%d); starting login shell ──\033[0m\r\n", exitCode, exitCode)
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
		if runtime.GOOS == "darwin" {
			shell = "/bin/zsh"
		}
	}
	return syscall.Exec(shell, []string{"-" + filepath.Base(shell)}, os.Environ())
}
