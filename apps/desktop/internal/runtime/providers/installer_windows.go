package providers

import "errors"

// RunInstallerCommand awaits the Windows process/pipe lifecycle adapter.
func RunInstallerCommand(name string, args []string, body []byte, options CommandOptions) (CommandOutput, error) {
	return CommandOutput{}, errors.New("Windows Provider installer execution has not been implemented")
}
