package runtime

import (
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"time"
)

func queueProviderProbe(bus *RuntimeEventBus, config c.ProviderInstanceConfig, committed CommittedProviderProbe, maintenance c.ProviderMaintenanceInfo) (c.RuntimeEventEnvelope, func(), error) {
	provider := config.Kind
	event := &c.ProviderChangedEvent{EventID: uuid.NewString(), Type: "provider.changed", CreatedAt: time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), Provider: &provider, ProviderInstanceID: config.InstanceID, Payload: c.ProviderChangedPayload{Snapshot: committed.Snapshot, TerminalLaunchable: committed.TerminalLaunchable, ApplicationSettings: committed.ApplicationSettings, Maintenance: maintenance}}
	return bus.queue(c.RuntimeEvent{Type: event.Type, ProviderChanged: event})
}
