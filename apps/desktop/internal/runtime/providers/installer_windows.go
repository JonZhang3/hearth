package providers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/processes"
)

// RunInstallerCommand supplies fully downloaded bytes on stdin and retains each
// output stream's tail. Completion follows process exit, not inherited-pipe EOF,
// even when it launches a background process. The timeout ends the installer
// with everything it started.
func RunInstallerCommand(name string, args []string, body []byte, options CommandOptions) (CommandOutput, error) {
	if options.MaxBuffer <= 0 {
		return CommandOutput{}, errors.New("positive installer output limit required")
	}
	if name == "" || !filepath.IsAbs(options.Cwd) || options.Timeout < 0 {
		return CommandOutput{}, errors.New("command, absolute working directory and valid timeout required")
	}
	program, err := resolveProgram(name, options.Cwd, options.Env)
	if err != nil {
		return CommandOutput{}, err
	}
	ctx := context.Background()
	if options.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, options.Timeout)
		defer cancel()
	}
	stdout, stderr := &installerTailCapture{limit: options.MaxBuffer}, &installerTailCapture{limit: options.MaxBuffer}
	// An installation must not stop halfway because the Runtime ends.
	err = runOwnedCommand(ctx, program, args, options.Cwd, options.Env, bytes.NewReader(body), stdout, stderr, (*processes.Tree).Keep)
	stdout.finish()
	stderr.finish()
	if err == nil {
		return CommandOutput{Stdout: stdout.text(), Stderr: stderr.text()}, nil
	}
	output := CommandOutput{Stderr: stderr.text()}
	if ctx.Err() != nil {
		return output, errors.New("Installer timed out.")
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return output, fmt.Errorf("Installer exited with %d.", exit.ExitCode())
	}
	return output, err
}

// InstallerShell finds the bash of Git for Windows, or reports false.
// A plain "bash" is often the one of WSL, which would install the Linux program
// inside the Linux system.
func InstallerShell(cwd string, env []string) (string, bool) {
	var roots []string
	if git, err := resolveLaunch("git", cwd, env); err == nil {
		// Git's folder holds git.exe in cmd, bin or, in Git Bash, mingw64\bin.
		folder := filepath.Dir(filepath.Dir(git.Path))
		roots = append(roots, folder, filepath.Dir(folder))
	}
	// Its installer can leave Git off PATH.
	for _, base := range []struct{ name, folder string }{
		{"ProgramFiles", "Git"}, {"LOCALAPPDATA", `Programs\Git`},
	} {
		if path := executableEnvironmentValue(env, base.name); path != "" {
			roots = append(roots, filepath.Join(path, base.folder))
		}
	}
	for _, root := range roots {
		// git-bash.exe tells Git's folder from another that has a bash.
		if _, err := os.Stat(filepath.Join(root, "git-bash.exe")); err != nil {
			continue
		}
		shell := filepath.Join(root, "bin", "bash.exe")
		if info, err := os.Stat(shell); err == nil && info.Mode().IsRegular() {
			return shell, true
		}
	}
	return "bash", false
}
