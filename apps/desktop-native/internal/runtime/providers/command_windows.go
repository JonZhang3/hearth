package providers

import "errors"

// RunSelectedCommand requires the Windows shim/hidden-window launch adapter,
// which has not been migrated yet; it must not silently invoke a different shell.
func RunSelectedCommand(selected Executable, args []string, options CommandOptions) (CommandOutput, error) {
	return CommandOutput{}, errors.New("Windows Provider command execution has not been implemented")
}

// RunCommand remains unavailable until the Windows cross-spawn shim path is ported.
func RunCommand(name string, args []string, options CommandOptions) (CommandOutput, error) {
	return CommandOutput{}, errors.New("Windows Provider command execution has not been implemented")
}

// LaunchProviderProcess awaits Windows Provider-specific shim resolution.
func LaunchProviderProcess(name, cwd string, env []string, launch func(string) error) error {
	return errors.New("Windows Provider transport spawn has not been implemented")
}
