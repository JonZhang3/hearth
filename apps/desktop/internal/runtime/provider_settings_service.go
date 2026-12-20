package runtime

import (
	"context"
	"encoding/json"
	"errors"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type ProviderApplicationSettingsStorage interface {
	GetProviderApplicationSettings() (*c.ProviderApplicationSettings, error)
	SaveProviderApplicationSettings(c.ProviderApplicationSettings) (*c.ProviderApplicationSettings, error)
}

// ProviderSettingsEffects binds the original Provider/agent/Terminal owners.
// KnownSelection must include the original unavailable-model/effort checks.
type ProviderSettingsEffects struct {
	KnownSelection            func(c.ModelSelection, bool) bool
	KnownCommitSelection      func(c.ModelSelection, bool) bool
	RefreshMaintenance        func() error
	RefreshUsage              func()
	EnsureAgentBridge         func(context.Context) error
	SetManagedHooksEnabled    func(context.Context, bool) error
	SuspendAgentStatusUpdates func()
}

type ProviderSettingsService struct {
	storage ProviderApplicationSettingsStorage
	effects ProviderSettingsEffects
	queue   *KeyedOperationQueue
}

func NewProviderSettingsService(storage ProviderApplicationSettingsStorage, effects ProviderSettingsEffects, queue *KeyedOperationQueue) *ProviderSettingsService {
	if storage == nil || queue == nil || effects.KnownSelection == nil || effects.RefreshMaintenance == nil {
		panic("Provider settings require storage, model validation and maintenance")
	}
	return &ProviderSettingsService{storage, effects, queue}
}

// Update follows the RuntimeHost and ProviderRegistry order. A hook failure after
// saving remains a failure without rolling back the already persisted preference.
func (s *ProviderSettingsService) Update(ctx context.Context, patch c.ProviderApplicationSettingsPatch) (*c.ProviderApplicationSettings, error) {
	raw, err := json.Marshal(patch)
	if err != nil {
		return nil, err
	}
	validated, err := c.ParseProviderApplicationSettingsPatch(raw)
	if err != nil {
		return nil, err
	}
	value, err := s.queue.Run("provider.applicationSettings", func() (any, error) {
		if _, changesHooks := validated["agentStatusHooksEnabled"]; changesHooks {
			if s.effects.EnsureAgentBridge == nil || s.effects.SetManagedHooksEnabled == nil || s.effects.SuspendAgentStatusUpdates == nil {
				return nil, errors.New("managed Agent status hooks are not available on this host")
			}
		}
		if s.effects.EnsureAgentBridge != nil {
			if err := s.effects.EnsureAgentBridge(ctx); err != nil {
				return nil, err
			}
		}
		current, err := s.storage.GetProviderApplicationSettings()
		if err != nil {
			return nil, err
		}
		next, err := c.ApplyProviderApplicationSettingsPatch(*current, validated)
		if err != nil {
			return nil, err
		}
		for _, item := range []struct {
			key, message string
			model        *c.ModelSelection
		}{
			{"defaultChatModel", "The selected default Chat model or effort is unavailable.", next.DefaultChatModel},
			{"chatTitleModel", "The selected title model is unavailable.", next.ChatTitleModel},
			{"commitMessageModel", "The selected commit-message model or effort is unavailable.", next.CommitMessageModel},
		} {
			known := s.effects.KnownSelection
			if item.key == "commitMessageModel" && s.effects.KnownCommitSelection != nil {
				known = s.effects.KnownCommitSelection
			}
			if _, changed := validated[item.key]; changed && item.model != nil && !known(*item.model, true) {
				return nil, sshPromptError("MODEL_NOT_FOUND", item.message)
			}
		}
		var saved *c.ProviderApplicationSettings
		if atomic, ok := s.storage.(interface {
			patchProviderApplicationSettings(c.ProviderApplicationSettingsPatch) (*c.ProviderApplicationSettings, *c.ProviderApplicationSettings, error)
		}); ok {
			current, saved, err = atomic.patchProviderApplicationSettings(validated)
		} else {
			saved, err = s.storage.SaveProviderApplicationSettings(*next)
		}
		if err != nil {
			return nil, err
		}
		if !current.CheckForUpdates && saved.CheckForUpdates {
			go func() { _ = s.effects.RefreshMaintenance() }()
		}
		if !current.AutoRefreshUsage && saved.AutoRefreshUsage && s.effects.RefreshUsage != nil {
			s.effects.RefreshUsage()
		}
		if _, updatesHooks := validated["agentStatusHooksEnabled"]; updatesHooks {
			if err := s.effects.SetManagedHooksEnabled(ctx, saved.AgentStatusHooksEnabled); err != nil {
				return nil, err
			}
			if !saved.AgentStatusHooksEnabled {
				s.effects.SuspendAgentStatusUpdates()
			}
		}
		return saved, nil
	})
	if err != nil {
		return nil, err
	}
	return value.(*c.ProviderApplicationSettings), nil
}

// Handle preserves the original get/update request envelope. RuntimeHost remains
// responsible for composing this service with the concrete Provider/Agent owners.
func (s *ProviderSettingsService) Handle(ctx context.Context, request c.Request) (any, error) {
	input, err := c.ParseProviderApplicationSettingsRequest(request.Method, request.Params)
	if err != nil {
		return nil, err
	}
	if request.Method == "provider.applicationSettings.get" {
		return s.storage.GetProviderApplicationSettings()
	}
	return s.Update(ctx, input.(c.ProviderApplicationSettingsUpdateInput).Patch)
}
