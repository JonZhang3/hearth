package runtime

import (
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProviderBaseEnvironment is what every Provider process inherits: the
// Runtime's whole environment. Configured variables and launch overrides are
// applied over it.
func ProviderBaseEnvironment(source map[string]string) map[string]string {
	result := maps.Clone(source)
	if result == nil {
		result = map[string]string{}
	}
	return result
}

// ExpandProviderHome resolves paths against the Runtime's home/cwd, never a
// Provider binding that may override HOME after account layout preparation.
func ExpandProviderHome(value, home, cwd string) string {
	if value == "~" {
		return home
	}
	if strings.HasPrefix(value, "~/") {
		return filepath.Join(home, value[2:])
	}
	if filepath.IsAbs(value) {
		return value
	}
	return filepath.Join(cwd, value)
}

// BuildProviderEnvironment is the environment a Provider process starts
// with: the Runtime's environment, the instance's home, its configured
// variables, then overrides. A nil override value deletes the variable.
func BuildProviderEnvironment(config c.ProviderInstanceConfig, source map[string]string, overrides map[string]*string, home, cwd string) (map[string]string, error) {
	if !filepath.IsAbs(home) || !filepath.IsAbs(cwd) {
		return nil, fmt.Errorf("Provider environment requires absolute Runtime home and working directory")
	}
	raw, err := json.Marshal(config)
	if err != nil {
		return nil, err
	}
	normalized, err := c.ParseProviderInstanceConfig(raw)
	if err != nil {
		return nil, err
	}
	config = *normalized
	environment := ProviderBaseEnvironment(source)
	unset := func(name string) {
		delete(environment, name)
		// Windows reads names without regard to case; drop every other spelling.
		if runtime.GOOS == "windows" {
			for inherited := range environment {
				if strings.EqualFold(inherited, name) {
					delete(environment, inherited)
				}
			}
		}
	}
	set := func(name, value string) {
		unset(name)
		environment[name] = value
	}
	if config.Kind == "codex" && config.HomePath != nil && *config.HomePath != "" {
		set("CODEX_HOME", codexConfiguredHome(config, home, cwd))
	} else if config.Kind == "claude" && config.HomePath != nil && *config.HomePath != "" {
		path := ExpandProviderHome(*config.HomePath, home, cwd)
		set("HOME", path)
		// Claude Code finds its home there on Windows. HOME stays for what it runs,
		// such as Git.
		if runtime.GOOS == "windows" {
			set("USERPROFILE", path)
		}
	}
	for _, variable := range config.EnvironmentVariables {
		value := variable.Value
		if variable.Source != "" {
			// One the Runtime lacks has no value to give the Provider, which
			// must not take an inherited variable of the same name for it.
			inherited, ok := providerSourceVariable(source, variable.Source)
			if !ok {
				unset(variable.Name)
				continue
			}
			value = inherited
		}
		if variable.Secret != "" {
			if value, err = openProviderSecret(variable.Secret); err != nil {
				return nil, err
			}
		}
		set(variable.Name, value)
	}
	for name, value := range overrides {
		if value == nil {
			unset(name)
		} else {
			environment[name] = *value
		}
	}
	return environment, nil
}

// providerHomeVariable names the variable that a Provider takes its home from.
// Claude Code reads USERPROFILE on Windows, where a HOME set for other
// programs, such as Git, can name another folder. So does Antigravity.
func providerHomeVariable(kind string) string {
	if (kind == "claude" || kind == "antigravity") && runtime.GOOS == "windows" {
		return "USERPROFILE"
	}
	return "HOME"
}

// providerHome is the home of a Provider launched with env, or home when env
// names none.
func providerHome(kind string, env map[string]string, home string) string {
	return mcpFirst(env[providerHomeVariable(kind)], home)
}

// providerSourceVariable reads a variable of the Runtime's environment.
func providerSourceVariable(source map[string]string, name string) (string, bool) {
	value, ok := source[name]
	if !ok && runtime.GOOS == "windows" {
		for candidate, found := range source {
			if strings.EqualFold(candidate, name) {
				return found, true
			}
		}
	}
	return value, ok
}

// BuildProviderTerminalEnvironment prepares the Provider environment for an
// interactive PTY. Chat and maintenance keep their original environment.
func BuildProviderTerminalEnvironment(config c.ProviderInstanceConfig, source map[string]string, overrides map[string]*string, home, cwd string) (map[string]string, error) {
	environment, err := BuildProviderEnvironment(config, source, overrides, home, cwd)
	if err != nil {
		return nil, err
	}
	// MyGo supplies terminal capabilities before applying Env. An empty value
	// or TERM=dumb from the launcher must not override those PTY defaults, and
	// its NO_COLOR describes its own output. One the instance sets stays.
	plain := slices.ContainsFunc(config.EnvironmentVariables, func(variable c.ProviderEnvironmentVariable) bool {
		return variable.Name == "NO_COLOR" || runtime.GOOS == "windows" && strings.EqualFold(variable.Name, "NO_COLOR")
	})
	for name, value := range environment {
		key := name
		if runtime.GOOS == "windows" {
			key = strings.ToUpper(name)
		}
		if key == "TERM" && (value == "" || value == "dumb") || key == "COLORTERM" && value == "" || key == "NO_COLOR" && !plain {
			delete(environment, name)
		}
	}
	if _, account := overrides["PI_CODING_AGENT_DIR"]; config.Kind == "pi" && !account {
		environment["PI_CODING_AGENT_DIR"] = providerPiAgentDir(config, home, cwd)
	}
	return environment, nil
}

func providerPiAgentDir(config c.ProviderInstanceConfig, home, cwd string) string {
	agentDir := "~/.pi/agent"
	if config.AgentDir != nil && *config.AgentDir != "" {
		agentDir = *config.AgentDir
	}
	return ExpandProviderHome(agentDir, home, cwd)
}
