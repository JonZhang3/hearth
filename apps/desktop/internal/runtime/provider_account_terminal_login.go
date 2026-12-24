package runtime

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	"github.com/egoist/mygo/plugins/terminal"
)

// runAccountTerminal runs a sign-in in a terminal no window shows. What the
// terminal shows is the sign-in's progress, and what the person types in the
// sign-in dialog is typed into it. The sign-in succeeds when the program
// exits with status 0.
func runAccountTerminal(ctx context.Context, args []string, cwd string, env []string, timeout time.Duration, output func(string), input func(func(string))) error {
	var term *terminal.Terminal
	err := providers.LaunchProviderProcess(args[0], cwd, env, func(binary providers.Launch) (err error) {
		term, err = terminal.New(terminal.Options{Command: binary.Argv(args[1:]...), Dir: cwd, Env: env, CleanEnv: true, NoExitMessage: true})
		return err
	})
	if err != nil {
		return err
	}
	defer func() {
		_ = term.Close()
		// The caller deletes the account of a sign-in that failed, which Windows
		// refuses while the program has its files open.
		select {
		case <-term.Done():
		case <-time.After(3 * time.Second):
		}
	}()
	term.Resize(100, 30)
	input(func(value string) {
		// The dialog sends a line; a terminal ends one with a carriage return.
		term.Send([]byte(strings.TrimSuffix(value, "\n") + "\r"))
	})
	defer input(nil)
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	last := ""
	show := func() {
		if text := strings.TrimRight(term.Text(), " \n"); text != last {
			last = text
			output(text)
		}
	}
	for {
		select {
		case <-term.Done():
			show()
			if term.ExitCode() != 0 {
				return errors.New("Provider sign-in did not complete.")
			}
			return nil
		case <-ctx.Done():
			return &providers.AccountLoginError{Status: "cancelled", Message: "Provider sign-in was cancelled."}
		case <-deadline.C:
			return &providers.AccountLoginError{Status: "timed_out", Message: "Provider sign-in timed out."}
		case <-tick.C:
			show()
		}
	}
}
