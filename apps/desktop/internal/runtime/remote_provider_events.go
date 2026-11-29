package runtime

import (
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"sync"
)

type remoteProviderBinding struct {
	client   *RemoteRPCClient
	sequence uint64
	detach   func()
}

// RemoteProviderEvents republishes Provider discovery in the desktop event
// stream. Host identity comes from the bound connection, never the remote event.
// Bind after Relay readiness and before resuming events; Close before shutdown.
type RemoteProviderEvents struct {
	mu       sync.Mutex
	bus      *RuntimeEventBus
	bindings map[string]*remoteProviderBinding
	closed   bool
}

func NewRemoteProviderEvents(bus *RuntimeEventBus) *RemoteProviderEvents {
	if bus == nil {
		panic("remote Provider events require the desktop event bus")
	}
	return &RemoteProviderEvents{bus: bus, bindings: map[string]*remoteProviderBinding{}}
}
func (o *RemoteProviderEvents) Bind(hostID string, client *RemoteRPCClient) (func(), error) {
	if hostID == "" || client == nil {
		return nil, errors.New("remote Provider binding requires host and Relay")
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return nil, errors.New("remote Provider events are closed")
	}
	binding := &remoteProviderBinding{client: client}
	if previous := o.bindings[hostID]; previous != nil {
		previous.detach()
		if previous.client == client {
			binding.sequence = previous.sequence
		}
	}
	o.bindings[hostID] = binding
	detach := client.OnEventChecked(func(event c.RuntimeEventEnvelope) error { return o.receive(hostID, binding, event) })
	binding.detach = detach
	return func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		detach()
		if o.bindings[hostID] == binding {
			delete(o.bindings, hostID)
		}
	}, nil
}
func (o *RemoteProviderEvents) receive(hostID string, binding *remoteProviderBinding, event c.RuntimeEventEnvelope) error {
	if event.Event.Type != "provider.changed" || event.Event.ProviderChanged == nil {
		return nil
	}
	o.mu.Lock()
	if o.closed || o.bindings[hostID] != binding || event.Sequence <= binding.sequence {
		o.mu.Unlock()
		return nil
	}
	changed := *event.Event.ProviderChanged
	changed.Host = &c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &hostID}
	// Reserve the local sequence while connection authority is locked. Drain after
	// unlocking so event consumers may rebind without deadlocking this owner.
	_, drain, err := o.bus.queue(c.RuntimeEvent{Type: changed.Type, ProviderChanged: &changed})
	if err == nil {
		binding.sequence = event.Sequence
	}
	o.mu.Unlock()
	if drain != nil {
		drain()
	}
	return err
}
func (o *RemoteProviderEvents) Close() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return
	}
	o.closed = true
	for _, binding := range o.bindings {
		binding.detach()
	}
	o.bindings = nil
}
