package providers

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
)

// RunProbeCommandResult preserves both streams and nonzero exit status.
// Windows has no SIGTERM, so cancelling ends the probe at once, with everything
// it started.
func RunProbeCommandResult(ctx context.Context, name string, args []string, options ProbeCommandOptions) (ProbeCommandResult, error) {
	var stdout, stderr bytes.Buffer
	selected, err := resolveLaunch(name, options.Cwd, options.Env)
	if err == nil {
		err = runOwnedCommand(ctx, selected.Path, args, options.Cwd, options.Env, &stdout, &stderr, nil)
	}
	result := ProbeCommandResult{Stdout: decodeCommandUTF8(stdout.Bytes()), Stderr: decodeCommandUTF8(stderr.Bytes())}
	var exit *exec.ExitError
	if ctx.Err() == nil && errors.As(err, &exit) {
		result.ExitCode, err = exit.ExitCode(), nil
	}
	if ctx.Err() != nil {
		err = errors.New("The operation was aborted")
	}
	if err != nil {
		return ProbeCommandResult{}, &ProbeCommandError{Code: "PROVIDER_NOT_INSTALLED", Message: err.Error(), Provider: options.Kind}
	}
	return result, nil
}
