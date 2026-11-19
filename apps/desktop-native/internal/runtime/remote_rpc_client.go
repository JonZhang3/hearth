package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"io"
	"slices"
	"sync"
	"time"
)

type RemoteEventCursor struct {
	Incarnation string
	Sequence    uint64
}
type remoteEventListener struct {
	active  bool
	receive func(c.RuntimeEventEnvelope) error
}
type remoteCloseListener struct {
	active  bool
	receive func()
}

// RemoteRPCClient composes one channel's liveness, operation receipts and event
// replay. Unsupported event/method families must be ported before enabling them.
type RemoteRPCClient struct {
	mu              sync.Mutex
	link            *RemoteRelayLink
	requests        *RemoteRPCRequests
	closed          bool
	eventSequence   uint64
	onGap           func()
	listeners       []*remoteEventListener
	closeListeners  []*remoteCloseListener
	buildCompatible bool
	delivering      bool
	closing         bool
}

func NewRemoteRPCClient(channel io.ReadWriteCloser, codec RemoteRPCCodec, handshakeTimeout time.Duration) *RemoteRPCClient {
	if codec == nil {
		panic("remote client requires method contracts")
	}
	client := &RemoteRPCClient{buildCompatible: true}
	initialized := make(chan struct{})
	client.link = NewRemoteRelayLink(channel, handshakeTimeout, func(raw json.RawMessage) error { <-initialized; return client.receive(raw) }, func(error) { <-initialized; client.fail() })
	client.requests = NewRemoteRPCRequests(codec, func(ctx context.Context) error { _, err := client.link.Ready(ctx); return err }, client.link.Send)
	close(initialized)
	return client
}
func (client *RemoteRPCClient) Ready(ctx context.Context) (*c.RemoteRelayHello, error) {
	return client.link.Ready(ctx)
}
func (client *RemoteRPCClient) Hello() *c.RemoteRelayHello {
	client.link.mu.Lock()
	defer client.link.mu.Unlock()
	if client.link.hello == nil {
		return nil
	}
	hello := *client.link.hello
	hello.Capabilities = append([]string{}, hello.Capabilities...)
	return &hello
}
func (client *RemoteRPCClient) IsClosed() bool { return client.link.IsClosed() }
func (client *RemoteRPCClient) BuildCompatible() bool {
	client.mu.Lock()
	defer client.mu.Unlock()
	return client.buildCompatible
}
func (client *RemoteRPCClient) SetBuildCompatible(value bool) {
	client.mu.Lock()
	client.buildCompatible = value
	client.mu.Unlock()
}
func (client *RemoteRPCClient) CheckHealth(ctx context.Context, timeout time.Duration) error {
	return client.link.CheckHealth(ctx, timeout)
}
func (client *RemoteRPCClient) Request(ctx context.Context, method string, params json.RawMessage, options RemoteRPCOptions) (any, error) {
	return client.requests.Request(ctx, method, params, options)
}
func (client *RemoteRPCClient) Close() { client.link.Close() }
func (client *RemoteRPCClient) OnEvent(receive func(c.RuntimeEventEnvelope)) func() {
	if receive == nil {
		panic("relay event listener is required")
	}
	return client.OnEventChecked(func(event c.RuntimeEventEnvelope) error { receive(event); return nil })
}

// OnEventChecked lets durable observers reject an event before its ACK. The
// original callback throws on storage failure; Go propagates that error to the
// decoder so replay cannot skip an event whose local observation did not finish.
func (client *RemoteRPCClient) OnEventChecked(receive func(c.RuntimeEventEnvelope) error) func() {
	if receive == nil {
		panic("relay event listener is required")
	}
	listener := &remoteEventListener{active: true, receive: receive}
	client.mu.Lock()
	client.listeners = append(client.listeners, listener)
	client.mu.Unlock()
	return func() {
		client.mu.Lock()
		listener.active = false
		if !client.delivering {
			client.listeners = slices.DeleteFunc(client.listeners, func(value *remoteEventListener) bool { return !value.active })
		}
		client.mu.Unlock()
	}
}
func (client *RemoteRPCClient) OnClose(receive func()) func() {
	if receive == nil {
		panic("relay close listener is required")
	}
	listener := &remoteCloseListener{active: true, receive: receive}
	client.mu.Lock()
	client.closeListeners = append(client.closeListeners, listener)
	client.mu.Unlock()
	return func() {
		client.mu.Lock()
		listener.active = false
		if !client.closing {
			client.closeListeners = slices.DeleteFunc(client.closeListeners, func(value *remoteCloseListener) bool { return !value.active })
		}
		client.mu.Unlock()
	}
}

