package runtime

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// providerAccountLayout is how one Provider kind keeps its managed accounts.
// Each account has a directory of its own under the Runtime's account root,
// which holds only its sign-in; everything else is the instance's, shared by
// all its accounts and by the Provider's own sign-in.
type providerAccountLayout struct {
	// credentials are the files of the account directory holding its
	// sign-in, put back when a new sign-in fails.
	credentials []string
	// environment returns the variables that run the instance as the account
	// whose directory is path. Credentials the Runtime inherits are removed:
	// they would sign in as someone else.
	environment func(o *ProviderAccountExecutions, config c.ProviderInstanceConfig, path string) map[string]*string
	// materialize links the account directory to the shared data.
	materialize func(o *ProviderAccountExecutions, config c.ProviderInstanceConfig, path string) error
	// signedIn reports an account directory holding a sign-in.
	signedIn func(o *ProviderAccountExecutions, path string) bool
}

// claudeBackendVariables send Claude's requests somewhere other than to the
// signed-in account.
var claudeBackendVariables = []string{"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY", "CLAUDE_CODE_USE_MANTLE", "CLAUDE_CODE_USE_GATEWAY", "CLAUDE_CODE_USE_ANTHROPIC_AWS", "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD", "ANTHROPIC_BASE_URL"}

var providerAccountLayouts = map[string]providerAccountLayout{
	"codex": {
		credentials: []string{"auth.json"},
		environment: func(o *ProviderAccountExecutions, config c.ProviderInstanceConfig, path string) map[string]*string {
			overrides := map[string]*string{"CODEX_HOME": &path, "OPENAI_API_KEY": nil, "CODEX_API_KEY": nil, "CODEX_ACCESS_TOKEN": nil}
			if !providerVariableConfigured("CODEX_SQLITE_HOME", config, o.environment()) {
				shared := codexSharedHome(config, o.environment(), o.home, o.cwd)
				overrides["CODEX_SQLITE_HOME"] = &shared
			}
			return overrides
		},
		materialize: func(o *ProviderAccountExecutions, config c.ProviderInstanceConfig, path string) error {
			// Without the instance's environment its home is unknown.
			if _, err := BuildProviderEnvironment(config, o.environment(), nil, o.home, o.cwd); err != nil {
				return err
			}
			return codexAccountHome.materialize(codexSharedHome(config, o.environment(), o.home, o.cwd), path)
		},
		signedIn: func(_ *ProviderAccountExecutions, path string) bool {
			_, err := os.Stat(filepath.Join(path, "auth.json"))
			return err == nil
		},
	},
	"claude": {
		credentials: []string{".credentials.json", ".claude.json", ".config.json"},
		environment: func(_ *ProviderAccountExecutions, config c.ProviderInstanceConfig, path string) map[string]*string {
			overrides := map[string]*string{"CLAUDE_CONFIG_DIR": &path, "CLAUDE_SECURESTORAGE_CONFIG_DIR": &path, "ANTHROPIC_API_KEY": nil, "ANTHROPIC_AUTH_TOKEN": nil, "CLAUDE_CODE_OAUTH_TOKEN": nil, "AWS_BEARER_TOKEN_BEDROCK": nil}
			// An inherited backend would run, and bill, in the account's
			// place. One the instance configures is the person's choice.
			for _, name := range claudeBackendVariables {
				if !providerVariableConfigured(name, config, nil) {
					overrides[name] = nil
				}
			}
			return overrides
		},
		materialize: func(o *ProviderAccountExecutions, config c.ProviderInstanceConfig, path string) error {
			return o.prepareClaudeAccount(config, path)
		},
		signedIn: func(o *ProviderAccountExecutions, path string) bool {
			return o.keychain.HasManagedCredential(path)
		},
	},
	// Antigravity has one sign-in per computer, which sharedLogins replaces: an
	// account's directory holds only its saved copy.
	"antigravity": {
		credentials: []string{sharedLoginFile},
		environment: func(*ProviderAccountExecutions, c.ProviderInstanceConfig, string) map[string]*string { return nil },
		materialize: func(*ProviderAccountExecutions, c.ProviderInstanceConfig, string) error { return nil },
		signedIn: func(_ *ProviderAccountExecutions, path string) bool {
			_, ok := readSavedLogin(StoredProviderAccount{AuthPath: path})
			return ok
		},
	},
	"grok": {
		credentials: []string{"auth.json"},
		environment: func(_ *ProviderAccountExecutions, _ c.ProviderInstanceConfig, path string) map[string]*string {
			return map[string]*string{"GROK_HOME": &path, "XAI_API_KEY": nil}
		},
		materialize: func(o *ProviderAccountExecutions, config c.ProviderInstanceConfig, path string) error {
			env, err := BuildProviderEnvironment(config, o.environment(), nil, o.home, o.cwd)
			if err != nil {
				return err
			}
			return grokAccountHome.materialize(grokDirectory(env, o.home, o.cwd), path)
		},
		signedIn: func(_ *ProviderAccountExecutions, path string) bool {
			return readGrokAccountIdentity(path) != nil
		},
	},
	"pi": {
		credentials: []string{"auth.json"},
		environment: func(o *ProviderAccountExecutions, config c.ProviderInstanceConfig, path string) map[string]*string {
			overrides := map[string]*string{"PI_CODING_AGENT_DIR": &path}
			shared := providerPiAgentDir(config, o.home, o.cwd)
			if !providerVariableConfigured("PI_CODING_AGENT_SESSION_DIR", config, o.environment()) && !piSettingsChooseSessions(shared) {
				// Pi names its sessions by their path, so every account
				// writes them where the Provider's own sign-in does:
				// setPiAccountSessions adds the folder of the directory.
				sessions := filepath.Join(shared, "sessions")
				overrides["PI_CODING_AGENT_SESSION_DIR"] = &sessions
			}
			return overrides
		},
		materialize: func(o *ProviderAccountExecutions, config c.ProviderInstanceConfig, path string) error {
			return piAccountHome.materialize(providerPiAgentDir(config, o.home, o.cwd), path)
		},
		signedIn: func(_ *ProviderAccountExecutions, path string) bool {
			return len(readPiBackends(filepath.Join(path, "auth.json"))) > 0
		},
	},
}

