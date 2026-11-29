package runtimeclient

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// RestartChild is the captured process identity, not a lookup of the latest PID.
// Exited must be registered before PrepareForceKill or Flush can trigger exit.
type RestartChild struct {
	PID    int
	Exited <-chan struct{}
	Stop   func() error
}

// RestartOptions supplies Main-owned lifecycle operations and optional test deadlines.
type RestartOptions struct {
	Child                         *RestartChild
	Flush                         func(context.Context) error
	Owns                          func(*RestartChild) bool
	PrepareForceKill              func(context.Context) error
	BeforeStop                    func() error
	ForceKill                     func(context.Context, int) error
	Quitting                      func() bool
	Start                         func() error
	Ready                         func(context.Context) (string, error)
	GracefulTimeout, ForceTimeout *time.Duration
}

type RestartResult struct {
	RuntimeInstanceID string `json:"runtimeInstanceId"`
}

// RestartManagedRuntime follows main/runtime-restart.ts: capture descendants,
// confirm a bounded flush, stop the owned child, confirm exit (forcing if needed),
// then launch and await the replacement. It must never overlap two DB owners.
func RestartManagedRuntime(ctx context.Context, options RestartOptions) (RestartResult, error) {
	return restartManagedRuntime(ctx, options, 3*time.Second)
}
func restartManagedRuntime(ctx context.Context, o RestartOptions, flushTimeout time.Duration) (RestartResult, error) {
	if o.Quitting == nil || o.Start == nil || o.Ready == nil {
		return RestartResult{}, errors.New("Runtime restart lifecycle callbacks are required")
	}
	if err := ctx.Err(); err != nil {
		return RestartResult{}, err
	}
	child := o.Child
	if child != nil {
		if child.Exited == nil || child.Stop == nil || o.Flush == nil || o.Owns == nil || o.ForceKill == nil {
			return RestartResult{}, errors.New("Runtime child shutdown callbacks are required")
		}
		if o.PrepareForceKill != nil {
			if err := o.PrepareForceKill(ctx); err != nil {
				return RestartResult{}, err
			}
		}
		// Keep the only owner of dirty snapshots available after a failed or
		// timed-out flush. A late reply cannot authorize stopping that child.
		if err := boundedRestartWork(ctx, flushTimeout, o.Flush); err != nil {
			return RestartResult{}, fmt.Errorf("flush before Runtime restart: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return RestartResult{}, err
		}
		if o.Owns(child) && o.BeforeStop != nil {
			if err := o.BeforeStop(); err != nil {
				return RestartResult{}, err
			}
		}
		if err := ctx.Err(); err != nil {
			return RestartResult{}, err
		}
		if o.Owns(child) {
			if err := child.Stop(); err != nil {
				return RestartResult{}, err
			}
		}
		graceful := 8 * time.Second
		if o.GracefulTimeout != nil {
			graceful = *o.GracefulTimeout
		}
		force := 3 * time.Second
		if o.ForceTimeout != nil {
			force = *o.ForceTimeout
		}
		if err := waitRestartExit(ctx, child.Exited, graceful); err != nil {
			if ctx.Err() != nil {
				return RestartResult{}, ctx.Err()
			}
			if o.Owns(child) && child.PID != 0 {
				if err := o.ForceKill(ctx, child.PID); err != nil {
					return RestartResult{}, err
				}
			}
			if err := waitRestartExit(ctx, child.Exited, force); err != nil {
				if ctx.Err() != nil {
					return RestartResult{}, ctx.Err()
				}
				return RestartResult{}, errors.New("Runtime did not stop.")
			}
		}
	}
	if o.Quitting() {
		return RestartResult{}, errors.New("Application is shutting down.")
	}
	if err := o.Start(); err != nil {
		return RestartResult{}, err
	}
	instance, err := o.Ready(ctx)
	if err != nil {
		return RestartResult{}, err
	}
	if o.Quitting() {
		return RestartResult{}, errors.New("Runtime restart was interrupted.")
	}
	return RestartResult{RuntimeInstanceID: instance}, nil
}

func boundedRestartWork(parent context.Context, timeout time.Duration, work func(context.Context) error) error {
	if err := parent.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- work(ctx) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
func waitRestartExit(ctx context.Context, exited <-chan struct{}, timeout time.Duration) error {
	// An already observed exit must win over a zero-duration deadline.
	select {
	case <-exited:
		return nil
	default:
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-exited:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return context.DeadlineExceeded
	}
}
