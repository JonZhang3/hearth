package runtime

import (
	"encoding/json"
	"errors"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type ProviderAccountSnapshotStorage interface {
	ListProviders() ([]c.ProviderInstanceConfig, error)
	ListProviderAccounts(string) ([]StoredProviderAccount, error)
	ListProviderAccountRotation(string) ([]providerAccountRotationRow, error)
	ListProjectProviderAccounts(string) ([]c.ProviderAccountProject, error)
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
	layout, ok := providerAccountLayoutOf(config.Kind)
	if !ok {
		return nil, unsupportedAccounts()
	}
	if c.ProviderSharesLogin(config.Kind) {
		if err := s.executions.logins.Follow(config, false); err != nil {
			log.Printf("Provider account of %s was not checked: %v", config.InstanceID, err)
		}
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
				authenticated := layout.signedIn(s.executions, account.AuthPath)
				if config.Kind == "pi" {
					// Pi keeps each model provider's credentials in one file
					// the person may edit outside Hearth.
					if backends := readPiBackends(filepath.Join(account.AuthPath, "auth.json")); len(backends) > 0 {
						summary.Backends = backends
					}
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
	rotation, err := s.rotation(config.InstanceID, stored)
	if err != nil {
		return nil, err
	}
	projects, err := s.storage.ListProjectProviderAccounts(config.InstanceID)
	if err != nil {
		return nil, err
	}
	state := c.ProviderAccountState{ProviderInstanceID: config.InstanceID, Provider: config.Kind, Accounts: accounts, ActiveAccountID: selected, SystemDefault: system, Rotation: rotation, Projects: projects}
	raw, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return c.ParseProviderAccountState(raw)
}

// rotation lists every account of the instance in the order switching tries
// them: the stored order first, then the Provider's own sign-in and the
// accounts added since, oldest first. A cooldown that has passed is left out.
func (s *ProviderAccountSnapshots) rotation(instance string, accounts []StoredProviderAccount) ([]c.ProviderAccountRotationEntry, error) {
	rows, err := s.storage.ListProviderAccountRotation(instance)
	if err != nil {
		return nil, err
	}
	return providerAccountRotation(rows, accounts, time.Now()), nil
}

func providerAccountRotation(rows []providerAccountRotationRow, accounts []StoredProviderAccount, now time.Time) []c.ProviderAccountRotationEntry {
	present := map[string]bool{"": true}
	for _, account := range accounts {
		present[account.Summary.AccountID] = true
	}
	result := []c.ProviderAccountRotationEntry{}
	placed := map[string]bool{}
	add := func(key string, paused bool, until *string) {
		if !present[key] || placed[key] {
			return
		}
		placed[key] = true
		entry := c.ProviderAccountRotationEntry{Paused: paused}
		if key != "" {
			id := key
			entry.AccountID = &id
		}
		if until != nil {
			if at, err := time.Parse(time.RFC3339Nano, *until); err == nil && at.After(now) {
				value := *until
				entry.CooldownUntil = &value
			}
		}
		result = append(result, entry)
	}
	for _, row := range rows {
		add(row.key, row.paused, row.cooldownUntil)
	}
	add("", false, nil)
	added := slices.Clone(accounts)
	slices.SortStableFunc(added, func(a, b StoredProviderAccount) int {
		return strings.Compare(a.Summary.CreatedAt, b.Summary.CreatedAt)
	})
	for _, account := range added {
		add(account.Summary.AccountID, false, nil)
	}
	return result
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
		if _, ok := providerAccountLayoutOf(config.Kind); ok {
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

// NewHostProviderAccountSnapshots binds file and OS Keychain discovery for the
// production account list. It performs no credential lookup until a read occurs.
func NewHostProviderAccountSnapshots(storage ProviderAccountSnapshotStorage, executions *ProviderAccountExecutions) *ProviderAccountSnapshots {
	keychain := NewClaudeAccountKeychain()
	return NewProviderAccountSnapshots(storage, executions, keychain, func(config c.ProviderInstanceConfig) (c.ProviderSystemAccountSummary, error) {
		return executions.ReadSystemAccount(config, keychain)
	})
}
