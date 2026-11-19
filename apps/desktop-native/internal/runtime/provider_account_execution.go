package runtime

import (
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"path/filepath"
	"sync"
)

type ProviderAccountExecutionStorage interface {
	GetProviderAccount(string) (*StoredProviderAccount, error)
	GetProviderAccountSelection(string) (*string, error)
	SaveProviderAccountSelection(string, *string) error
}
type ProviderAccountExecution struct {
	AccountID            *string
	Config               c.ProviderInstanceConfig
	EnvironmentOverrides map[string]*string
}

// ProviderAccountExecutions owns the original account selection/removal boundary
// for future executions. It does not rebind running sessions when selection changes.
type ProviderAccountExecutions struct {
	mu              sync.Mutex
	storage         ProviderAccountExecutionStorage
	root, home, cwd string
	environment     func() map[string]string
	removing        map[string]bool
	claude          *ClaudeAccountConfig
}

func NewProviderAccountExecutions(storage ProviderAccountExecutionStorage, root, home, cwd string, environment func() map[string]string) *ProviderAccountExecutions {
	if storage == nil || environment == nil {
		panic("account execution dependencies are required")
	}
	return &ProviderAccountExecutions{storage: storage, root: root, home: home, cwd: cwd, environment: environment, removing: map[string]bool{}, claude: NewClaudeAccountConfig()}
}

// SetRemoving brackets the account service's removal lifecycle. A temporarily
// unavailable account must not erase its durable selection before removal settles.
func (o *ProviderAccountExecutions) SetRemoving(id string, value bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if value {
		o.removing[id] = true
	} else {
		delete(o.removing, id)
	}
}
func (o *ProviderAccountExecutions) active(instanceID string) (*string, error) {
	selected, err := o.storage.GetProviderAccountSelection(instanceID)
	if err != nil || selected == nil {
		return selected, err
	}
	if o.removing[*selected] {
		return nil, nil
	}
	account, err := o.storage.GetProviderAccount(*selected)
	if err != nil {
		return nil, err
	}
	if account != nil && account.Summary.ProviderInstanceID == instanceID {
		return selected, nil
	}
	if err := o.storage.SaveProviderAccountSelection(instanceID, nil); err != nil {
		return nil, err
	}
	return nil, nil
}
func (o *ProviderAccountExecutions) ActiveAccountID(instanceID string) (*string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.active(instanceID)
}

// Resolve preserves undefined (nil outer pointer), explicit system default
// (nil inner pointer), and explicit managed account choices from the original API.
func (o *ProviderAccountExecutions) Resolve(config c.ProviderInstanceConfig, requested **string) (*ProviderAccountExecution, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	result := &ProviderAccountExecution{Config: config, EnvironmentOverrides: map[string]*string{}}
	if config.Kind != "codex" && config.Kind != "claude" {
		return result, nil
	}
	var id *string
	var err error
	if requested == nil {
		id, err = o.active(config.InstanceID)
	} else {
		id = *requested
	}
	if err != nil {
		return nil, err
	}
	if id == nil || *id == "" {
		return result, nil
	}
	if o.removing[*id] {
		return nil, errors.New("Provider account does not exist.")
	}
	account, err := o.storage.GetProviderAccount(*id)
	if err != nil {
		return nil, err
	}
	if account == nil || account.Summary.ProviderInstanceID != config.InstanceID {
		return nil, errors.New("Provider account does not exist.")
	}
	if _, err := AssertOwnedProviderAccountPath(o.root, config, *id, account.AuthPath); err != nil {
		return nil, err
	}
	result, err = o.prepareManagedExecution(config, account.AuthPath)
	if err != nil {
		return nil, err
	}
	value := *id
	result.AccountID = &value
	return result, nil
}

// prepareManagedExecution is shared by new-account provisioning and execution
// selection, so both use the same instance-specific shared configuration.
func (o *ProviderAccountExecutions) prepareManagedExecution(config c.ProviderInstanceConfig, path string) (*ProviderAccountExecution, error) {
	result := &ProviderAccountExecution{Config: config}
	env, err := BuildProviderEnvironment(config, o.environment(), nil, o.home, o.cwd)
	if err != nil {
		return nil, err
	}
	fallback := env["HOME"]
	if fallback == "" {
		fallback = env["USERPROFILE"]
	}
	if fallback == "" {
		fallback = o.home
	}
	if config.Kind == "codex" {
		shared := env["CODEX_HOME"]
		if shared == "" || !filepath.IsAbs(shared) {
			shared = filepath.Join(fallback, ".codex")
		}
		if err := PrepareCodexAccountHome(shared, path); err != nil {
			return nil, err
		}
		result.Config.HomePath = &path
		result.Config.ShadowHomePath = nil
		result.EnvironmentOverrides = map[string]*string{"CODEX_HOME": &path, "OPENAI_API_KEY": nil, "CODEX_API_KEY": nil, "CODEX_ACCESS_TOKEN": nil}
	} else {
		shared := env["CLAUDE_CONFIG_DIR"]
		relocated := shared != "" && filepath.IsAbs(shared)
		if !relocated {
			shared = filepath.Join(fallback, ".claude")
		}
		stateRoot := shared
		if !relocated {
			// The state-file helper uses nullish fallback, unlike config-dir truthiness.
			var ok bool
			stateRoot, ok = env["HOME"]
			if !ok {
				stateRoot, ok = env["USERPROFILE"]
			}
			if !ok {
				stateRoot = o.home
			}
		}
		if err := o.claude.Prepare(shared, filepath.Join(stateRoot, ".claude.json"), path); err != nil {
			return nil, err
		}
		result.EnvironmentOverrides = map[string]*string{"CLAUDE_CONFIG_DIR": &path, "CLAUDE_SECURESTORAGE_CONFIG_DIR": &path, "ANTHROPIC_API_KEY": nil, "ANTHROPIC_AUTH_TOKEN": nil, "CLAUDE_CODE_OAUTH_TOKEN": nil, "AWS_BEARER_TOKEN_BEDROCK": nil}
	}
	return result, nil
}
