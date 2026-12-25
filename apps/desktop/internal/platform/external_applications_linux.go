//go:build linux

package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

func prepareExternalDiscoveryCommand(*exec.Cmd) {}
func discoverExternalApplications() map[string]string {
	home, _ := os.UserHomeDir()
	dataHome, ok := os.LookupEnv("XDG_DATA_HOME")
	if !ok {
		dataHome = filepath.Join(home, ".local", "share")
	}
	dataDirs, ok := os.LookupEnv("XDG_DATA_DIRS")
	if !ok {
		dataDirs = "/usr/local/share:/usr/share"
	}
	roots := append([]string{dataHome}, strings.Split(dataDirs, ":")...)
	allowed := map[string]bool{}
	for _, definition := range externalApplicationDefinitions {
		for _, name := range definition.Commands {
			allowed[strings.ToLower(name)] = true
		}
	}
	found := map[string]string{}
	remaining := 5000
	for _, root := range roots {
		if root == "" {
			continue
		}
		for _, path := range collectExternalFiles(filepath.Join(root, "applications"), ".desktop", 0) {
			if remaining == 0 {
				return found
			}
			remaining--
			raw, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			executable := desktopEntryExecutable(string(raw))
			name := strings.ToLower(filepath.Base(executable))
			if !allowed[name] || found[name] != "" {
				continue
			}
			candidate := executable
			if !filepath.IsAbs(candidate) {
				candidate = externalCommand(candidate)
			}
			if externalPathExists(candidate, true) {
				found[name] = candidate
			}
		}
	}
	return found
}

var firstDesktopExecutable = regexp.MustCompile("^\\s*(?:\"((?:\\\\.|[^\"])*)\"|'([^']*)'|(\\S+))")
var escapedDesktopCharacter = regexp.MustCompile("\\\\([\\\\\"`$])")

func desktopEntryExecutable(contents string) string {
	values := map[string]string{}
	inEntry := false
	for _, raw := range strings.Split(contents, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inEntry = line == "[Desktop Entry]"
			continue
		}
		if !inEntry || line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if ok {
			values[key] = value
		}
	}
	if values["Type"] != "Application" || strings.EqualFold(values["Hidden"], "true") {
		return ""
	}
	executable := values["TryExec"]
	if executable == "" {
		executable = values["Exec"]
	}
	name, rest := nextDesktopArgument(executable)
	if filepath.Base(name) != "env" {
		return name
	}
	// Snap starts its applications as "env NAME=value /snap/bin/command". The
	// variables only help the desktop match windows to launchers.
	for name, rest = nextDesktopArgument(rest); name != ""; name, rest = nextDesktopArgument(rest) {
		if name == "-u" || name == "--unset" {
			_, rest = nextDesktopArgument(rest)
		} else if !strings.HasPrefix(name, "-") && !strings.Contains(name, "=") {
			return name
		}
	}
	return ""
}

// nextDesktopArgument splits the first argument off an Exec value.
func nextDesktopArgument(command string) (argument, rest string) {
	match := firstDesktopExecutable.FindStringSubmatch(command)
	if len(match) == 0 {
		return "", ""
	}
	argument = match[1] + match[2] + match[3] // only one alternative matches
	return escapedDesktopCharacter.ReplaceAllString(argument, "$1"), command[len(match[0]):]
}
