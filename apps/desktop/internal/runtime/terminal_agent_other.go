//go:build !darwin && !linux

package runtime

import "errors"

func runTerminalAgent(string, terminalAgentLaunch) error {
	return errors.New("terminal agent runner is unavailable on this platform")
}
