package runtime

import (
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo/plugins/terminal"
)

//go:embed assets/terminal-opencode-tui.js
var nativeOpenCodeTerminalTUI []byte

//go:embed assets/terminal-opencode2-tui.js
var nativeOpenCode2TerminalTUI []byte

// terminalOpenCode tells which OpenCode a Terminal runs, if any.
type terminalOpenCode int

const (
	terminalOpenCodeNone terminalOpenCode = iota
	terminalOpenCode1
	terminalOpenCode2
)

// TerminalAgentMode is the private subprocess entry for the Runtime PTY.
const TerminalAgentMode = "--terminal-agent"

type terminalAgentLaunch struct {
	Command     []string
	Environment []string
}

func prepareTerminalAgent(options *terminal.Options, command, env []string, observed terminalOpenCode) (string, error) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		options.Command, options.Env = command, env
		options.CleanEnv, options.ShellIntegration = true, false
		return "", nil
	}
	// Preserve PATH fallback when a candidate is missing or not executable.
	if _, err := exec.LookPath(command[0]); err != nil {
		return "", err
	}
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "hearth-terminal-agent-")
	if err != nil {
		return "", err
	}
	switch observed {
	case terminalOpenCode1:
		env, err = configureOpenCodeTerminalRoute(dir, env)
	case terminalOpenCode2:
		env, err = configureOpenCode2TerminalRoute(dir, env)
	}
	if err == nil {
		var data []byte
		data, err = json.Marshal(terminalAgentLaunch{Command: command, Environment: env})
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, "launch"), data, 0600)
		}
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	options.Command = []string{executable, TerminalAgentMode, dir}
	options.ShellIntegration = false
	return dir, nil
}

func configureOpenCodeTerminalRoute(dir string, env []string) ([]string, error) {
	const configKey = "OPENCODE_TUI_CONFIG="
	for _, entry := range env {
		if strings.HasPrefix(entry, configKey) {
			// An explicit override may contain relative resources and user plugins.
			return env, nil
		}
	}
	plugin, config := filepath.Join(dir, "hearth-terminal-tui.js"), filepath.Join(dir, "tui.json")
	if err := os.WriteFile(plugin, nativeOpenCodeTerminalTUI, 0600); err != nil {
		return nil, err
	}
	data, _ := json.Marshal(map[string][]string{"plugin": {plugin}})
	if err := os.WriteFile(config, data, 0600); err != nil {
		return nil, err
	}
	return append(env, configKey+config), nil
}

// configureOpenCode2TerminalRoute adds the observer to the plugins of the user's
// own terminal settings, which a list given in the environment replaces.
func configureOpenCode2TerminalRoute(dir string, env []string) ([]string, error) {
	const configKey = "OPENCODE_CLI_CONFIG_CONTENT"
	values := map[string]string{}
	for _, entry := range env {
		if name, value, ok := strings.Cut(entry, "="); ok {
			values[name] = value
		}
	}
	// It loads a directory by the name of its entry, and passes over files.
	plugin := filepath.Join(dir, "hearth-terminal")
	if err := os.Mkdir(plugin, 0700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(plugin, "tui.js"), nativeOpenCode2TerminalTUI, 0600); err != nil {
		return nil, err
	}
	config := map[string]json.RawMessage{}
	if text := values[configKey]; strings.TrimSpace(text) != "" && json.Unmarshal(maskMcpJSONC([]byte(text)), &config) != nil {
		return env, nil // OpenCode ignores it too, and an override of ours would not.
	}
	if config == nil { // "null" reads as no settings.
		config = map[string]json.RawMessage{}
	}
	listed, ok := config["plugins"]
	if !ok {
		var file struct{ Plugins json.RawMessage }
		raw, err := os.ReadFile(filepath.Join(openCodeGlobalConfigDir(values, values["HOME"]), "cli.json"))
		if err == nil && json.Unmarshal(maskMcpJSONC(raw), &file) == nil {
			listed = file.Plugins
		}
	}
	var plugins []json.RawMessage
	if len(listed) > 0 && json.Unmarshal(listed, &plugins) != nil {
		return env, nil
	}
	entry, _ := json.Marshal(map[string]any{"package": plugin, "options": map[string]string{"route": filepath.Join(dir, "opencode-route")}})
	config["plugins"], _ = json.Marshal(append(plugins, entry))
	raw, _ := json.Marshal(config)
	env = slices.DeleteFunc(slices.Clone(env), func(entry string) bool { return strings.HasPrefix(entry, configKey+"=") })
	return append(env, configKey+"="+string(raw)), nil
}

// RunTerminalAgent starts the Provider in the PTY's foreground group
// and reuses that PTY for the user's login shell after the Provider exits.
func RunTerminalAgent(dir string) error {
	if !filepath.IsAbs(dir) {
		return errors.New("terminal agent requires an absolute launch directory")
	}
	path := filepath.Join(dir, "launch")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	var launch terminalAgentLaunch
	if err := json.Unmarshal(data, &launch); err != nil || len(launch.Command) == 0 {
		return errors.New("invalid terminal agent launch")
	}
	return runTerminalAgent(dir, launch)
}
