package providers

import (
	"context"
	"os/exec"
	"slices"
)

// Launch starts a Provider: a program, and the arguments it takes before the
// Provider's own. Args is empty unless Node runs the Provider's script.
type Launch struct {
	Path string
	Args []string
}

// Argv is the whole command line with the Provider's arguments.
func (launch Launch) Argv(args ...string) []string {
	return slices.Concat([]string{launch.Path}, launch.Args, args)
}

// Command prepares the Provider with its arguments.
func (launch Launch) Command(ctx context.Context, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, launch.Path, launch.Argv(args...)[1:]...)
}

// Program is the Provider's own file, which lies in its package.
func (launch Launch) Program() string {
	if len(launch.Args) > 0 {
		return launch.Args[len(launch.Args)-1]
	}
	return launch.Path
}
