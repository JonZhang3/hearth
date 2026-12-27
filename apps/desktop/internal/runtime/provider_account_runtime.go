package runtime

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProviderAccountRuntimeEffects connects account mutations to the actual host
// lifecycle. No no-op defaults are supplied for process teardown or quota work.
type ProviderAccountRuntimeEffects struct {
	Context                context.Context
	Queue                  *KeyedOperationQueue
	CloseTerminals         func(string, string) error
	DisposeAdapter         func(string, string) error
	RefreshProvider        func(string) error
	RefreshAccountUsage    func(string, *string) error
	RefreshInstanceUsage   func(string) error
	RefreshAllAccountUsage func(string) error
	Warn                   func(string, error)
	// Remote is set on an SSH host, where a sign-in cannot open a browser or
	// receive a callback on this machine's loopback address.
	Remote bool
	// Changed reports accounts that changed on their own, as when one
	// reached its limit. It may be nil.
	Changed func(instance string)
}

// ProviderAccountRuntime composes the migrated account operations with one queue
// and execution owner. Authentication shares its queue and credential lifecycle;
// it is not a replacement for the complete RuntimeHost dispatch/lifecycle.
type ProviderAccountRuntime struct {
	storage                *SQLiteStorage
	executions             *ProviderAccountExecutions
	snapshots              *ProviderAccountSnapshots
	selection              *ProviderAccountSelection
	removal                *ProviderAccountRemoval
	queue                  *KeyedOperationQueue
	logins                 *accountLoginTasks
	authentication         *accountAuthentication
	refreshAllAccountUsage func(string) error
	onChange               func(string)
	remote                 bool
	// rotationMu guards an instance's order and cooldowns, which reaching a
	// limit changes outside the queue.
	rotationMu sync.Mutex
}

