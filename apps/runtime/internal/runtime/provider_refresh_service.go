package runtime

import (
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProviderRefreshRegistry binds the original Registry operations. Refresh must
// finish admitted readiness probes (including their commit/publication paths),
// and return errors without treating failed discovery as successful readiness.
type ProviderRefreshRegistry struct {
	Refresh                func(*string) ([]c.ProviderSnapshot, error)
	GetApplicationSettings func() (*c.ProviderApplicationSettings, error)
	RefreshMaintenance     func(string, bool) error
	ListSettings           func() ([]c.ProviderSettingsEntry, error)
}

type ProviderRefreshService struct{ registry ProviderRefreshRegistry }

func NewProviderRefreshService(registry ProviderRefreshRegistry) *ProviderRefreshService {
	if registry.Refresh == nil || registry.GetApplicationSettings == nil || registry.RefreshMaintenance == nil || registry.ListSettings == nil {
		panic("Provider refresh requires complete Registry operations")
	}
	return &ProviderRefreshService{registry: registry}
}

// RefreshSettings reads preferences after readiness probes finish, then forces
// release discovery only when enabled. A targeted refresh still returns the full
// settings list; errors stop the sequence without undoing committed probe state.
func (service *ProviderRefreshService) RefreshSettings(instanceID *string) ([]c.ProviderSettingsEntry, error) {
	if _, err := service.registry.Refresh(instanceID); err != nil {
		return nil, err
	}
	settings, err := service.registry.GetApplicationSettings()
	if err != nil {
		return nil, err
	}
	if settings.CheckForUpdates {
		id := ""
		if instanceID != nil {
			id = *instanceID
		}
		if err = service.registry.RefreshMaintenance(id, true); err != nil {
			return nil, err
		}
	}
	return service.registry.ListSettings()
}
func (service *ProviderRefreshService) Handle(_ context.Context, request c.Request) (any, error) {
	input, err := c.ParseProviderRefreshRequest(request.Method, request.Params)
	if err != nil {
		return nil, err
	}
	return service.RefreshSettings(input.InstanceID)
}