// ResumeEvents is called only after the owner installs event handlers. An old
// incarnation invalidates projections before requesting replay from sequence 0.
func (client *RemoteRPCClient) ResumeEvents(cursor *RemoteEventCursor, onGap func()) error {
	hello := client.Hello()
	if hello == nil {
		return errors.New("Relay handshake is incomplete.")
	}
	sequence := uint64(0)
	if cursor != nil && cursor.Incarnation == hello.Incarnation {
		sequence = cursor.Sequence
	}
	client.mu.Lock()
	client.eventSequence = sequence
	client.onGap = onGap
	client.mu.Unlock()
	if cursor != nil && cursor.Incarnation != hello.Incarnation && onGap != nil {
		onGap()
	}
	return client.link.Send(c.RemoteRelayControl{Kind: "relay.resume", Incarnation: hello.Incarnation, Sequence: float64(sequence)})
}
func (client *RemoteRPCClient) receive(raw json.RawMessage) error {
	client.mu.Lock()
	closed := client.closed
	client.mu.Unlock()
	if closed {
		return nil
	}
	if control, err := c.ParseRemoteRelayControl(raw); err == nil && control.Kind == "relay.gap" {
		client.mu.Lock()
		gap := client.onGap
		client.mu.Unlock()
		if gap != nil {
			gap()
		}
		client.mu.Lock()
		client.eventSequence = uint64(control.Sequence)
		client.mu.Unlock()
		return nil
	}
	if client.requests.Receive(raw) {
		return nil
	}
	envelope, err := c.ParseRuntimeEventEnvelope(raw)
	if err != nil {
		return err
	}
	hello := client.Hello()
	if hello == nil || envelope.RuntimeInstanceID != hello.Incarnation {
		return errors.New("Unexpected relay event incarnation.")
	}
	client.mu.Lock()
	deliver := envelope.Sequence > client.eventSequence
	client.delivering = deliver
	client.mu.Unlock()
	if deliver {
		for index := 0; ; index++ {
			client.mu.Lock()
			if index >= len(client.listeners) || client.closed {
				client.mu.Unlock()
				break
			}
			listener := client.listeners[index]
			active := listener.active
			client.mu.Unlock()
			if active {
				if err := listener.receive(envelope); err != nil {
					return err
				}
			}
		}
		client.mu.Lock()
		client.eventSequence = envelope.Sequence
		client.delivering = false
		client.listeners = slices.DeleteFunc(client.listeners, func(value *remoteEventListener) bool { return !value.active })
		client.mu.Unlock()
	}
	client.mu.Lock()
	sequence := client.eventSequence
	client.mu.Unlock()
	return client.link.Send(c.RemoteRelayControl{Kind: "relay.ack", Sequence: float64(sequence)})
}
func (client *RemoteRPCClient) fail() {
	client.mu.Lock()
	if client.closed {
		client.mu.Unlock()
		return
	}
	client.closed = true
	client.listeners = nil
	client.closing = true
	client.mu.Unlock()
	client.requests.Fail()
	for index := 0; ; index++ {
		client.mu.Lock()
		if index >= len(client.closeListeners) {
			client.closeListeners = nil
			client.closing = false
			client.mu.Unlock()
			break
		}
		listener := client.closeListeners[index]
		active := listener.active
		client.mu.Unlock()
		if active {
			listener.receive()
		}
	}
}
