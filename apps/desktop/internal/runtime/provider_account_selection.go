package runtime

import (
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProviderAccountSelection composes the account-service queue with RuntimeHost's
// quiet discovery and detached quota refresh. The queue must be shared with
// login/removal operations for the same Provider instance.
type ProviderAccountSelection struct {
	executions *ProviderAccountExecutions
	snapshots  *ProviderAccountSnapshots
	queue      *KeyedOperationQueue
	refresh    func(string) error
	usage      func(string, *string) error
}

func NewProviderAccountSelection(executions *ProviderAccountExecutions, snapshots *ProviderAccountSnapshots, queue *KeyedOperationQueue, refresh func(string) error, usage func(string, *string) error) *ProviderAccountSelection {
	if executions == nil || snapshots == nil || queue == nil || refresh == nil || usage == nil {
		panic("account selection requires shared owners and refresh effects")
	}
	return &ProviderAccountSelection{executions, snapshots, queue, refresh, usage}
}
func (s *ProviderAccountSelection) Select(input c.ProviderAccountSelectionInput) (*c.ProviderAccountState, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	checked, err := c.ParseProviderAccountSelectionInput(raw)
	if err != nil {
		return nil, err
	}
	value, err := s.queue.Run(checked.ProviderInstanceID, func() (any, error) {
		configs, err := s.snapshots.storage.ListProviders()
		if err != nil {
			return nil, err
		}
		var config *c.ProviderInstanceConfig
		for _, candidate := range configs {
			if candidate.InstanceID == checked.ProviderInstanceID {
				copy := candidate
				config = &copy
				break
			}
		}
		if config == nil {
			return nil, errors.New("Provider instance does not exist.")
		}
		if _, ok := providerAccountLayoutOf(config.Kind); !ok {
			return nil, unsupportedAccounts()
		}
		owner := s.executions
		if c.ProviderSharesLogin(config.Kind) {
			// The Provider's own sign-in is always one of the accounts here, or
			// becomes one, so there is none to go back to.
			if checked.AccountID == nil {
				return nil, errors.New("Provider account does not exist.")
			}
			if err := owner.logins.Select(*config, *checked.AccountID); err != nil {
				return nil, err
			}
			return s.snapshots.Snapshot(*config)
		}
		owner.mu.Lock()
		if checked.AccountID != nil {
			if owner.removing[*checked.AccountID] {
				owner.mu.Unlock()
				return nil, errors.New("Provider account does not exist.")
			}
			account, err := owner.storage.GetProviderAccount(*checked.AccountID)
			if err != nil {
				owner.mu.Unlock()
				return nil, err
			}
			if account == nil || account.Summary.ProviderInstanceID != checked.ProviderInstanceID {
				owner.mu.Unlock()
				return nil, errors.New("Provider account does not exist.")
			}
		}
		err = owner.storage.SaveProviderAccountSelection(checked.ProviderInstanceID, checked.AccountID)
		owner.mu.Unlock()
		if err != nil {
			return nil, err
		}
		// Snapshot failure does not roll back the accepted durable selection.
		return s.snapshots.Snapshot(*config)
	})
	if err != nil {
		return nil, err
	}
	state := value.(*c.ProviderAccountState)
	_ = s.refresh(checked.ProviderInstanceID)
	go func() { _ = s.usage(checked.ProviderInstanceID, checked.AccountID) }()
	return state, nil
}

// refreshSelected reads the Provider and its usage again for an account that
// became the default outside a request.
func (s *ProviderAccountSelection) refreshSelected(instance string, account *string) {
	go func() {
		_ = s.refresh(instance)
		_ = s.usage(instance, account)
	}()
}

func (s *ProviderAccountSelection) Handle(request c.Request) (any, error) {
	if request.Method != "provider.accounts.select" {
		return nil, errors.New("unsupported account selection method")
	}
	input, err := c.ParseProviderAccountSelectionInput(request.Params)
	if err != nil {
		return nil, err
	}
	return s.Select(*input)
}
