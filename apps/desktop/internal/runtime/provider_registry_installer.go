package runtime

import (
	"context"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProviderRegistryInstaller owns the install/hydrate/subscribe/probe sequence.
// Factory must register the actual session adapter with its disposal owner;
// subscribe must connect that adapter's real events, not synthetic readiness.
type ProviderRegistryInstaller struct {
	state     *ProviderRegistryState
	cache     ProviderCacheReader
	factory   func(c.ProviderInstanceConfig) (*ProviderProbeAdapter, error)
	subscribe func(*ProviderProbeAdapter) error
}

func NewProviderRegistryInstaller(state *ProviderRegistryState, cache ProviderCacheReader, factory func(c.ProviderInstanceConfig) (*ProviderProbeAdapter, error), subscribe func(*ProviderProbeAdapter) error) (*ProviderRegistryInstaller, error) {
	if state == nil || cache == nil || factory == nil || subscribe == nil {
		return nil, errors.New("Provider installation requires state, cache, factory and event ownership")
	}
	return &ProviderRegistryInstaller{state, cache, factory, subscribe}, nil
}

// Install is directly usable as the configuration lifecycle's Install effect.
// Errors do not undo already installed authority, matching the original partial
// failure behavior; later teardown remains responsible for the adapter.
func (i *ProviderRegistryInstaller) Install(config c.ProviderInstanceConfig, generation uint64) error {
	adapter, err := i.factory(config)
	if err != nil {
		return err
	}
	if err := i.state.InstallPreparedAdapterFromCache(config, adapter, generation, i.cache); err != nil {
		return err
	}
	if err := i.subscribe(adapter); err != nil {
		return err
	}
	_, err = i.state.probes.Probe(context.Background(), adapter)
	return err
}
