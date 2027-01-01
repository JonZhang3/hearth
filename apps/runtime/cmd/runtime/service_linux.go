package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
)

// serviceUnit runs Hearth as the user who owns the Projects. It is started
// again whenever it ends, as when a desktop restarts the Runtime.
const serviceUnit = `[Unit]
Description=Hearth
After=network-online.target

[Service]
ExecStart=%s serve
Restart=always
RestartSec=1
TimeoutStopSec=30

[Install]
WantedBy=default.target
`

const serviceName = "hearth.service"

func serviceCommand(arguments []string) error {
	if len(arguments) != 1 {
		return usageError()
	}
	switch arguments[0] {
	case "install":
		return installService()
	case "uninstall":
		return uninstallService()
	}
	return usageError()
}

func serviceFile() (string, error) {
	config, err := os.UserConfigDir()
	return filepath.Join(config, "systemd", "user", serviceName), err
}

func installService() error {
	if os.Geteuid() == 0 && os.Getenv("SUDO_USER") != "" {
		return errors.New("run this without sudo: Hearth runs as the user who owns the projects")
	}
	account, err := user.Current()
	if err != nil {
		return err
	}
	if err := systemctl("show-environment"); err != nil {
		return fmt.Errorf("the systemd of this user does not answer. Sign in as %s directly, not with su or sudo, or run: hearth serve", account.Username)
	}
	if err := yieldToService(); err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	path, err := serviceFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	if err := os.WriteFile(path, fmt.Appendf(nil, serviceUnit, unitArgument(executable)), 0644); err != nil {
		return err
	}
	if err := errors.Join(systemctl("daemon-reload"), systemctl("enable", serviceName), systemctl("restart", serviceName)); err != nil {
		return err
	}
	if err := waitUntilRunning(); err != nil {
		return err
	}
	fmt.Println("Hearth is running and starts with this computer.")
	// Without this, services of a user end when they sign out.
	_ = exec.Command("loginctl", "enable-linger").Run()
	if !lingers(account.Username) {
		fmt.Printf("It stops while %s is signed out. To change that, run: sudo loginctl enable-linger %s\n", account.Username, account.Username)
	}
	return nil
}

func uninstallService() error {
	path, err := serviceFile()
	if err != nil {
		return err
	}
	if !serviceInstalled() {
		return errors.New("the service is not installed")
	}
	// Lingering stays on, as other services of the user may need it.
	if err := systemctl("disable", "--now", serviceName); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	fmt.Println("Hearth no longer starts with this computer. Projects and chats are kept.")
	return systemctl("daemon-reload")
}

// unitArgument quotes a path for a unit file.
func unitArgument(path string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`, `$`, `$$`).Replace(path) + `"`
}

// systemctl controls the services of this user.
func systemctl(arguments ...string) error {
	output, err := userCommand("systemctl", append([]string{"--user"}, arguments...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl --user %s: %w: %s", strings.Join(arguments, " "), err, strings.TrimSpace(string(output)))
	}
	return nil
}

// userCommand finds the user's systemd also in a session without its address.
func userCommand(name string, arguments ...string) *exec.Cmd {
	cmd := exec.Command(name, arguments...)
	directory := "/run/user/" + strconv.Itoa(os.Getuid())
	if _, err := os.Stat(directory); err == nil && os.Getenv("XDG_RUNTIME_DIR") == "" {
		cmd.Env = append(os.Environ(), "XDG_RUNTIME_DIR="+directory)
	}
	return cmd
}

func lingers(name string) bool {
	output, err := exec.Command("loginctl", "show-user", name, "--property=Linger", "--value").Output()
	return err == nil && strings.TrimSpace(string(output)) == "yes"
}

func serviceInstalled() bool {
	path, err := serviceFile()
	if err == nil {
		_, err = os.Stat(path)
	}
	return err == nil
}

func serviceActive() bool {
	return serviceInstalled() && systemctl("is-active", "--quiet", serviceName) == nil
}

func serviceStop() error { return systemctl("stop", serviceName) }

func serviceState() string {
	if !serviceInstalled() {
		return "not installed"
	}
	account, err := user.Current()
	if err == nil && !lingers(account.Username) {
		return "installed, runs while " + account.Username + " is signed in"
	}
	return "installed, starts with this computer"
}

func serviceLogs(follow bool) error {
	arguments := []string{"--user-unit", serviceName, "-n", "100"}
	if follow {
		arguments = append(arguments, "-f")
	}
	cmd := userCommand("journalctl", arguments...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