func providerAccountLayoutOf(kind string) (providerAccountLayout, bool) {
	if !c.ProviderSupportsAccounts(kind) {
		return providerAccountLayout{}, false
	}
	layout, ok := providerAccountLayouts[kind]
	return layout, ok
}

var errUnsupportedAccounts = errors.New("This Provider does not support managed accounts.")

// unsupportedAccounts is the error for an instance whose kind holds no accounts.
func unsupportedAccounts() error { return errUnsupportedAccounts }

// piAccountHome keeps a Pi account's credentials, and the model catalog that
// depends on them, in the account's agent directory.
var piAccountHome = accountHome{
	provider: "Pi",
	signIn:   "auth.json",
	private: func(name string) bool {
		return name == "auth.json" || name == "auth.json.lock" || name == "models-store.json"
	},
	local:   []string{".DS_Store"},
	created: []string{"sessions"},
}

// grokAccountHome keeps a Grok account's sign-in, and the settings that its team
// prescribes, in the account's own directory.
var grokAccountHome = accountHome{
	provider: grokName,
	signIn:   "auth.json",
	private: func(name string) bool {
		return strings.HasPrefix(name, "auth.json") || strings.HasPrefix(name, "auth-") || strings.HasPrefix(name, "managed_config") || name == "requirements.toml"
	},
	local:   []string{".DS_Store", "leader.sock", "leader.lock"},
	created: []string{"sessions", "agent-host"},
}

// readGrokAccountIdentity tells who is signed in in a Grok directory, or nil if
// nobody is.
func readGrokAccountIdentity(directory string) *codexAccountIdentity {
	raw, err := os.ReadFile(filepath.Join(directory, "auth.json"))
	if err != nil {
		return nil
	}
	var signIns map[string]map[string]any // By the service that issued each.
	if json.Unmarshal(raw, &signIns) != nil {
		return nil
	}
	var identity *codexAccountIdentity
	for _, issuer := range slices.Sorted(maps.Keys(signIns)) {
		entry := signIns[issuer]
		if accountString(entry, "key") == nil {
			continue
		}
		if email := accountString(entry, "email"); identity == nil || identity.Email == nil && email != nil {
			identity = &codexAccountIdentity{Email: email, OrganizationID: firstAccountString(accountString(entry, "team_id"), accountString(entry, "organization_id")),
				OrganizationName: firstAccountString(accountString(entry, "team_name"), accountString(entry, "organization_name"))}
		}
	}
	return identity
}

