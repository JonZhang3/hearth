package runtimeclient

import (
	"context"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type clientSupervisor struct {
	connection *Connection
	forwarding *Client // guarded by the parent Client's mutex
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
