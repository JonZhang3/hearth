package main

import (
	"context"
	"flag"
	"os"
	"path/filepath"
	"syscall"

	r "github.com/JonZhang3/hearth/apps/runtime/internal/runtime"
	"github.com/JonZhang3/hearth/internal/runtimesocket"
)

// defaultFolders returns the folders that the desktop uses too, so both work
// with the same Projects and Chats.
func defaultFolders() (data, work string, err error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".hearth"), filepath.Join(home, "hearth", "work"), err
}

// serveCommand runs a Runtime that stays without a desktop.
func serveCommand(arguments []string) error {
	data, work, err := defaultFolders()
	if err != nil {
		return err
	}
	options := runtimeOptions{root: data, workRoot: work, service: runtimesocket.ServiceSystem, appVersion: version}
	flags := flag.NewFlagSet("serve", flag.ExitOnError)
	ssh := flags.Bool("ssh", false, "started by another computer, which may replace it with its own version")
	_ = flags.Parse(arguments)
	if *ssh {
		options.service = runtimesocket.ServiceSSH
		if executable, err := os.Executable(); err == nil {
			r.PruneRelayBuilds(filepath.Join(data, "bin"), filepath.Base(filepath.Dir(executable)))
		}
		// The SSH session that started it ends, and its Terminals with it.
		r.SurviveSignals(os.Interrupt, syscall.SIGHUP)
		return runUntilStopped(options, syscall.SIGTERM)
	}
	return runUntilStopped(options, syscall.SIGTERM, os.Interrupt)
}

// attachCommand is the far end of an SSH connection from another computer.
func attachCommand(arguments []string) error {
	data, _, err := defaultFolders()
	if err != nil {
		return err
	}
	flags := flag.NewFlagSet("attach", flag.ExitOnError)
	forwardAgent := flags.Bool("forward-agent", false, "let the Runtime use the SSH agent of this session while attached")
	_ = flags.Parse(arguments)
	agent := ""
	if *forwardAgent {
		agent = os.Getenv("SSH_AUTH_SOCK")
	}
	return attachRemote(context.Background(), data, agent)
}
