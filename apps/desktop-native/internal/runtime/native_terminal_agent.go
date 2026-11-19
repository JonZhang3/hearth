package runtime

import (
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo/plugins/terminal"
)

//go:embed assets/native-terminal-opencode-tui.js
var nativeOpenCodeTerminalTUI []byte

// NativeTerminalAgentMode is the private subprocess entry for the Runtime PTY.
const NativeTerminalAgentMode = "--terminal-agent"

type nativeTerminalAgentLaunch struct {
	Command     []string
	Environment []string
}

func prepareNativeTerminalAgent(options *terminal.Options, command, env []string, observeOpenCode bool) (string, error) {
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
	if observeOpenCode {
		env, err = configureOpenCodeTerminalRoute(dir, env)
	}
	if err == nil {
		var data []byte
		data, err = json.Marshal(nativeTerminalAgentLaunch{Command: command, Environment: env})
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, "launch"), data, 0600)
		}
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	options.Command = []string{executable, NativeTerminalAgentMode, dir}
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

// RunNativeTerminalAgent starts the Provider in the PTY's foreground group
// and reuses that PTY for the user's login shell after the Provider exits.
func RunNativeTerminalAgent(dir string) error {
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
	var launch nativeTerminalAgentLaunch
	if err := json.Unmarshal(data, &launch); err != nil || len(launch.Command) == 0 {
		return errors.New("invalid terminal agent launch")
	}
	return runNativeTerminalAgent(dir, launch)
}
