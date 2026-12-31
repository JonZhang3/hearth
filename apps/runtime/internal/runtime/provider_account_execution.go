package runtime

import (
	"errors"
	"log"
	"sync"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type ProviderAccountExecutionStorage interface {
	GetProviderAccount(string) (*StoredProviderAccount, error)
	GetWorktreeAccount(instance, worktree string) (*string, bool, error)
	sharedLoginStorage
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
	keychain        *ClaudeAccountKeychain
	logins          *sharedLogins
}

func NewProviderAccountExecutions(storage ProviderAccountExecutionStorage, root, home, cwd string, environment func() map[string]string) *ProviderAccountExecutions {
	if storage == nil || environment == nil {
		panic("account execution dependencies are required")
	}
	owner := &ProviderAccountExecutions{storage: storage, root: root, home: home, cwd: cwd, environment: environment, removing: map[string]bool{}, claude: NewClaudeAccountConfig(), keychain: NewClaudeAccountKeychain()}
	owner.logins = newSharedLogins(owner, storage)
	return owner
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
	if err != nil || selected == nil || o.removing[*selected] {
		return nil, err
	}
	return selected, nil
}
func (o *ProviderAccountExecutions) ActiveAccountID(instanceID string) (*string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.active(instanceID)
}

// moveSelection makes to the instance's default if from still is, and reports
// whether it did.
func (o *ProviderAccountExecutions) moveSelection(instanceID string, from, to *string) (bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	selected, err := o.active(instanceID)
	if err != nil || rotationKey(selected) != rotationKey(from) || to != nil && o.removing[*to] {
		return false, err
	}
	return true, o.storage.SaveProviderAccountSelection(instanceID, to)
}

// Resolve preserves undefined (nil outer pointer), explicit system default
// (nil inner pointer), and explicit managed account choices from the original API.
func (o *ProviderAccountExecutions) Resolve(config c.ProviderInstanceConfig, requested **string) (*ProviderAccountExecution, error) {
	if c.ProviderSharesLogin(config.Kind) {
		// It runs on the sign-in its CLI has, whichever account is asked for. A
		// failure to look at it is no reason not to run.
		if err := o.logins.Follow(config, true); err != nil {
			log.Printf("Provider account of %s was not checked: %v", config.InstanceID, err)
		}
		id, err := o.ActiveAccountID(config.InstanceID)
		return &ProviderAccountExecution{AccountID: id, Config: config, EnvironmentOverrides: map[string]*string{}}, err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	result := &ProviderAccountExecution{Config: config, EnvironmentOverrides: map[string]*string{}}
	if _, ok := providerAccountLayoutOf(config.Kind); !ok {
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

// PrepareAccounts links every account's directory to its instance's shared
// one. Accounts of earlier releases kept conversations to themselves, and
// those must be in place before another account continues them.
func (r *ProviderAccountRuntime) PrepareAccounts() {
	for _, config := range r.storage.ProviderSettings().Instances() {
		if _, ok := providerAccountLayoutOf(config.Kind); !ok || c.ProviderSharesLogin(config.Kind) {
			continue
		}
		accounts, err := r.storage.ListProviderAccounts(config.InstanceID)
		if err != nil {
			log.Printf("Provider accounts of %s were not prepared: %v", config.InstanceID, err)
			continue
		}
		for _, account := range accounts {
			id := &account.Summary.AccountID
			if _, err := r.executions.Resolve(config, &id); err != nil {
				log.Printf("Provider account %s was not prepared: %v", *id, err)
			}
		}
	}
}

// prepareManagedExecution is shared by new-account provisioning and execution
// selection, so both use the same instance-specific shared configuration.
func (o *ProviderAccountExecutions) prepareManagedExecution(config c.ProviderInstanceConfig, path string) (*ProviderAccountExecution, error) {
	layout, ok := providerAccountLayoutOf(config.Kind)
	if !ok {
		return nil, unsupportedAccounts()
	}
	if err := layout.materialize(o, config, path); err != nil {
		return nil, err
	}
	return &ProviderAccountExecution{Config: config, EnvironmentOverrides: o.accountEnvironment(config, path)}, nil
}
