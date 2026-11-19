package runtime

import (
	"context"
	"io"
	"net/http"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProviderMaintenanceRegistry owns the live Registry state needed by maintenance.
// Snapshot must return a detached value; callbacks may run concurrently across
// instances. PublishSnapshot uses current application settings and readiness.
type ProviderMaintenanceRegistry struct {
	GetConfig              func(string) (*c.ProviderInstanceConfig, error)
	ListConfigs            func() ([]c.ProviderInstanceConfig, error)
	Snapshot               func(string) *c.ProviderSnapshot
	BackgroundStopped      func() bool
	PublishSnapshot        func(c.ProviderSnapshot, c.ProviderInstanceConfig) error
	Refresh                func(string) ([]c.ProviderSnapshot, error)
	GetApplicationSettings func() (*c.ProviderApplicationSettings, error)
}

// NativeProviderMaintenance binds one shared discovery cache, confirmation owner,
// real process runners and Registry reconciliation. Reuse it for all requests;
// constructing one per RPC would lose one-time approvals and manager serialization.
type NativeProviderMaintenance struct {
	discovery   *ProviderMaintenanceDiscovery
	service     *ProviderMaintenanceService
	registry    ProviderMaintenanceRegistry
	stopNetwork func()
}

// NewNativeProviderMaintenance wires production readers and runners. The optional
// HTTP client controls transport only; callers cannot supply executable commands.
func NewNativeProviderMaintenance(registry ProviderMaintenanceRegistry, probes *ProviderProbeTasks, client *http.Client) *NativeProviderMaintenance {
	if registry.GetConfig == nil || registry.ListConfigs == nil || registry.Snapshot == nil || registry.BackgroundStopped == nil || registry.PublishSnapshot == nil || registry.Refresh == nil || registry.GetApplicationSettings == nil || probes == nil {
		panic("native maintenance requires the complete Provider Registry lifecycle")
	}
	client, stopNetwork := managedProviderMaintenanceClient(client)
	readers := NativeProviderMaintenanceDiscoveryEffects(client)
	owner := &NativeProviderMaintenance{discovery: NewProviderMaintenanceDiscovery(readers, nil), registry: registry, stopNetwork: stopNetwork}
	operations := NewProviderMaintenanceOperations(registry.GetConfig, readers.ResolveUpdateCommand, nil)
	owner.service = NewProviderMaintenanceService(operations, probes, ProviderMaintenanceExecutionEffects{
		RunCommand: RunNativeProviderMaintenanceCommand,
		RunInstaller: func(command ProviderMaintenanceCommand, config c.ProviderInstanceConfig) (ProviderMaintenanceOutput, error) {
			return runNativeProviderInstaller(client, command, config)
		},
		Invalidate: owner.discovery.Invalidate,
	}, ProviderMaintenanceLifecycle{Refresh: registry.Refresh, GetApplicationSettings: registry.GetApplicationSettings, RefreshMaintenance: func(id string) error { return owner.Refresh(id, false) }})
	return owner
}

// Close cancels this owner's discovery/download requests, including a response
// whose headers arrived but whose body stalled. It never closes a shared client.
func (owner *NativeProviderMaintenance) Close() { owner.stopNetwork() }

func managedProviderMaintenanceClient(source *http.Client) (*http.Client, func()) {
	client := http.Client{}
	var owned *http.Transport
	if source != nil {
		client = *source
	} else {
		owned = http.DefaultTransport.(*http.Transport).Clone()
		owned.Proxy = nil
		client.Transport = owned
	}
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	ctx, cancel := context.WithCancel(context.Background())
	client.Transport = maintenanceTransport{ctx: ctx, base: base}
	return &client, func() {
		cancel()
		if owned != nil {
			owned.CloseIdleConnections()
		}
	}
}

type maintenanceTransport struct {
	ctx  context.Context
	base http.RoundTripper
}

func (transport maintenanceTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithCancel(request.Context())
	stop := context.AfterFunc(transport.ctx, cancel)
	if transport.ctx.Err() != nil {
		cancel()
	}
	release := func() { stop(); cancel() }
	response, err := transport.base.RoundTrip(request.Clone(ctx))
	if err != nil {
		release()
		return nil, err
	}
	response.Body = &maintenanceResponseBody{ReadCloser: response.Body, release: release}
	return response, nil
}

type maintenanceResponseBody struct {
	io.ReadCloser
	release func()
}

func (body *maintenanceResponseBody) Close() error {
	defer body.release()
	return body.ReadCloser.Close()
}

// Refresh follows Registry refreshMaintenance: disabled instances are excluded,
// each captured snapshot is republished after discovery unless background work
// stopped, and one failed task does not cancel other instances already started.
// An empty instanceID refreshes every enabled instance.
func (owner *NativeProviderMaintenance) Refresh(instanceID string, force bool) error {
	configs, err := owner.registry.ListConfigs()
	if err != nil {
		return err
	}
	type task struct {
		config   c.ProviderInstanceConfig
		snapshot *c.ProviderSnapshot
	}
	tasks := make([]task, 0, len(configs))
	for _, config := range configs {
		if config.Enabled && (instanceID == "" || config.InstanceID == instanceID) {
			tasks = append(tasks, task{config, owner.registry.Snapshot(config.InstanceID)})
		}
	}
	done := make(chan error, len(tasks))
	for _, item := range tasks {
		go func() {
			var version *string
			if item.snapshot != nil {
				version = item.snapshot.Version
			}
			err := owner.discovery.Refresh(item.config, version, force)
			if err == nil && item.snapshot != nil && !owner.registry.BackgroundStopped() {
				err = owner.registry.PublishSnapshot(*item.snapshot, item.config)
			}
			done <- err
		}()
	}
	for range tasks {
		if err := <-done; err != nil {
			return err
		}
	}
	return nil
}

// Info projects the same cache refreshed by Registry and invalidated by execution.
func (owner *NativeProviderMaintenance) Info(config c.ProviderInstanceConfig, version *string) (*c.ProviderMaintenanceInfo, error) {
	return owner.discovery.Info(config, version)
}

// Invalidate is called when Registry configuration changes or an instance is removed.
func (owner *NativeProviderMaintenance) Invalidate(instanceID string) {
	owner.discovery.Invalidate(instanceID)
}

// Handle accepts only the original typed prepare/execute RPC envelopes.
func (owner *NativeProviderMaintenance) Handle(ctx context.Context, request c.Request) (any, error) {
	return owner.service.Handle(ctx, request)
}
