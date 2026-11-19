package runtimeclient

import (
	"encoding/json"
	"slices"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// OnProviderChanged delivers validated Provider events on the transport event
// dispatcher. UI consumers must dispatch onto their owning UI thread.
func (client *Client) OnProviderChanged(receive func(c.ProviderChangedEvent)) func() {
	if receive == nil {
		panic("Provider event listener is required")
	}
	return client.Subscribe(func(event c.RuntimeEventEnvelope) {
		if event.Event.ProviderChanged != nil {
			receive(detachProviderChanged(*event.Event.ProviderChanged))
		}
	})
}

type providerChangedListener struct {
	active  bool
	receive func(c.ProviderChangedEvent)
}

// OnProviderChanged retains the subscription across Runtime replacement. Events
// from a replaced Runtime cannot update the current Provider selection.
func (owner *Connection) OnProviderChanged(receive func(c.ProviderChangedEvent)) func() {
	if receive == nil {
		panic("Provider event listener is required")
	}
	listener := &providerChangedListener{active: true, receive: receive}
	owner.mu.Lock()
	if !owner.closed {
		owner.providers = append(owner.providers, listener)
	}
	owner.mu.Unlock()
	return func() {
		owner.mu.Lock()
		defer owner.mu.Unlock()
		listener.active = false
		owner.providers = slices.DeleteFunc(owner.providers, func(value *providerChangedListener) bool { return value == listener })
	}
}

func (owner *Connection) notifyProviderChanged(expected *Client, event c.ProviderChangedEvent) {
	owner.mu.Lock()
	if owner.closed || owner.client != expected {
		owner.mu.Unlock()
		return
	}
	listeners := slices.Clone(owner.providers)
	owner.mu.Unlock()
	for _, listener := range listeners {
		owner.mu.Lock()
		active := listener.active && !owner.closed && owner.client == expected
		owner.mu.Unlock()
		if active {
			listener.receive(detachProviderChanged(event))
		}
	}
}

// Transport validation has already established JSON-safe payloads. Separate
// copies keep one view's edits from changing another view's model selection.
func detachProviderChanged(event c.ProviderChangedEvent) c.ProviderChangedEvent {
	raw, err := json.Marshal(event)
	if err != nil {
		panic(err)
	}
	var result c.ProviderChangedEvent
	if err := json.Unmarshal(raw, &result); err != nil {
		panic(err)
	}
	return result
}
