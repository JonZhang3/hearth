package providers

import (
	"context"
	"fmt"
)

// ProbeCommandOptions describes the source adapter's short CLI probe, whose
// cancellation belongs to Registry rather than an independent timeout/limit.
type ProbeCommandOptions struct {
	Cwd  string
	Env  []string
	Kind string
}
type ProbeCommandResult struct {
	Stdout, Stderr string
	ExitCode       int
}

// ProbeCommandError retains the original Runtime error classification.
type ProbeCommandError struct {
	Code, Message, Provider string
	Recoverable             bool
}

func (e *ProbeCommandError) Error() string { return e.Message }

// RunProbeCommand rejects nonzero exit codes while RunProbeCommandResult leaves
// them available for authentication fallback classification.
func RunProbeCommand(ctx context.Context, name string, args []string, options ProbeCommandOptions) (CommandOutput, error) {
	result, err := RunProbeCommandResult(ctx, name, args, options)
	if err != nil {
		return CommandOutput{}, err
	}
	if result.ExitCode != 0 {
		return CommandOutput{}, probeExitFailure(name, result, options.Kind)
	}
	return CommandOutput{Stdout: result.Stdout, Stderr: result.Stderr}, nil
}

func probeExitFailure(name string, result ProbeCommandResult, kind string) error {
	message := trimCommandText(result.Stderr)
	if message == "" {
		message = fmt.Sprintf("%s exited with %d", name, result.ExitCode)
	}
	return &ProbeCommandError{Code: "PROVIDER_PROBE_FAILED", Message: message, Provider: kind, Recoverable: true}
}
