package providers

import "errors"

// RunAccountCommand requires the original visible-console/relay spawn behavior;
// Windows support remains explicit until that adapter is migrated and verified.
func RunAccountCommand(name string, args []string, options AccountCommandOptions) (string, error) {
	return "", errors.New("Windows account command execution has not been implemented")
}
