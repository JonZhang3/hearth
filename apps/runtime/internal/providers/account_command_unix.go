//go:build !windows

package providers

import (
	"os/exec"
	"syscall"
)

// RunAccountCommand follows POSIX child_process spawn lookup and owns a new
// process group for cancellation. Credential observation permits successful
// completion even if the CLI lingers or subsequently exits nonzero.
func RunAccountCommand(name string, args []string, options AccountCommandOptions) (string, error) {
	output, err := runCommandLaunch(name, args, CommandOptions{Cwd: options.Cwd, Env: options.Env, Timeout: options.Timeout}, func(name, path string, args []string, _ CommandOptions) (CommandOutput, error) {
		text, err := runAccountProcess(&exec.Cmd{Path: path, Args: append([]string{name}, args...)}, options, startAccountProcess)
		return CommandOutput{Stdout: text}, err
	})
	return output.Stdout, err
}

func startAccountProcess(command *exec.Cmd) (terminate, release func(), err error) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := command.Start(); err != nil {
		return nil, nil, err
	}
	return func() {
		if err := syscall.Kill(-command.Process.Pid, syscall.SIGTERM); err != nil {
			_ = command.Process.Kill()
		}
	}, func() {}, nil
}
