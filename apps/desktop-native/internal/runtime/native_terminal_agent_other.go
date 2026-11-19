//go:build !darwin && !linux

package runtime

import "errors"

func runNativeTerminalAgent(string, nativeTerminalAgentLaunch) error {
	return errors.New("terminal agent runner is unavailable on this platform")
}
