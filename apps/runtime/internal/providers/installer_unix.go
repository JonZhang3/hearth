//go:build !windows

package providers

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// RunInstallerCommand supplies fully downloaded bytes on stdin and retains each
// output stream's tail. Completion follows process exit, not inherited-pipe EOF,
// even when it launches a background process.
func RunInstallerCommand(name string, args []string, body []byte, options CommandOptions) (CommandOutput, error) {
	if options.MaxBuffer <= 0 {
		return CommandOutput{}, errors.New("positive installer output limit required")
	}
	return runCommandLaunch(name, args, options, func(name, path string, args []string, options CommandOptions) (CommandOutput, error) {
		return runInstallerProcess(name, path, args, body, options)
	})
}

// InstallerShell is the shell that runs installer scripts, found on PATH.
func InstallerShell(string, []string) (string, bool) { return "bash", true }

type installerStreamResult struct {
	output CommandOutput
	err    error
}

func runInstallerProcess(name, path string, args []string, body []byte, options CommandOptions) (CommandOutput, error) {
	files := []*os.File{}
	pipe := func() (*os.File, *os.File, error) {
		r, w, err := os.Pipe()
		if err == nil {
			files = append(files, r, w)
		}
		return r, w, err
	}
	handedOff := false
	defer func() {
		if !handedOff {
			for _, file := range files {
				_ = file.Close()
			}
		}
	}()
	inputR, inputW, err := pipe()
	if err != nil {
		return CommandOutput{}, err
	}
	outputR, outputW, err := pipe()
	if err != nil {
		return CommandOutput{}, err
	}
	errorR, errorW, err := pipe()
	if err != nil {
		return CommandOutput{}, err
	}
	wakeR, wakeW, err := pipe()
	if err != nil {
		return CommandOutput{}, err
	}
	readFDs := []int{int(outputR.Fd()), int(errorR.Fd()), int(wakeR.Fd())}
	for _, fd := range readFDs {
		if err = unix.SetNonblock(fd, true); err != nil {
			return CommandOutput{}, err
		}
	}
	command := &exec.Cmd{Path: path, Args: append([]string{name}, args...), Dir: options.Cwd, Env: append([]string{}, options.Env...), Stdin: inputR, Stdout: outputW, Stderr: errorW}
	if err = command.Start(); err != nil {
		return CommandOutput{}, err
	}
	_ = inputR.Close()
	_ = outputW.Close()
	_ = errorW.Close()
	result := make(chan installerStreamResult, 1)
	go collectInstallerStreams(outputR, errorR, wakeR, readFDs, options.MaxBuffer, result)
	input := append([]byte{}, body...)
	go func() { _, _ = inputW.Write(input); _ = inputW.Close() }()
	handedOff = true
	var timer *time.Timer
	if options.Timeout > 0 {
		timer = time.AfterFunc(options.Timeout, func() { _ = command.Process.Signal(syscall.SIGTERM) })
	}
	err = command.Wait()
	if timer != nil {
		timer.Stop()
	}
	_, _ = wakeW.Write([]byte{1})
	_ = wakeW.Close()
	captured := <-result
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return CommandOutput{Stderr: captured.output.Stderr}, fmt.Errorf("Installer exited with %d.", exit.ExitCode())
		}
		return CommandOutput{Stderr: captured.output.Stderr}, err
	}
	return captured.output, captured.err
}

// A wake pipe makes process-exit publication explicit. Drain bytes already
// available before publishing, then keep inherited streams drained until EOF
// without delaying the caller or closing a descendant's pipe prematurely.
func collectInstallerStreams(stdout, stderr, wake *os.File, readFDs []int, limit int, result chan<- installerStreamResult) {
	files := []*os.File{stdout, stderr, wake}
	defer func() {
		for _, file := range files {
			_ = file.Close()
		}
	}()
	fds := []unix.PollFd{{Fd: int32(readFDs[0]), Events: unix.POLLIN}, {Fd: int32(readFDs[1]), Events: unix.POLLIN}, {Fd: int32(readFDs[2]), Events: unix.POLLIN}}
	captures := []*installerTailCapture{{limit: limit}, {limit: limit}}
	buffer := make([]byte, 32*1024)
	exited, published := false, false
	var readErr error
	publish := func() {
		if !published {
			result <- installerStreamResult{CommandOutput{Stdout: captures[0].text(), Stderr: captures[1].text()}, readErr}
			published = true
		}
	}
	for {
		_, err := unix.Poll(fds, -1)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			readErr = err
			publish()
			return
		}
		if fds[2].Fd >= 0 && fds[2].Revents != 0 {
			_, _ = unix.Read(int(fds[2].Fd), buffer[:1])
			exited = true
			fds[2].Fd = -1
			_ = wake.Close()
		}
		for index := 0; index < 2; index++ {
			if fds[index].Fd < 0 || (!exited && fds[index].Revents == 0) {
				continue
			}
			// Bound a drain pass so continuous descendant output cannot starve
			// process-exit publication or the other output stream.
			for reads := 0; reads < 64; reads++ {
				count, err := unix.Read(int(fds[index].Fd), buffer)
				if count > 0 {
					captures[index].write(buffer[:count])
				}
				if errors.Is(err, syscall.EINTR) {
					continue
				}
				if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EWOULDBLOCK) {
					break
				}
				if err != nil || count == 0 {
					if err != nil && readErr == nil {
						readErr = err
					}
					captures[index].finish()
					fds[index].Fd = -1
					_ = files[index].Close()
					break
				}
			}
		}
		if exited {
			publish()
		}
		if published && fds[0].Fd < 0 && fds[1].Fd < 0 {
			return
		}
	}
}
