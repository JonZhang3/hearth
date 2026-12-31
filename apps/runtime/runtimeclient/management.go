package runtimeclient

import (
	"context"
	"errors"
	"sync"
)

type ResourceManagementKind string

const (
	ResourceRestart   ResourceManagementKind = "restart"
	ResourceTerminate ResourceManagementKind = "terminate"
)

type resourceManagementOperation struct {
	kind   ResourceManagementKind
	done   chan struct{}
	result any
	err    error
}

// ResourceManagementQueue coalesces the same management intent and rejects a
// conflicting destructive intent, as the original Main-owned queue does.
// A view can cancel its wait without canceling a restart shared by other views.
type ResourceManagementQueue struct {
	mu      sync.Mutex
	pending *resourceManagementOperation
}

// Run starts or joins one operation. action must own its lifecycle independently
// of the waiting view context and return only after the operation has settled.
func (q *ResourceManagementQueue) Run(ctx context.Context, kind ResourceManagementKind, action func() (any, error)) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if kind != ResourceRestart && kind != ResourceTerminate {
		return nil, errors.New("unknown resource management action")
	}
	q.mu.Lock()
	operation := q.pending
	if operation != nil && operation.kind != kind {
		q.mu.Unlock()
		return nil, errors.New("Resource management is already in progress.")
	}
	if operation == nil {
		if action == nil {
			q.mu.Unlock()
			return nil, errors.New("resource management action is required")
		}
		operation = &resourceManagementOperation{kind: kind, done: make(chan struct{})}
		q.pending = operation
		go func() {
			result, err := action()
			q.mu.Lock()
			operation.result, operation.err = result, err
			if q.pending == operation {
				q.pending = nil
			}
			close(operation.done)
			q.mu.Unlock()
		}()
	}
	q.mu.Unlock()
	select {
	case <-operation.done:
		return operation.result, operation.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
