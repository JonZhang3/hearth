package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// WatchSettingsFile applies edits made to config.toml outside Hearth, which
// the store notices when it rereads the file. settingsChanged receives
// application settings that changed, for owners outside the Registry.
func (s ProviderConfiguration) WatchSettingsFile(settingsChanged func(previous, next c.ProviderApplicationSettings)) {
	s.Storage.providers.SetChanged(func(previous, next providerSettingsState) {
		go s.applyExternal(previous, next, settingsChanged)
	})
}

// applyExternal adds, changes and stops instances as the file now says. An
// instance removed from the file only stops: its accounts and sign-in stay, so
// putting the table back, or undoing a typo, brings it back as it was.
func (s ProviderConfiguration) applyExternal(previous, next providerSettingsState, settingsChanged func(previous, next c.ProviderApplicationSettings)) {
	ctx := context.Background()
	report := func(id string, err error) {
		if err != nil {
			fmt.Fprintf(os.Stderr, "hearth: apply config.toml change to Provider %s: %v\n", id, err)
		}
	}
	for _, config := range next.instances {
		if before, ok := previous.instance(config.InstanceID); ok && sameProviderConfig(before, config) {
			continue
		}
		_, err := s.Queue.Run(config.InstanceID, func() (any, error) {
			current, err := s.Registry.Config(config.InstanceID)
			if err != nil {
				return nil, err
			}
			if current != nil {
				return nil, s.apply(ctx, *current, config, func() error { return nil })
			}
			var adapter *ProviderProbeAdapter
			if config.Enabled {
				if adapter, err = s.Factory(config); err != nil {
					return nil, err
				}
			}
			if adapter != nil && s.FindProgram != nil {
				s.FindProgram(ctx, config)
			}
			if err := s.Registry.RegisterConfiguration(config); err != nil {
				return nil, err
			}
			if err := s.Registry.ReplaceAdapter(config, adapter, nil); err != nil {
				return nil, err
			}
			if adapter != nil {
				_, err = s.Registry.Refresh(ctx, config.InstanceID)
			}
			return nil, err
		})
		report(config.InstanceID, err)
	}
	for _, config := range previous.instances {
		if _, ok := next.instance(config.InstanceID); ok {
			continue
		}
		_, err := s.Queue.Run(config.InstanceID, func() (any, error) {
			current, err := s.Registry.Config(config.InstanceID)
			if err != nil || current == nil {
				return nil, err
			}
			if err := s.Registry.ReplaceAdapter(*current, nil, nil); err != nil {
				return nil, err
			}
			s.Maintenance.Invalidate(config.InstanceID)
			s.Chats.cancelProviderExecutions(config.InstanceID)
			if s.Usage != nil {
				s.Usage.Invalidate(config.InstanceID)
			}
			s.Terminals.closeProviderTerminals(config.InstanceID)
			return nil, s.Registry.ForgetConfiguration(config.InstanceID)
		})
		report(config.InstanceID, err)
	}
	if settingsChanged != nil {
		left, _ := json.Marshal(previous.settings)
		right, _ := json.Marshal(next.settings)
		if !bytes.Equal(left, right) {
			settingsChanged(previous.settings, next.settings)
		}
	}
}

func sameProviderConfig(left, right c.ProviderInstanceConfig) bool {
	a, errA := json.Marshal(left)
	b, errB := json.Marshal(right)
	return errA == nil && errB == nil && bytes.Equal(a, b)
}
