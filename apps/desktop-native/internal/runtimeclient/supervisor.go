package runtimeclient

import (
	"context"
	"errors"
	"runtime"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type clientSupervisor struct {
	connection *Connection
	forwarding *Client // guarded by the parent Client's mutex
	management ResourceManagementQueue
}

// RestartRuntime shuts down only the currently supervised child and lets the
// existing reconnect loop publish and resubscribe the replacement.
func (c *Client) RestartRuntime(ctx context.Context, beforeStop func() error) (RestartResult, error) {
	if c.supervisor == nil {
		return RestartResult{}, errors.New("Runtime is not supervised")
	}
	result, err := c.supervisor.management.Run(ctx, ResourceRestart, func() (any, error) {
		timeout, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		return c.restartRuntime(timeout, beforeStop)
	})
	if err != nil {
		return RestartResult{}, err
	}
	return result.(RestartResult), nil
}

func (c *Client) restartRuntime(ctx context.Context, beforeStop func() error) (RestartResult, error) {
	connection := c.supervisor.connection
	child, err := connection.Require(ctx)
	if err != nil {
		return RestartResult{}, err
	}
	captured, err := child.CaptureRestartChild()
	if err != nil {
		return RestartResult{}, err
	}
	if runtime.GOOS == "windows" {
		// Windows uses the same orderly EOF shutdown as Client.Close.
		captured.Stop = child.input.Close
	}
	owns := func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		select {
		case <-child.done:
			return false
		default:
			return c.supervisor.forwarding == child
		}
	}
	quitting := func() bool {
		select {
		case <-c.stopped:
			return true
		default:
			return false
		}
	}
	var force func(context.Context, func() bool) error
	return RestartManagedRuntime(ctx, RestartOptions{
		Child: captured,
		BeforeStop: func() error {
			if beforeStop != nil {
				if err := beforeStop(); err != nil {
					return err
				}
			}
			check, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			return child.Request(check, "runtime.restartCheck", struct{}{}, nil)
		},
		Flush: func(ctx context.Context) error {
			return child.Request(ctx, "runtime.flush", struct{}{}, nil)
		},
		Owns: func(expected *RestartChild) bool { return expected == captured && owns() },
		PrepareForceKill: func(ctx context.Context) error {
			var err error
			force, err = PrepareSystemRuntimeForceKill(ctx, captured.PID)
			return err
		},
		ForceKill: func(ctx context.Context, _ int) error { return force(ctx, owns) },
		Quitting:  quitting,
		// The supervisor starts replacements only after child.done.
		Start: func() error { return nil },
		Ready: func(ctx context.Context) (string, error) {
			replacement, err := connection.requireReplacement(ctx, child)
			if err != nil {
				return "", err
			}
			var ready RestartResult
			if err = replacement.Request(ctx, "runtime.ready", struct{}{}, &ready); err != nil {
				return "", err
			}
			if ready.RuntimeInstanceID == "" {
				return "", errors.New("Runtime readiness response has no instance identity")
			}
			return ready.RuntimeInstanceID, nil
		},
	})
}

// StartSupervisedWithMcpHost keeps the desktop transport and subscriptions
// available across child exits. It never resends a request accepted by a child.
func StartSupervisedWithMcpHost(executable string, host func(string, string) (string, error), args ...string) (*Client, error) {
	return startSupervisedClient(func() (*Client, error) { return StartWithMcpHost(executable, host, args...) })
}

func startSupervisedClient(start func() (*Client, error)) (*Client, error) {
	child, err := start()
	if err != nil {
		return nil, err
	}
	connection := NewConnection()
	client := &Client{
		supervisor: &clientSupervisor{connection: connection},
		stopped:    make(chan struct{}), done: make(chan struct{}), eventWake: make(chan struct{}, 1),
	}
	go client.dispatchEvents()
	bind := func(child *Client) (func(), error) {
		client.mu.Lock()
		client.supervisor.forwarding = child
		client.eventQueue = nil
		client.hasSequence = false
		client.mu.Unlock()
		detach := child.Subscribe(func(event c.RuntimeEventEnvelope) { client.enqueueEventFrom(child, event) })
		return detach, connection.Ready(child)
	}
	detach, _ := bind(child)
	go func() {
		defer close(client.done)
		for {
			select {
			case <-client.stopped:
				detach()
				child.Close()
				return
			case <-child.done:
				detach()
				connection.Disconnect(child)
			}
			for {
				timer := time.NewTimer(time.Second)
				select {
				case <-client.stopped:
					timer.Stop()
					return
				case <-timer.C:
				}
				replacement, err := start()
				if err != nil {
					continue
				}
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				_, err = replacement.ListProjects(ctx)
				cancel()
				if err != nil {
					replacement.Close()
					continue
				}
				detach, err = bind(replacement)
				if err != nil {
					detach()
					replacement.Close()
					continue
				}
				child = replacement
				break
			}
		}
	}()
	return client, nil
}

// OnRuntimeRecovered runs after a replacement child is ready for new requests.
func (c *Client) OnRuntimeRecovered(receive func()) func() {
	if c.supervisor == nil {
		return func() {}
	}
	return c.supervisor.connection.OnRuntimeRestart(receive)
}
