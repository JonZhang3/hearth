package providers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/processes"
)

// RunSelectedCommand launches an already resolved executable without a shell.
// Too much output or the timeout ends it with everything it started.
func RunSelectedCommand(selected Executable, args []string, options CommandOptions) (CommandOutput, error) {
	if !filepath.IsAbs(selected.Path) {
		return CommandOutput{}, errors.New("absolute selected executable and working directory required")
	}
	return RunCommand(selected.Path, args, options)
}

// RunCommand finds name in the owned environment and runs it.
func RunCommand(name string, args []string, options CommandOptions) (CommandOutput, error) {
	if name == "" || !filepath.IsAbs(options.Cwd) {
		return CommandOutput{}, errors.New("command and absolute working directory required")
	}
	if options.MaxBuffer < 0 || options.Timeout < 0 {
		return CommandOutput{}, errors.New("invalid Provider command limits")
	}
	program, err := resolveProgram(name, options.Cwd, options.Env)
	if err != nil {
		return CommandOutput{}, err
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	if options.Timeout > 0 {
		timer := time.AfterFunc(options.Timeout, func() { cancel(fmt.Errorf("%s timed out.", name)) })
		defer timer.Stop()
	}
	overflow := func(stream string) {
		cancel(fmt.Errorf("Provider command %s exceeded the output limit.", stream))
	}
	stdout := &providerCommandCapture{name: "stdout", maximum: options.MaxBuffer, overflow: overflow}
	stderr := &providerCommandCapture{name: "stderr", maximum: options.MaxBuffer, overflow: overflow}
	// An update must not stop halfway because the Runtime ends.
	err = runOwnedCommand(ctx, program, args, options.Cwd, options.Env, nil, stdout, stderr, (*processes.Tree).Keep)
	output := CommandOutput{Stdout: decodeCommandUTF8(stdout.data.Bytes()), Stderr: decodeCommandUTF8(stderr.data.Bytes())}
	if cause := context.Cause(ctx); cause != nil {
		return output, cause
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return output, fmt.Errorf("%s exited with %d.", name, exit.ExitCode())
	}
	return output, err
}

// plainScriptArgument has nothing that cmd.exe reads as more than text.
var plainScriptArgument = regexp.MustCompile(`^[\p{L}\p{N} ._=/:\\@+~,()'#{}\[\]-]+$`)

// checkScriptArguments refuses what cmd.exe would run when program is a batch file.
func checkScriptArguments(program Launch, args []string) error {
	if commandScript(program.Path) {
		for _, arg := range args {
			if !plainScriptArgument.MatchString(arg) {
				return fmt.Errorf("%q cannot be passed to the command script %s", arg, program.Path)
			}
		}
	}
	return nil
}

// runOwnedCommand runs program to its end, and ends it with everything it started
// when ctx does. What it leaves running when it exits by itself stays.
func runOwnedCommand(ctx context.Context, program Launch, args []string, cwd string, env []string, stdin io.Reader, stdout, stderr io.Writer, started func(*processes.Tree)) error {
	if err := checkScriptArguments(program, args); err != nil {
		return err
	}
	command := program.Command(ctx, args...)
	command.Dir, command.Env = cwd, append([]string{}, env...)
	command.Stdin, command.Stdout, command.Stderr = stdin, stdout, stderr
	// A process the command left behind can hold its output open.
	command.WaitDelay = time.Second
	tree, err := processes.StartTree(command)
	if err != nil {
		return err
	}
	defer tree.Release()
	if started != nil {
		started(tree)
	}
	if err = command.Wait(); errors.Is(err, exec.ErrWaitDelay) {
		return nil
	}
	return err
}

// resolveLaunch finds what to run. Unlike discovery, it passes over what
// Windows cannot run, such as a folder or a shell script of the same name.
func resolveLaunch(name, cwd string, env []string) (Executable, error) {
	return resolveExecutable(name, cwd, env, func(path string) error {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		extension := strings.ToLower(filepath.Ext(path))
		if info.IsDir() || extension != ".exe" && extension != ".com" && !commandScript(path) {
			return exec.ErrNotFound
		}
		return nil
	})
}

// commandScript reports a batch file, which Windows runs in cmd.exe.
func commandScript(path string) bool {
	extension := strings.ToLower(filepath.Ext(path))
	return extension == ".cmd" || extension == ".bat"
}

// LaunchProviderProcess finds the executable of an externally owned long-lived
// transport. The callback must return only startup failure, not eventual exit.
// It gets no batch file but the program npm's own starts: the callback's arguments, such as configuration,
// would be read by cmd.exe as commands.
func LaunchProviderProcess(name, cwd string, env []string, launch func(Launch) error) error {
	if launch == nil {
		return errors.New("Provider process launcher is required")
	}
	program, err := resolveProgram(name, cwd, env)
	if err != nil {
		return err
	}
	if commandScript(program.Path) {
		return fmt.Errorf("Hearth cannot run the command script %s; install %s with npm or as an .exe", program.Path, name)
	}
	return launch(program)
}
