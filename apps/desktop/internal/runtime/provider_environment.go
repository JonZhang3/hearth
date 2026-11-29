package runtime

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

var providerPublicEnvironmentNames = func() map[string]bool {
	result := map[string]bool{}
	for _, name := range strings.Fields("PATH PATHEXT HOME USERPROFILE APPDATA LOCALAPPDATA HOMEDRIVE HOMEPATH SYSTEMROOT WINDIR COMSPEC SHELL USER LOGNAME TMPDIR TMP TEMP LANG LANGUAGE LC_ALL LC_COLLATE LC_CTYPE LC_MESSAGES LC_MONETARY LC_NUMERIC LC_TIME LC_ADDRESS LC_IDENTIFICATION LC_MEASUREMENT LC_NAME LC_PAPER LC_TELEPHONE TZ HTTP_PROXY HTTPS_PROXY ALL_PROXY NO_PROXY SSL_CERT_FILE SSL_CERT_DIR NODE_EXTRA_CA_CERTS TERM COLORTERM") {
		result[name] = true
	}
	return result
}()

// ProviderBaseEnvironment inherits only the original shared OS/network/locale
// allowlist. Provider credentials and startup flags require explicit bindings.
func ProviderBaseEnvironment(source map[string]string) map[string]string {
	result := map[string]string{}
	for name, value := range source {
		canonical := strings.ToUpper(name)
		if !providerPublicEnvironmentNames[canonical] {
			continue
		}
		lowerProxy := name == strings.ToLower(canonical) && (canonical == "HTTP_PROXY" || canonical == "HTTPS_PROXY" || canonical == "ALL_PROXY" || canonical == "NO_PROXY")
		if runtime.GOOS == "windows" || name == canonical || name == "SystemRoot" || lowerProxy {
			result[name] = value
		}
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

// BuildProviderEnvironment follows providerEnvironment. Nil override values
// delete variables; absent source bindings also delete inherited targets.
// Shadow-home preparation can create the same shared directories as the original.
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
	if config.Kind == "codex" {
		codexHome, err := prepareProviderCodexHome(config, home, cwd)
		if err != nil {
			return nil, err
		}
		if codexHome != "" {
			environment["CODEX_HOME"] = codexHome
		}
	} else if config.Kind == "claude" && config.HomePath != nil && *config.HomePath != "" {
		environment["HOME"] = ExpandProviderHome(*config.HomePath, home, cwd)
	}
	bindings, err := providerOrderedBindings(config.EnvironmentVariables)
	if err != nil {
		return nil, err
	}
	for _, binding := range bindings {
		value, exists := source[binding.SourceName]
		// process.env property reads are case-insensitive on Windows; the filtered
		// destination remains a normal, case-sensitive record as in the original.
		if !exists && runtime.GOOS == "windows" {
			for name, candidate := range source {
				if strings.EqualFold(name, binding.SourceName) {
					value, exists = candidate, true
					break
				}
			}
		}
		if exists {
			environment[binding.TargetName] = value
		} else {
			delete(environment, binding.TargetName)
		}
	}
	for name, value := range overrides {
		if value == nil {
			delete(environment, name)
		} else {
			environment[name] = *value
		}
	}
	return environment, nil
}

// BuildProviderTerminalEnvironment prepares the Provider environment for an
// interactive PTY. Chat and maintenance keep their original environment.
func BuildProviderTerminalEnvironment(config c.ProviderInstanceConfig, source map[string]string, overrides map[string]*string, home, cwd string) (map[string]string, error) {
	environment, err := BuildProviderEnvironment(config, source, overrides, home, cwd)
	if err != nil {
		return nil, err
	}
	// MyGo supplies terminal capabilities before applying Env. An empty value
	// or TERM=dumb from the launcher must not override those PTY defaults.
	for name, value := range environment {
		key := name
		if runtime.GOOS == "windows" {
			key = strings.ToUpper(name)
		}
		if key == "TERM" && (value == "" || value == "dumb") || key == "COLORTERM" && value == "" {
			delete(environment, name)
		}
	}
	if config.Kind == "pi" {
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

func prepareProviderCodexHome(config c.ProviderInstanceConfig, home, cwd string) (string, error) {
	shared := "~/.codex"
	if config.HomePath != nil && *config.HomePath != "" {
		shared = *config.HomePath
	}
	shared = filepath.Clean(ExpandProviderHome(shared, home, cwd))
	if config.ShadowHomePath == nil || *config.ShadowHomePath == "" {
		if config.HomePath != nil && *config.HomePath != "" {
			return shared, nil
		}
		return "", nil
	}
	shadow := filepath.Clean(ExpandProviderHome(*config.ShadowHomePath, home, cwd))
	kind := "codex"
	if shadow == shared {
		return "", &c.RuntimeError{Code: "INVALID_PROVIDER_CONFIG", Message: "Codex shadow home must differ from CODEX_HOME.", Provider: &kind}
	}
	if runtime.GOOS == "windows" {
		return "", fmt.Errorf("Codex shadow-home junction preparation has not been implemented on Windows")
	}
	if err := os.MkdirAll(shared, 0777); err != nil {
		return "", err
	}
	if err := os.MkdirAll(shadow, 0777); err != nil {
		return "", err
	}
	for _, name := range []string{"sessions", "archived_sessions", "sqlite", "shell_snapshots", "worktrees", "skills", "plugins", "cache", "logs"} {
		target, link := filepath.Join(shared, name), filepath.Join(shadow, name)
		if err := os.MkdirAll(target, 0777); err != nil {
			return "", err
		}
		if _, err := os.Stat(link); err != nil {
			if err = os.Symlink(target, link); err != nil {
				return "", err
			}
			continue
		}
		state, err := os.Lstat(link)
		if err != nil {
			return "", err
		}
		linked := ""
		if state.Mode()&os.ModeSymlink != 0 {
			linked, err = os.Readlink(link)
			if err != nil {
				return "", err
			}
			if !filepath.IsAbs(linked) {
				linked = filepath.Join(shadow, linked)
			}
			linked = filepath.Clean(linked)
		}
		if state.Mode()&os.ModeSymlink == 0 || linked != target {
			return "", &c.RuntimeError{Code: "INVALID_PROVIDER_CONFIG", Message: fmt.Sprintf("Codex shadow home entry %s conflicts with shared state.", name), Provider: &kind}
		}
	}
	return shadow, nil
}
