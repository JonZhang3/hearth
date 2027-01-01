package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	r "github.com/JonZhang3/hearth/apps/runtime/internal/runtime"
	"github.com/JonZhang3/hearth/apps/runtime/runtimeclient"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/runtimesocket"
)

const usage = `Usage: hearth <command>

  service install             Run Hearth now and whenever this computer starts
  service uninstall           Stop that. Projects and chats stay
  serve                       Run Hearth in this terminal
  status                      Show whether Hearth runs and what it is doing
  stop                        Stop Hearth
  logs [-f]                   Show the log, and with -f what is added to it
  project list                List the projects
  project add <folder>        Add a project
  login <agent> [arguments]   Sign in to an agent, such as claude or codex
  pair                        Let another computer or a phone control this one
  remote on|off               Allow or stop control by the paired devices
  remote name <name>          Change the name that they show for this computer
  devices                     List the devices that may control this one
  devices remove <name>       Take that from a device
  version                     Show the version
`

// runCommand does what a person typed after the name of the program, and ends
// the program if that fails.
func runCommand(name string, arguments []string) {
	run := map[string]func([]string) error{
		"service": serviceCommand, "status": statusCommand, "stop": stopCommand,
		"logs": logsCommand, "project": projectCommand, "login": loginCommand,
		"pair": pairCommand, "remote": remoteCommand, "devices": devicesCommand, "version": versionCommand,
	}[name]
	switch {
	case name == "help" || name == "--help":
		fmt.Print(usage)
		return
	case run == nil:
		run = func([]string) error { return usageError() }
	}
	if err := run(arguments); err != nil {
		fmt.Fprintln(os.Stderr, "hearth:", err)
		os.Exit(1)
	}
}

func versionCommand([]string) error {
	fmt.Println("Hearth", version)
	return nil
}

// usageError reports a command that was typed wrong.
func usageError() error { return errors.New("unknown command\n\n" + usage) }

// commandLimit bounds a question to the Runtime.
const commandLimit = 30 * time.Second

// withRuntime runs use with a connection to the running Runtime.
func withRuntime(use func(context.Context, *runtimeclient.Client) error) error {
	data, _, err := defaultFolders()
	if err != nil {
		return err
	}
	client, err := runtimeclient.Command(runtimeclient.Options{DataRoot: data})
	if runtimesocket.NotRunning(err) {
		return errors.New("Hearth is not running. Start it with: hearth service install")
	}
	if err != nil {
		return err
	}
	defer client.Detach()
	return use(context.Background(), client)
}

func statusCommand([]string) error {
	data, _, err := defaultFolders()
	if err != nil {
		return err
	}
	client, err := runtimeclient.Command(runtimeclient.Options{DataRoot: data})
	switch {
	case runtimesocket.NotRunning(err):
		fmt.Println("Hearth is not running.")
	case err != nil:
		return err
	default:
		defer client.Detach()
		pid, service, _ := client.Runtime()
		by := map[string]string{"": "the desktop app", runtimesocket.ServiceSSH: "another computer over SSH", runtimesocket.ServiceSystem: "hearth serve"}[service]
		ctx, cancel := context.WithTimeout(context.Background(), commandLimit)
		defer cancel()
		var activity c.RuntimeActivity
		if err := client.Request(ctx, "runtime.activity", struct{}{}, &activity); err != nil {
			return err
		}
		fmt.Printf("Hearth is running (process %d, started by %s).\n", pid, by)
		fmt.Printf("Chats at work: %d\nConnected computers: %d\n", activity.Chats, activity.Computers)
	}
	fmt.Println("Service: " + serviceState())
	return nil
}

