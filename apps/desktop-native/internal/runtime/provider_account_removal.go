package runtime

import (
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"os"
	"path/filepath"
)

type ProviderAccountRemovalStorage interface{ DeleteProviderAccount(string) (bool, error) }

// ProviderAccountRemoval preserves the account-service teardown boundary. All
// account mutations must share queue and executions with account selection.
type ProviderAccountRemoval struct {
	storage                        ProviderAccountRemovalStorage
	executions                     *ProviderAccountExecutions
	snapshots                      *ProviderAccountSnapshots
	queue                          *KeyedOperationQueue
	keychain                       *ClaudeAccountKeychain
	closeTerminals, disposeAdapter func(string, string) error
	refresh                        func(string) error
	refreshUsage                   func(string) error
	warn                           func(string, error)
}

func NewProviderAccountRemoval(storage ProviderAccountRemovalStorage, executions *ProviderAccountExecutions, snapshots *ProviderAccountSnapshots, queue *KeyedOperationQueue, keychain *ClaudeAccountKeychain, closeTerminals, disposeAdapter func(string, string) error, refresh, refreshUsage func(string) error, warn func(string, error)) *ProviderAccountRemoval {
	if storage == nil || executions == nil || snapshots == nil || queue == nil || keychain == nil || closeTerminals == nil || disposeAdapter == nil || refresh == nil || refreshUsage == nil || warn == nil {
		panic("account removal requires shared owners and lifecycle effects")
	}
	return &ProviderAccountRemoval{storage, executions, snapshots, queue, keychain, closeTerminals, disposeAdapter, refresh, refreshUsage, warn}
}
func (s *ProviderAccountRemoval) Remove(instanceID, accountID string) (*c.ProviderAccountState, error) {
	if instanceID == "" {
		return nil, errors.New("Provider instance does not exist.")
	}
	if _, err := c.ParseProviderAccountID(accountID); err != nil {
		return nil, err
	}
	result, err := s.queue.Run(instanceID, func() (any, error) {
		configs, err := s.snapshots.storage.ListProviders()
		if err != nil {
			return nil, err
		}
		var config *c.ProviderInstanceConfig
		for _, candidate := range configs {
			if candidate.InstanceID == instanceID {
				copy := candidate
				config = &copy
				break
			}
		}
		if config == nil {
			return nil, errors.New("Provider instance does not exist.")
		}
		if config.Kind != "codex" && config.Kind != "claude" {
			return nil, errors.New("This Provider does not support managed accounts.")
		}
		owner := s.executions
		owner.mu.Lock()
		if owner.removing[accountID] {
			owner.mu.Unlock()
			return nil, errors.New("Provider account does not exist.")
		}
		account, err := owner.storage.GetProviderAccount(accountID)
		if err != nil {
			owner.mu.Unlock()
			return nil, err
		}
		if account == nil || account.Summary.ProviderInstanceID != instanceID {
			owner.mu.Unlock()
			return nil, errors.New("Provider account does not exist.")
		}
		owner.removing[accountID] = true
		owner.mu.Unlock()
		err = func() error {
			defer owner.SetRemoving(accountID, false)
			if err := s.closeTerminals(instanceID, accountID); err != nil {
				return err
			}
			if err := s.disposeAdapter(instanceID, accountID); err != nil {
				return err
			}
			selected, err := owner.storage.GetProviderAccountSelection(instanceID)
			if err != nil {
				return err
			}
			if selected != nil && *selected == accountID {
				if err := owner.storage.SaveProviderAccountSelection(instanceID, nil); err != nil {
					return err
				}
			}
			_, err = s.storage.DeleteProviderAccount(accountID)
			return err
		}()
		if err != nil {
			return nil, err
		}
		s.removeManagedPath(*config, accountID, account.AuthPath)
		return s.snapshots.Snapshot(*config)
	})
	if err != nil {
		return nil, err
	}
	_ = s.refresh(instanceID)
	go func() { _ = s.refreshUsage(instanceID) }()
	return result.(*c.ProviderAccountState), nil
}
func (s *ProviderAccountRemoval) removeManagedPath(config c.ProviderInstanceConfig, id, path string) {
	owned, err := AssertOwnedProviderAccountPath(s.executions.root, config, id, path)
	if err != nil {
		expected, resolveErr := resolveAccountPath(s.executions.root, config.Kind, config.InstanceID, id, "auth")
		actual, actualErr := filepath.Abs(path)
		if resolveErr != nil || actualErr != nil || expected != actual {
			s.warn("Refusing to remove an unsafe managed Provider account path.", err)
			return
		}
		if _, statErr := os.Stat(path); statErr != nil {
			return
		}
		s.warn("Refusing to remove an untrusted managed Provider account path.", err)
		return
	}
	if config.Kind == "claude" {
		s.keychain.DeleteManaged(owned)
	}
	// RemoveAll does not follow child symlinks into shared configuration.
	if err := os.RemoveAll(filepath.Dir(owned)); err != nil {
		s.warn("Failed to remove a managed Provider account path.", err)
	}
}

// Handle validates the complete mutation before entering teardown or persistence.
func (s *ProviderAccountRemoval) Handle(request c.Request) (any, error) {
	if request.Method != "provider.accounts.remove" {
		return nil, errors.New("unsupported account removal method")
	}
	input, err := c.ParseProviderAccountTargetInput(request.Params)
	if err != nil {
		return nil, err
	}
	return s.Remove(input.ProviderInstanceID, input.AccountID)
}