// piSessionFolder is the folder Pi keeps the sessions of a directory in.
func piSessionFolder(cwd string) string {
	return "--" + strings.NewReplacer("/", "-", "\\", "-", ":", "-").Replace(strings.TrimLeft(cwd, "/\\")) + "--"
}

// setPiAccountSessions completes the environment of a Pi account that runs in
// cwd. Pi writes straight into a session directory it is given, so it is
// given the folder its own layout has for cwd.
func setPiAccountSessions(env map[string]string, overrides map[string]*string, cwd string) {
	if root := overrides["PI_CODING_AGENT_SESSION_DIR"]; root != nil {
		env["PI_CODING_AGENT_SESSION_DIR"] = filepath.Join(*root, piSessionFolder(cwd))
	}
}

// readPiBackends lists the model providers a Pi auth.json holds credentials for.
func readPiBackends(path string) []string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var entries map[string]json.RawMessage
	if json.Unmarshal(raw, &entries) != nil {
		return nil
	}
	var backends []string
	for name := range entries {
		if c.ValidProviderAccountBackend(name) {
			backends = append(backends, name)
		}
	}
	slices.Sort(backends)
	return backends
}

// piSettingsChooseSessions reports a Pi agent directory whose settings name
// where sessions are kept: every account reads the same settings.
func piSettingsChooseSessions(agentDir string) bool {
	raw, err := os.ReadFile(filepath.Join(agentDir, "settings.json"))
	if err != nil {
		return false
	}
	var settings map[string]any
	if json.Unmarshal(raw, &settings) != nil {
		return false
	}
	dir, _ := settings["sessionDir"].(string)
	return strings.TrimSpace(dir) != ""
}

// providerVariableConfigured reports a variable the instance or the Runtime
// sets, which an account then leaves as it is.
func providerVariableConfigured(name string, config c.ProviderInstanceConfig, source map[string]string) bool {
	for _, variable := range config.EnvironmentVariables {
		if variable.Name == name || runtime.GOOS == "windows" && strings.EqualFold(variable.Name, name) {
			return true
		}
	}
	for key, value := range source {
		if (key == name || runtime.GOOS == "windows" && strings.EqualFold(key, name)) && strings.TrimSpace(value) != "" {
			return true
		}
	}
	return false
}

// accountEnvironment returns the variables that run config as the account in
// path, without preparing its directory.
func (o *ProviderAccountExecutions) accountEnvironment(config c.ProviderInstanceConfig, path string) map[string]*string {
	layout, ok := providerAccountLayoutOf(config.Kind)
	if !ok {
		return nil
	}
	return maps.Clone(layout.environment(o, config, path))
}

// prepareClaudeAccount links the account's configuration directory to the
// shared one and copies the shared MCP and trust choices into its state.
func (o *ProviderAccountExecutions) prepareClaudeAccount(config c.ProviderInstanceConfig, path string) error {
	env, err := BuildProviderEnvironment(config, o.environment(), nil, o.home, o.cwd)
	if err != nil {
		return err
	}
	shared := env["CLAUDE_CONFIG_DIR"]
	relocated := shared != "" && filepath.IsAbs(shared)
	if !relocated {
		shared = filepath.Join(providerHome("claude", env, o.home), ".claude")
	}
	stateRoot := shared
	if !relocated {
		// The state-file helper uses nullish fallback, unlike config-dir truthiness.
		var ok bool
		stateRoot, ok = env[providerHomeVariable("claude")]
		if !ok {
			stateRoot = o.home
		}
	}
	return o.claude.Prepare(shared, filepath.Join(stateRoot, ".claude.json"), path)
}