// yieldToService checks that starting the service ends no work, and ends a
// Runtime that something else started, so the service can take over its data.
func yieldToService() error {
	data, _, err := defaultFolders()
	if err != nil {
		return err
	}
	client, err := runtimeclient.Command(runtimeclient.Options{DataRoot: data})
	if runtimesocket.NotRunning(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer client.Detach()
	ctx, cancel := context.WithTimeout(context.Background(), commandLimit)
	defer cancel()
	var activity c.RuntimeActivity
	if err := client.Request(ctx, "runtime.activity", struct{}{}, &activity); err != nil {
		return err
	}
	switch {
	case activity.Desktop && !serviceActive():
		return errors.New("the desktop app is open. Quit it and try again")
	case activity.Chats > 0:
		return errors.New("Hearth is working on chats. Try again when they are done, or end them with: hearth stop")
	case serviceActive():
		return nil // The system restarts it.
	}
	return client.Stop()
}

// waitUntilRunning returns once the Runtime that was just started answers.
func waitUntilRunning() error {
	data, _, err := defaultFolders()
	if err != nil {
		return err
	}
	for deadline := time.Now().Add(commandLimit); ; time.Sleep(100 * time.Millisecond) {
		client, err := runtimeclient.Command(runtimeclient.Options{DataRoot: data})
		if err == nil {
			client.Detach()
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("Hearth did not start. The reason is in: hearth logs (%w)", err)
		}
	}
}

func stopCommand([]string) error {
	if serviceActive() {
		return serviceStop() // The system would start it again.
	}
	return withRuntime(func(_ context.Context, client *runtimeclient.Client) error {
		return client.Stop()
	})
}

func logsCommand(arguments []string) error {
	follow := len(arguments) == 1 && arguments[0] == "-f"
	if len(arguments) > 0 && !follow {
		return usageError()
	}
	if serviceInstalled() {
		return serviceLogs(follow)
	}
	data, _, err := defaultFolders()
	if err != nil {
		return err
	}
	path := runtimesocket.LogPath(data)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return errors.New("there is no log file. \"hearth serve\" writes to the terminal it was started in")
	}
	options := []string{"-n", "100"}
	if follow {
		options = append(options, "-f")
	}
	return runInTerminal("tail", append(options, path), nil)
}

func projectCommand(arguments []string) error {
	switch {
	case len(arguments) == 1 && arguments[0] == "list":
		return withRuntime(func(ctx context.Context, client *runtimeclient.Client) error {
			projects, err := client.ListProjects(ctx)
			if err != nil {
				return err
			}
			for _, project := range projects {
				if project.Project.ID != c.StandaloneProjectID {
					fmt.Printf("%s\t%s\n", project.Project.Name, project.Project.RootPath)
				}
			}
			return nil
		})
	case len(arguments) == 2 && arguments[0] == "add":
		folder, err := filepath.Abs(arguments[1])
		if err != nil {
			return err
		}
		return withRuntime(func(ctx context.Context, client *runtimeclient.Client) error {
			project, err := client.AddProjectFolders(ctx, c.ProjectFoldersInput{Paths: []string{folder}})
			if err != nil {
				return err
			}
			fmt.Printf("Added %s (%s).\n", project.Project.Name, project.Project.RootPath)
			return nil
		})
	}
	return usageError()
}

// loginArguments sign in to each agent without a browser on this computer.
var loginArguments = map[string][]string{
	"claude":      {"auth", "login"},
	"codex":       {"login", "--device-auth"},
	"grok":        {"login", "--device-auth"},
	"antigravity": {"login"},
	"opencode":    {"auth", "login"},
	"pi":          {"auth", "login"},
}

// loginCommand runs the agent's own sign-in in this terminal, with the program
// and home that Hearth uses for it.
func loginCommand(arguments []string) error {
	if len(arguments) == 0 {
		return usageError()
	}
	return withRuntime(func(ctx context.Context, client *runtimeclient.Client) error {
		entries, err := client.ListProviders(ctx)
		if err != nil {
			return err
		}
		var names []string
		for _, entry := range entries {
			config := entry.Config
			names = append(names, config.InstanceID)
			sign := loginArguments[config.Kind]
			if config.InstanceID != arguments[0] || sign == nil {
				continue
			}
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			cwd, err := os.Getwd()
			if err != nil {
				return err
			}
			environment := map[string]string{}
			for _, entry := range os.Environ() {
				name, value, _ := strings.Cut(entry, "=")
				environment[name] = value
			}
			environment, err = r.BuildProviderEnvironment(c.ProviderInstanceConfig{
				InstanceID: config.InstanceID, Kind: config.Kind, DisplayName: config.DisplayName, Enabled: true, BinaryPath: config.BinaryPath,
				HomePath: config.HomePath, AgentDir: config.AgentDir, EnvironmentVariables: []c.ProviderEnvironmentVariable{}, LaunchArgs: []string{},
			}, environment, nil, home, cwd)
			if err != nil {
				return err
			}
			var values []string
			for name, value := range environment {
				values = append(values, name+"="+value)
			}
			if err := runInTerminal(config.BinaryPath, append(append([]string{}, sign...), arguments[1:]...), values); err != nil {
				return fmt.Errorf("sign in to %s: %w", config.DisplayName, err)
			}
			_, err = client.RefreshProviders(ctx, &config.InstanceID)
			return err
		}
		return fmt.Errorf("unknown agent %q. Hearth knows: %s", arguments[0], strings.Join(names, ", "))
	})
}

// runInTerminal runs a program that talks to the person directly.
func runInTerminal(program string, arguments, environment []string) error {
	cmd := exec.Command(program, arguments...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr, cmd.Env = os.Stdin, os.Stdout, os.Stderr, environment
	return cmd.Run()
}
