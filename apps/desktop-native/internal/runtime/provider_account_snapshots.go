package runtime

import (
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"os"
	"path/filepath"
	"sync"
)

type ProviderAccountSnapshotStorage interface {
	ListProviders() ([]c.ProviderInstanceConfig, error)
	ListProviderAccounts(string) ([]StoredProviderAccount, error)
}

// ProviderAccountSnapshots projects account state without launching Provider
// CLIs. System identity discovery is required, not replaced by a placeholder.
// The execution owner supplies the same removal/selection boundary as launches.
type ProviderAccountSnapshots struct {
	storage    ProviderAccountSnapshotStorage
	executions *ProviderAccountExecutions
	keychain   *ClaudeAccountKeychain
	system     func(c.ProviderInstanceConfig) (c.ProviderSystemAccountSummary, error)
}

func NewProviderAccountSnapshots(storage ProviderAccountSnapshotStorage, executions *ProviderAccountExecutions, keychain *ClaudeAccountKeychain, system func(c.ProviderInstanceConfig) (c.ProviderSystemAccountSummary, error)) *ProviderAccountSnapshots {
	if storage == nil || executions == nil || keychain == nil || system == nil {
		panic("account snapshots require storage, execution, Keychain and system discovery owners")
	}
	return &ProviderAccountSnapshots{storage, executions, keychain, system}
}
func (s *ProviderAccountSnapshots) Snapshot(config c.ProviderInstanceConfig) (*c.ProviderAccountState, error) {
	if config.Kind != "codex" && config.Kind != "claude" {
		return nil, errors.New("Provider does not support managed accounts.")
	}
	stored, err := s.storage.ListProviderAccounts(config.InstanceID)
	if err != nil {
		return nil, err
	}
	accounts := make([]c.ProviderManagedAccountSummary, len(stored))
	var group sync.WaitGroup
	for i, account := range stored {
		group.Go(func() {
			summary := account.Summary
			summary.AuthStatus = "unavailable"
			if _, err := AssertOwnedProviderAccountPath(s.executions.root, config, summary.AccountID, account.AuthPath); err == nil {
				authenticated := false
				if config.Kind == "codex" {
					_, err := os.Stat(filepath.Join(account.AuthPath, "auth.json"))
					authenticated = err == nil
				} else {
					authenticated = s.keychain.HasManagedCredential(account.AuthPath)
				}
				summary.AuthStatus = "reauthentication_required"
				if authenticated {
					summary.AuthStatus = "authenticated"
				}
			}
			accounts[i] = summary
		})
	}
	group.Wait()
	selected, err := s.executions.ActiveAccountID(config.InstanceID)
	if err != nil {
		return nil, err
	}
	system, err := s.system(config)
	if err != nil {
		return nil, err
	}
	state := c.ProviderAccountState{ProviderInstanceID: config.InstanceID, Provider: config.Kind, Accounts: accounts, ActiveAccountID: selected, SystemDefault: system}
	raw, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return c.ParseProviderAccountState(raw)
}

// List includes disabled Codex/Claude instances, as the original account service
// does, and retains storage order despite concurrent credential checks.
func (s *ProviderAccountSnapshots) List() ([]c.ProviderAccountState, error) {
	configs, err := s.storage.ListProviders()
	if err != nil {
		return nil, err
	}
	supported := []c.ProviderInstanceConfig{}
	for _, config := range configs {
		if config.Kind == "codex" || config.Kind == "claude" {
			supported = append(supported, config)
		}
	}
	type result struct {
		index int
		state *c.ProviderAccountState
		err   error
	}
	completed := make(chan result, len(supported))
	for i, config := range supported {
		go func() { state, err := s.Snapshot(config); completed <- result{i, state, err} }()
	}
	states := make([]c.ProviderAccountState, len(supported))
	for range supported {
		value := <-completed
		if value.err != nil {
			return nil, value.err
		}
		states[value.index] = *value.state
	}
	return states, nil
}

// Handle is the local account-list dispatch after host routing has resolved it.
func (s *ProviderAccountSnapshots) Handle(request c.Request) (any, error) {
	if request.Method != "provider.accounts.list" {
		return nil, errors.New("unsupported account snapshot method")
	}
	if err := c.ParseEmptySessionInput(request.Params); err != nil {
		return nil, err
	}
	return s.List()
}

// NewNativeProviderAccountSnapshots binds file and OS Keychain discovery for the
// production account list. It performs no credential lookup until a read occurs.
func NewNativeProviderAccountSnapshots(storage ProviderAccountSnapshotStorage, executions *ProviderAccountExecutions) *ProviderAccountSnapshots {
	keychain := NewClaudeAccountKeychain()
	return NewProviderAccountSnapshots(storage, executions, keychain, func(config c.ProviderInstanceConfig) (c.ProviderSystemAccountSummary, error) {
		return executions.ReadSystemAccount(config, keychain)
	})
}
