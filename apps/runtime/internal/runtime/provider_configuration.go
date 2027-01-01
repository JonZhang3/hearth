package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProviderConfiguration owns edits to the registered native instances.
// Managed-account removal requires its account owner.
type ProviderConfiguration struct {
	Storage     *SQLiteStorage
	Registry    *ProviderRegistryState
	Maintenance *ProviderMaintenance
	Factory     func(c.ProviderInstanceConfig) (*ProviderProbeAdapter, error)
	// FindProgram, if set, prepares PATH before a Provider that was turned on or
	// changed is first probed.
	FindProgram func(context.Context, c.ProviderInstanceConfig)
	Chats       *ChatService
	Terminals   *TerminalService
	MCP         *McpSettings
	Queue       *KeyedOperationQueue
	Accounts    *ProviderAccountRuntime
	Usage       *ProviderUsage
}

// Update only handles local configuration; SSH has separate instance ownership.
func (s ProviderConfiguration) Update(ctx context.Context, request c.Request) (any, error) {
	if len(request.Host) > 0 {
		host, err := c.ParseExecutionHost(request.Host)
		if err != nil {
			return nil, err
		}
		if host.Kind != "local" {
			return nil, sshPromptError("PROVIDER_NOT_AVAILABLE", "Remote Provider configuration requires the owning host.")
		}
	}
	input, err := c.ParseProviderConfigurationRequest(request.Method, request.Params)
	if err != nil {
		return nil, err
	}
	patch := input.(c.ProviderConfigurationUpdateParams).Patch
	var id string
	_ = json.Unmarshal(patch["instanceId"], &id)
	return s.Queue.Run(id, func() (any, error) {
		current, err := s.Registry.Config(id)
		if err != nil {
			return nil, err
		}
		if current == nil {
			return nil, sshPromptError("PROVIDER_NOT_FOUND", "Provider instance is not configured.")
		}
		next, err := ApplyProviderSettingsPatch(*current, patch)
		if err != nil {
			return nil, err
		}
		if err := s.apply(ctx, *current, *next, func() error { return s.Storage.UpsertProvider(*next) }); err != nil {
			return nil, err
		}
		entries, err := s.Registry.ListNativeSettings()
		if err != nil {
			return nil, err
		}
		for i := range entries {
			if entries[i].Config.InstanceID == id {
				return &entries[i], nil
			}
		}
		return nil, errors.New("updated Provider missing from Registry")
	})
}

// apply moves the Registry from current to next. persist saves next once its
// adapter exists, so a factory failure leaves the saved configuration as it was.
func (s ProviderConfiguration) apply(ctx context.Context, current, next c.ProviderInstanceConfig, persist func() error) error {
	id := next.InstanceID
	previous, err := ProviderModelCatalogFingerprint(current)
	if err != nil {
		return err
	}
	updated, err := ProviderModelCatalogFingerprint(next)
	if err != nil {
		return err
	}
	switchAdapter := current.Enabled != next.Enabled || previous != updated
	var adapter *ProviderProbeAdapter
	if switchAdapter && next.Enabled {
		adapter, err = s.Factory(next)
		if err != nil {
			return err
		}
	}
	if err = persist(); err != nil {
		return err
	}
	if adapter != nil && s.FindProgram != nil {
		s.FindProgram(ctx, next)
	}
	if switchAdapter || !next.Enabled {
		if err := s.Registry.ReplaceAdapter(next, adapter, nil); err != nil {
			return err
		}
	} else if err := s.Registry.UpdatePresentation(next); err != nil {
		return err
	}
	if switchAdapter {
		if s.Usage != nil {
			s.Usage.Invalidate(id)
		}
		s.Maintenance.Invalidate(id)
		// A local OpenCode service drains running turns before adopting new launch settings.
		drainOpenCode := current.Kind == "opencode" && next.Kind == "opencode" && next.Enabled && current.ServerURL == nil && next.ServerURL == nil
		if !drainOpenCode {
			s.Chats.cancelProviderExecutions(id)
		}
		if adapter != nil {
			if s.Usage != nil {
				s.Usage.RefreshActive()
			}
			if _, err := s.Registry.Refresh(ctx, id); err != nil {
				return err
			}
		}
	}
	return nil
}

// Delete removes an instance after checking that the native host owns all of
// its resources. Instances with stored accounts require the account owner.
func (s ProviderConfiguration) Delete(request c.Request) (any, error) {
	if len(request.Host) > 0 {
		host, err := c.ParseExecutionHost(request.Host)
		if err != nil {
			return nil, err
		}
		if host.Kind != "local" {
			return nil, sshPromptError("PROVIDER_NOT_AVAILABLE", "Remote Provider configuration requires the owning host.")
		}
	}
	input, err := c.ParseProviderConfigurationRequest(request.Method, request.Params)
	if err != nil {
		return nil, err
	}
	id := input.(c.ProviderConfigurationDeleteParams).InstanceID
	if isDefaultProviderInstance(id) {
		return nil, sshPromptError("PROVIDER_DEFAULT_DELETE", "Default Provider instances cannot be deleted.")
	}
	return s.Queue.Run(id, func() (any, error) {
		config, err := s.Registry.Config(id)
		if err != nil {
			return nil, err
		}
		if config == nil {
			settings, err := s.Storage.GetProviderApplicationSettings()
			return &c.ProviderConfigurationDeleteResult{Settings: settings}, err
		}
		storedAccounts, err := s.Storage.ListProviderAccounts(id)
		if err != nil {
			return nil, err
		}
		if len(storedAccounts) > 0 && s.Accounts == nil {
			return nil, sshPromptError("PROVIDER_ACCOUNT_NOT_READY", "This Provider still owns managed accounts.")
		}
		for _, account := range storedAccounts {
			accountID := account.Summary.AccountID
			s.Accounts.executions.SetRemoving(accountID, true)
			defer s.Accounts.executions.SetRemoving(accountID, false)
			if err := s.Terminals.CloseAccountTerminals(id, accountID); err != nil {
				return nil, err
			}
			if err := s.Chats.CloseAccountExecutions(id, accountID); err != nil {
				return nil, err
			}
		}
		if s.MCP != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			err := s.MCP.DetachProvider(ctx, id)
			cancel()
			if err != nil {
				return nil, err
			}
		}
		if err := s.Registry.ReplaceAdapter(*config, nil, nil); err != nil {
			return nil, err
		}
		s.Maintenance.Invalidate(id)
		s.Chats.cancelProviderExecutions(id)
		result, err := s.Storage.deleteProvider(id)
		if err != nil {
			if config.Enabled {
				if adapter, createErr := s.Factory(*config); createErr == nil {
					_ = s.Registry.ReplaceAdapter(*config, adapter, nil)
				}
			}
			return nil, err
		}
		for _, account := range storedAccounts {
			s.Accounts.removal.removeManagedPath(*config, account.Summary.AccountID, account.AuthPath)
		}
		if s.Usage != nil {
			s.Usage.Invalidate(id)
		}
		s.Terminals.closeProviderTerminals(id)
		return result, s.Registry.ForgetConfiguration(id)
	})
}
