package runtime

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// RunProviderMaintenanceCommand binds the actual owned environment and
// POSIX launch path to maintenance execution. Installer scripts retain their
// separate download/validation runner. Call this process runner only from the
// confirmed-operation executor; it does not obtain UI approval.
func RunProviderMaintenanceCommand(command ProviderMaintenanceCommand, config c.ProviderInstanceConfig, options ProviderMaintenanceCommandOptions) (ProviderMaintenanceOutput, error) {
	cwd, env, err := providerCommandEnvironment(command, config)
	if err != nil {
		return ProviderMaintenanceOutput{}, err
	}
	output, err := providers.RunCommand(command.Command, command.Args, providers.CommandOptions{Cwd: cwd, Env: env, Timeout: options.Timeout, MaxBuffer: options.MaxBuffer, WindowsHide: options.WindowsHide})
	return ProviderMaintenanceOutput{Stdout: output.Stdout, Stderr: output.Stderr}, err
}

func providerCommandEnvironment(command ProviderMaintenanceCommand, config c.ProviderInstanceConfig) (string, []string, error) {
	source := map[string]string{}
	for _, entry := range os.Environ() {
		if name, value, ok := strings.Cut(entry, "="); ok {
			source[name] = value
		}
	}
	if command.Path != "" {
		maps.DeleteFunc(source, func(name, _ string) bool {
			return name == "PATH" || runtime.GOOS == "windows" && strings.EqualFold(name, "PATH")
		})
		source["PATH"] = command.Path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		current, lookupErr := user.Current()
		if lookupErr != nil {
			return "", nil, err
		}
		home = current.HomeDir
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", nil, err
	}
	cwd, err = filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", nil, err
	}
	overrides := map[string]*string{}
	if command.Environment != nil && string(bytes.TrimSpace(command.Environment)) != "null" {
		var values map[string]json.RawMessage
		if err = json.Unmarshal(command.Environment, &values); err != nil {
			return "", nil, err
		}
		for name, raw := range values {
			var value string
			if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
				return "", nil, fmt.Errorf("maintenance environment %s must be a string", name)
			}
			if err = json.Unmarshal(raw, &value); err != nil {
				return "", nil, err
			}
			overrides[name] = &value
		}
	}
	environment, err := BuildProviderEnvironment(config, source, overrides, home, cwd)
	if err != nil {
		return "", nil, err
	}
	keys := make([]string, 0, len(environment))
	for key := range environment {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	env := make([]string, 0, len(keys))
	for _, key := range keys {
		env = append(env, key+"="+environment[key])
	}
	return cwd, env, nil
}
