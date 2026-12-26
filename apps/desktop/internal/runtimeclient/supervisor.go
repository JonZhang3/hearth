package runtimeclient

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Recovery can exceed an ordinary RPC deadline on larger databases.
const runtimeReadinessTimeout = time.Minute

// supervisorTiming bounds how long the supervisor waits for a child to become
// ready and how it backs off between replacement attempts.
type supervisorTiming struct {
	readiness, firstRetry, maxRetry time.Duration
}

var productionSupervisorTiming = supervisorTiming{readiness: runtimeReadinessTimeout, firstRetry: time.Second, maxRetry: 30 * time.Second}

// Allow shutdown and reconnect backoff in addition to the replacement's full readiness window.
const manualRestartTimeout = 35*time.Second + runtimeReadinessTimeout

type clientSupervisor struct {
	connection *Connection
	forwarding *Client // guarded by the parent Client's mutex
	management ResourceManagementQueue
	cancel     context.CancelFunc
}

// RestartRuntime shuts down only the currently supervised child and lets the
// existing reconnect loop publish and resubscribe the replacement.
func (c *Client) RestartRuntime(ctx context.Context, beforeStop func() error) (RestartResult, error) {
	if c.supervisor == nil {
		return RestartResult{}, errors.New("Runtime is not supervised")
	}
	result, err := c.supervisor.management.Run(ctx, ResourceRestart, func() (any, error) {
		timeout, cancel := context.WithTimeout(context.Background(), manualRestartTimeout)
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
	return startSupervisedClient(func() (*Client, error) {
		return StartWithMcpHost(executable, host, args...)
	}, productionSupervisorTiming)
}

// StartSupervisedWithHosts gives the Runtime independent private host channels.
func StartSupervisedWithHosts(executable string, vault func(string, string) (string, error), browser c.BrowserAgentHost, args ...string) (*Client, error) {
	return startSupervisedClient(func() (*Client, error) {
		return start(executable, vault, browser, args...)
	}, productionSupervisorTiming)
}

// EndOpening lets a Runtime started with --await-opening start programs.
func (client *Client) EndOpening(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return client.Request(ctx, "runtime.openingEnded", struct{}{}, nil)
}

// Give initialization its own deadline so a stalled child cannot block recovery.
func waitRuntimeReady(ctx context.Context, child *Client, timeout time.Duration) error {
	deadline, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var ready RestartResult
	if err := child.Request(deadline, "runtime.ready", struct{}{}, &ready); err != nil {
		child.Close()
		// A closed stdin can reject the write before the process exit arrives.
		if failure := c.RuntimeStorageStartupError(child.cmd.ProcessState.ExitCode()); failure != nil {
			return failure
		}
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return &c.RuntimeError{Code: "RUNTIME_STARTUP_TIMEOUT", Message: fmt.Sprintf("The local Runtime did not become ready within %s. Launch Hearth again to retry.", timeout), Retryable: true}
		}
		return err
	}
	if ready.RuntimeInstanceID == "" {
		child.Close()
		return errors.New("Runtime readiness response has no instance identity")
	}
	return nil
}

func runtimeStorageStartupFailure(err error) *c.RuntimeError {
	var failure *c.RuntimeError
	if !errors.As(err, &failure) || failure == nil {
		return nil
	}
	switch failure.Code {
	case "STORAGE_VERSION", "STORAGE_CORRUPT", "STORAGE_UNAVAILABLE":
		return failure
	default:
		return nil
	}
}

func startSupervisedClient(start func() (*Client, error), timing supervisorTiming) (*Client, error) {
	child, err := start()
	if err != nil {
		return nil, err
	}
	if err := waitRuntimeReady(context.Background(), child, timing.readiness); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	connection := NewConnection()
	client := &Client{
		supervisor: &clientSupervisor{connection: connection, cancel: cancel},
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
		retryDelay := timing.firstRetry
		reportFailure := func(err error) bool {
			failure := runtimeStorageStartupFailure(err)
			if failure == nil {
				return false
			}
			connection.rejectStartup(failure)
			return !failure.Retryable
		}
		for {
			select {
			case <-client.stopped:
				detach()
				child.Close()
				return
			case <-child.done:
				detach()
				connection.Disconnect(child)
				if failure := c.RuntimeStorageStartupError(child.cmd.ProcessState.ExitCode()); failure != nil && reportFailure(failure) {
					return
				}
			}
			for {
				timer := time.NewTimer(retryDelay)
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
				replacement, err := start()
				if err == nil {
					err = waitRuntimeReady(ctx, replacement, timing.readiness)
				}
				if err != nil {
					if reportFailure(err) {
						return
					}
					retryDelay = min(retryDelay*2, timing.maxRetry)
					continue
				}
				detach, err = bind(replacement)
				if err != nil {
					detach()
					replacement.Close()
					continue
				}
				child = replacement
				retryDelay = timing.firstRetry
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
