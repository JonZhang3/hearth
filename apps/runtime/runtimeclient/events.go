package runtimeclient

import (
	c "github.com/JonZhang3/hearth/internal/contracts"
	"slices"
)

type eventListener struct {
	active  bool
	receive func(c.RuntimeEventEnvelope)
}

// Subscribe registers an ordered event listener. Callbacks run on the event
// dispatcher, never the transport reader, so they may request fresh Runtime data.
// UI owners must marshal their own updates onto the native UI thread.
func (client *Client) Subscribe(receive func(c.RuntimeEventEnvelope)) func() {
	if receive == nil {
		panic("Runtime event listener is required")
	}
	listener := &eventListener{active: true, receive: receive}
	client.mu.Lock()
	if client.closed == nil {
		client.listeners = append(client.listeners, listener)
	}
	client.mu.Unlock()
	return func() {
		client.mu.Lock()
		listener.active = false
		if !client.delivering {
			client.listeners = slices.DeleteFunc(client.listeners, func(l *eventListener) bool { return !l.active })
		}
		client.mu.Unlock()
	}
}

func (client *Client) enqueueEvent(event c.RuntimeEventEnvelope) {
	client.enqueueEventFrom(nil, event)
}

func (client *Client) enqueueEventFrom(source *Client, event c.RuntimeEventEnvelope) {
	client.mu.Lock()
	defer client.mu.Unlock()
	if client.supervisor != nil && client.supervisor.forwarding != source {
		return
	}
	if client.closed != nil || (client.hasSequence && event.Sequence <= client.lastSequence) {
		return
	}
	client.hasSequence = true
	client.lastSequence = event.Sequence
	client.eventQueue = append(client.eventQueue, event)
	select {
	case client.eventWake <- struct{}{}:
	default:
	}
}

func (client *Client) dispatchEvents() {
	for {
		select {
		case <-client.stopped:
			return
		case <-client.eventWake:
		}
		for {
			client.mu.Lock()
			if client.closed != nil || len(client.eventQueue) == 0 {
				client.mu.Unlock()
				break
			}
			event := client.eventQueue[0]
			client.eventQueue[0] = c.RuntimeEventEnvelope{}
			client.eventQueue = client.eventQueue[1:]
			client.delivering = true
			for index := 0; index < len(client.listeners); index++ {
				listener := client.listeners[index]
				if !listener.active || client.closed != nil {
					continue
				}
				client.mu.Unlock()
				listener.receive(event)
				client.mu.Lock()
			}
			client.delivering = false
			client.listeners = slices.DeleteFunc(client.listeners, func(l *eventListener) bool { return !l.active })
			client.mu.Unlock()
		}
	}
}
