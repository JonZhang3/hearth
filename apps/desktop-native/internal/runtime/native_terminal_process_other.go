//go:build !darwin && !linux && !windows

package runtime

import (
	"context"
	"errors"
	"github.com/egoist/mygo/plugins/terminal"
)

func nativeTerminalProcessDirectory(context.Context, int) string { return "" }

func signalNativeTerminalProcess(_ context.Context, _ *terminal.Terminal, _ string) error {
	return errors.New("terminal signal is unavailable")
}

func inspectNativeTerminalProcess(_ context.Context, pid int) (string, bool) {
	return "", pid > 0
}
