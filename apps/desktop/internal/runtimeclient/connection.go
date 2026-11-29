package runtimeclient

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Connection owns the application-facing availability and subscription binding
// across ready Runtime clients. The process supervisor must call Ready only after
// the original readiness handshake. Launch, retry, flush and process termination
// remain supervisor responsibilities; this owner never invents readiness.
type Connection struct {
	mu                sync.Mutex
	client            *Client
	hostPower         *c.ProviderHostPowerState
	everReady, closed bool
	startupError      error
	changed           chan struct{}
	done              chan struct{}
	detach            func()
	sidebar, restart  []*connectionListener
	ssh               []*sshConnectionListener
	providers         []*providerChangedListener
}
type connectionListener struct {
	active  bool
	receive func()
}

func NewConnection() *Connection {
	return &Connection{changed: make(chan struct{}), done: make(chan struct{})}
}

// Ready publishes the new transport before notifying restart listeners or waking
// requests. A late disconnect from a replaced child cannot clear this binding.
func (owner *Connection) Ready(client *Client) error {
	if client == nil {
		return errors.New("ready Runtime client is required")
	}
	owner.mu.Lock()
	if owner.closed {
		owner.mu.Unlock()
		return errors.New("Runtime connection owner is closed")
	}
	if owner.client == client {
		owner.mu.Unlock()
		return nil
	}
	// A replacement must apply the latest constraints before serving work.
	if owner.hostPower != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := client.UpdateProviderHostPower(ctx, *owner.hostPower)
		cancel()
		if err != nil {
			owner.mu.Unlock()
			return err
		}
	}
	if owner.detach != nil {
		owner.detach()
	}
	recovering := owner.everReady
	owner.client = client
	owner.startupError = nil
	owner.everReady = true
	detachSidebar := client.OnSidebarChanged(func() { owner.notify(false, client) })
	detachSSH := client.OnSSHConnectionEvent(func(event c.SSHConnectionEvent) { owner.notifySSH(client, event) })
	detachProviders := client.OnProviderChanged(func(event c.ProviderChangedEvent) { owner.notifyProviderChanged(client, event) })
	owner.detach = func() { detachSidebar(); detachSSH(); detachProviders() }
	close(owner.changed)
	owner.changed = make(chan struct{})
	owner.mu.Unlock()
	go func() {
		select {
		case <-client.stopped:
			owner.Disconnect(client)
		case <-owner.done:
		}
	}()
	if recovering {
		owner.notify(true, client)
	}
	return nil
}

// Disconnect requires the expected owner, matching the original child identity
// guard. Requests already sent to that client are rejected by its transport;
// they are never retried automatically against a replacement Runtime.
func (owner *Connection) Disconnect(expected *Client) {
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if owner.client != expected || expected == nil {
		return
	}
	if owner.detach != nil {
		owner.detach()
		owner.detach = nil
	}
	owner.client = nil
}

// rejectStartup reports the latest startup failure until a child becomes ready.
func (owner *Connection) rejectStartup(err error) {
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if owner.closed {
		return
	}
	owner.startupError = err
	close(owner.changed)
	owner.changed = make(chan struct{})
}

// Require mirrors requireRuntimeClient's ten-second availability deadline. A
// canceled caller abandons only its wait and cannot affect other waiting views.
func (owner *Connection) Require(ctx context.Context) (*Client, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return owner.requireReplacement(ctx, nil)
}

func (owner *Connection) requireReplacement(ctx context.Context, previous *Client) (*Client, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		owner.mu.Lock()
		if owner.closed {
			owner.mu.Unlock()
			return nil, errors.New("Runtime connection owner is closed")
		}
		client, changed, startupError := owner.client, owner.changed, owner.startupError
		owner.mu.Unlock()
		if client != nil && client != previous {
			return client, nil
		}
		if startupError != nil {
			return nil, startupError
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (owner *Connection) subscribe(restart bool, receive func()) func() {
	if receive == nil {
		panic("Runtime lifecycle listener is required")
	}
	listener := &connectionListener{active: true, receive: receive}
	owner.mu.Lock()
	if !owner.closed {
		if restart {
			owner.restart = append(owner.restart, listener)
		} else {
			owner.sidebar = append(owner.sidebar, listener)
		}
	}
	owner.mu.Unlock()
	return func() {
		owner.mu.Lock()
		defer owner.mu.Unlock()
		listener.active = false
		owner.restart = slices.DeleteFunc(owner.restart, func(l *connectionListener) bool { return l == listener })
		owner.sidebar = slices.DeleteFunc(owner.sidebar, func(l *connectionListener) bool { return l == listener })
	}
}
func (owner *Connection) notify(restart bool, expected *Client) {
	owner.mu.Lock()
	if owner.closed || owner.client != expected {
		owner.mu.Unlock()
		return
	}
	listeners := slices.Clone(owner.sidebar)
	if restart {
		listeners = slices.Clone(owner.restart)
	}
	owner.mu.Unlock()
	for _, listener := range listeners {
		owner.mu.Lock()
		active := listener.active && !owner.closed && owner.client == expected
		owner.mu.Unlock()
		if active {
			listener.receive()
		}
	}
}
func (owner *Connection) OnSidebarChanged(receive func()) func() {
	return owner.subscribe(false, receive)
}
func (owner *Connection) OnRuntimeRestart(receive func()) func() {
	return owner.subscribe(true, receive)
}

func (owner *Connection) GetSidebarState(ctx context.Context) (*c.SidebarState, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.GetSidebarState(ctx)
}
func (owner *Connection) PinSidebarItem(ctx context.Context, input c.SidebarPinInput) (*c.SidebarState, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.PinSidebarItem(ctx, input)
}
func (owner *Connection) MoveSidebarItem(ctx context.Context, input c.SidebarMoveInput) (*c.SidebarState, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.MoveSidebarItem(ctx, input)
}

// Close releases view subscriptions and pending availability waits. Main still
// owns the separate dirty-draft confirmation, Runtime flush and child shutdown.
func (owner *Connection) Close() {
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if owner.closed {
		return
	}
	owner.closed = true
	close(owner.done)
	if owner.detach != nil {
		owner.detach()
		owner.detach = nil
	}
	owner.client = nil
	owner.sidebar = nil
	owner.restart = nil
	owner.ssh = nil
	owner.providers = nil
	close(owner.changed)
}