// NewProviderAccountRuntime creates the private account root and requires the
// host to supply every lifecycle effect before accepting account mutations.
func NewProviderAccountRuntime(storage *SQLiteStorage, root, home, cwd string, environment func() map[string]string, effects ProviderAccountRuntimeEffects) (*ProviderAccountRuntime, error) {
	if storage == nil || environment == nil || effects.CloseTerminals == nil || effects.DisposeAdapter == nil || effects.RefreshProvider == nil || effects.RefreshAccountUsage == nil || effects.RefreshInstanceUsage == nil || effects.RefreshAllAccountUsage == nil || effects.Warn == nil {
		return nil, errors.New("account Runtime requires complete lifecycle dependencies")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	if err := os.Chmod(root, 0700); err != nil {
		return nil, err
	}
	executions := NewProviderAccountExecutions(storage, root, home, cwd, environment)
	executions.logins.changed = effects.Changed
	keychain := NewClaudeAccountKeychain()
	snapshots := NewProviderAccountSnapshots(storage, executions, keychain, func(config c.ProviderInstanceConfig) (c.ProviderSystemAccountSummary, error) {
		return executions.ReadSystemAccount(config, keychain)
	})
	queue := effects.Queue
	if queue == nil {
		queue = &KeyedOperationQueue{}
	}
	owner := &ProviderAccountRuntime{storage: storage, executions: executions, snapshots: snapshots, queue: queue, logins: newAccountLoginTasks(queue), refreshAllAccountUsage: effects.RefreshAllAccountUsage, onChange: effects.Changed, remote: effects.Remote,
		selection: NewProviderAccountSelection(executions, snapshots, queue, effects.RefreshProvider, effects.RefreshAccountUsage),
		removal:   NewProviderAccountRemoval(storage, executions, snapshots, queue, keychain, effects.CloseTerminals, effects.DisposeAdapter, effects.RefreshProvider, effects.RefreshInstanceUsage, effects.Warn)}
	if effects.Context != nil {
		owner.logins.lifetime = effects.Context
	}
	command := &accountLoginCommand{owner: owner, run: providers.RunAccountCommand, runTerminal: runAccountTerminal}
	owner.authentication = &accountAuthentication{storage: storage, owner: owner, login: command.login}
	return owner, nil
}

// Executions supplies Chat and Terminal with the same account ownership as mutations.
func (r *ProviderAccountRuntime) Executions() *ProviderAccountExecutions { return r.executions }

// ResolveExecution shares the removal exclusion used by account mutations.
func (r *ProviderAccountRuntime) ResolveExecution(config c.ProviderInstanceConfig, requested **string) (*ProviderAccountExecution, error) {
	return r.executions.Resolve(config, requested)
}

// RemoveAll is the Registry's instance-deletion boundary, not a UI account
// action. Registry must dispose the instance/account adapters before calling it
// and delete the Provider configuration only after it succeeds.
func (r *ProviderAccountRuntime) RemoveAll(instance string) error {
	_, err := r.queue.Run(instance, func() (any, error) {
		configs, err := r.snapshots.storage.ListProviders()
		if err != nil {
			return nil, err
		}
		var config *c.ProviderInstanceConfig
		for _, candidate := range configs {
			if candidate.InstanceID == instance {
				config = &candidate
				break
			}
		}
		if config == nil {
			return nil, nil
		}
		if _, ok := providerAccountLayoutOf(config.Kind); !ok {
			return nil, nil
		}
		accounts, err := r.snapshots.storage.ListProviderAccounts(instance)
		if err != nil {
			return nil, err
		}
		for _, account := range accounts {
			if _, err := r.removal.storage.DeleteProviderAccount(account.Summary.AccountID); err != nil {
				return nil, err
			}
			r.removal.removeManagedPath(*config, account.Summary.AccountID, account.AuthPath)
		}
		if err := r.storage.DeleteProviderAccountRotation(instance); err != nil {
			return nil, err
		}
		return nil, r.executions.storage.SaveProviderAccountSelection(instance, nil)
	})
	return err
}

// Handle dispatches local account operations. The host must route SSH requests
// before calling this owner so remote mutations cannot target local storage.
func (r *ProviderAccountRuntime) Handle(request c.Request) (any, error) {
	if len(request.Host) > 0 {
		host, err := c.ParseExecutionHost(request.Host)
		if err != nil {
			return nil, err
		}
		if host.Kind != "local" {
			return nil, errors.New("Remote account request requires host routing.")
		}
	}
	switch request.Method {
	case "provider.accounts.add":
		input, err := c.ParseProviderAccountAddInput(request.Params)
		if err != nil {
			return nil, err
		}
		if config, err := r.accountConfig(input.ProviderInstanceID); err == nil && c.ProviderSharesLogin(config.Kind) {
			return r.completeLogin(input.ProviderInstanceID, func() (*c.ProviderAccountState, error) { return r.saveSharedLogin(config) })
		}
		return r.completeLogin(input.ProviderInstanceID, r.authentication.add(input.ProviderInstanceID, accountLoginRequest{Backend: input.Backend, APIKey: input.APIKey}))
	case "provider.accounts.rename":
		input, err := c.ParseProviderAccountRenameInput(request.Params)
		if err != nil {
			return nil, err
		}
		return r.rename(*input)
	case "provider.accounts.arrange":
		input, err := c.ParseProviderAccountRotationInput(request.Params)
		if err != nil {
			return nil, err
		}
		return r.arrange(*input)
	case "provider.accounts.setProject":
		input, err := c.ParseProviderAccountProjectInput(request.Params)
		if err != nil {
			return nil, err
		}
		return r.setProject(*input)
	case "provider.accounts.cancelAdd", "provider.accounts.loginProgress":
		input, err := c.ParseProviderAccountMutationInput(request.Params)
		if err != nil {
			return nil, err
		}
		switch request.Method {
		case "provider.accounts.cancelAdd":
			return &c.ProviderAccountCancelResult{Cancelled: r.logins.cancel(input.ProviderInstanceID)}, nil
		default:
			text, active, secret := r.logins.progress(input.ProviderInstanceID)
			return &c.ProviderAccountLoginProgress{Text: text, Active: active, Secret: secret}, nil
		}
	case "provider.accounts.loginInput":
		input, err := c.ParseProviderAccountLoginInput(request.Params)
		if err != nil {
			return nil, err
		}
		return nil, r.logins.writeInput(input.ProviderInstanceID, input.Value)
	case "provider.accounts.reauthenticate":
		input, err := c.ParseProviderAccountTargetInput(request.Params)
		if err != nil {
			return nil, err
		}
		result, err := r.completeLogin(input.ProviderInstanceID, r.authentication.reauthenticate(input.ProviderInstanceID, input.AccountID))
		if err == nil && result.Status == "completed" {
			// The account may have signed in anew because its limit is gone.
			if err := r.LimitLifted(input.ProviderInstanceID, &input.AccountID); err != nil {
				log.Printf("Provider account limit was not cleared: %v", err)
			}
		}
		return result, err
	case "provider.accounts.list":
		return r.snapshots.Handle(request)
	case "provider.accounts.select":
		return r.selection.Handle(request)
	case "provider.accounts.remove":
		return r.removal.Handle(request)
	default:
		return nil, errors.New("unsupported migrated account operation")
	}
}

// saveSharedLogin adds the account the instance's CLI is signed in to.
func (r *ProviderAccountRuntime) saveSharedLogin(config c.ProviderInstanceConfig) (*c.ProviderAccountState, error) {
	value, err := r.queue.Run(config.InstanceID, func() (any, error) {
		if err := r.executions.logins.Save(config); err != nil {
			return nil, err
		}
		return r.snapshots.Snapshot(config)
	})
	if err != nil {
		return nil, err
	}
	return value.(*c.ProviderAccountState), nil
}

// completeLogin mirrors RuntimeHost: cancellation/timeout are result statuses;
// ordinary failures propagate, and discovery/quota failure cannot undo login.
func (r *ProviderAccountRuntime) completeLogin(instance string, wait func() (*c.ProviderAccountState, error)) (*c.ProviderAccountLoginResult, error) {
	state, err := wait()
	if err != nil {
		var loginErr *providers.AccountLoginError
		if errors.As(err, &loginErr) {
			return &c.ProviderAccountLoginResult{Status: loginErr.Status}, nil
		}
		return nil, err
	}
	_ = r.removal.refresh(instance)
	go func() { _ = r.refreshAllAccountUsage(instance) }()
	return &c.ProviderAccountLoginResult{Status: "completed", State: state}, nil
}
