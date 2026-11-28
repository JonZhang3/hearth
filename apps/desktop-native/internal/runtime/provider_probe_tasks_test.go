package runtime

import (
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type probeWaitingContext struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (c *probeWaitingContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

func awaitProbeSignal[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(2 * time.Second):
		t.Fatal("probe did not settle")
		var zero T
		return zero
	}
}

// Replacing an account/adapter must revoke an old in-flight result before it
// can overwrite current durable state, even when the old probe ignores abort.
func TestProbeTasksRejectReplacedAdapterResults(t *testing.T) {
	t.Parallel()
	commits := make(chan string, 4)
	owner := NewProviderProbeTasks(time.Second, func(string) *c.ProviderSnapshot { return nil }, func(adapter *ProviderProbeAdapter, _ uint64, snapshot c.ProviderSnapshot) (c.ProviderSnapshot, error) {
		commits <- snapshot.DisplayName
		return snapshot, nil
	})
	entered, release := make(chan struct{}), make(chan struct{})
	old := &ProviderProbeAdapter{InstanceID: "same", Checking: func() c.ProviderSnapshot { return c.ProviderSnapshot{Status: "checking"} }, Probe: func(context.Context) (c.ProviderSnapshot, error) {
		close(entered)
		<-release
		return c.ProviderSnapshot{DisplayName: "old account", Status: "ready"}, nil
	}}
	owner.ReplaceAuthority("same", old)
	finished := make(chan struct{})
	go func() { _, _ = owner.Probe(context.Background(), old); close(finished) }()
	awaitProbeSignal(t, entered)
	next := &ProviderProbeAdapter{InstanceID: "same", Checking: old.Checking, Probe: func(context.Context) (c.ProviderSnapshot, error) {
		return c.ProviderSnapshot{DisplayName: "new account", Status: "ready"}, nil
	}}
	owner.ReplaceAuthority("same", next)
	snapshot, err := owner.Probe(context.Background(), next)
	if err != nil || snapshot.DisplayName != "new account" {
		t.Fatal(snapshot, err)
	}
	awaitProbeSignal(t, finished)
	close(release)
	if got := awaitProbeSignal(t, commits); got != "new account" {
		t.Fatal("old account overwrote current state", got)
	}
	select {
	case unexpected := <-commits:
		t.Fatal("stale result committed", unexpected)
	default:
	}
}

// A canceled UI waiter must not abort a shared probe or prevent other consumers
// from receiving its committed status. Maintenance must not start another probe.
func TestProbeTasksPreserveSharedWorkAndMaintenance(t *testing.T) {
	t.Parallel()
	entered, release := make(chan struct{}), make(chan struct{})
	committed := make(chan c.ProviderSnapshot, 1)
	var calls atomic.Int32
	previous := c.ProviderSnapshot{DisplayName: "cached", Status: "checking"}
	owner := NewProviderProbeTasks(time.Second, func(string) *c.ProviderSnapshot { return &previous }, func(_ *ProviderProbeAdapter, _ uint64, s c.ProviderSnapshot) (c.ProviderSnapshot, error) {
		committed <- s
		return s, nil
	})
	adapter := &ProviderProbeAdapter{InstanceID: "p", Checking: func() c.ProviderSnapshot { return previous }, Probe: func(ctx context.Context) (c.ProviderSnapshot, error) {
		calls.Add(1)
		close(entered)
		select {
		case <-release:
			return c.ProviderSnapshot{Status: "ready"}, nil
		case <-ctx.Done():
			return c.ProviderSnapshot{}, ctx.Err()
		}
	}}
	owner.ReplaceAuthority("p", adapter)
	ctx, cancel := context.WithCancel(context.Background())
	detached := make(chan error, 1)
	go func() { _, err := owner.Probe(ctx, adapter); detached <- err }()
	awaitProbeSignal(t, entered)
	cancel()
	if awaitProbeSignal(t, detached) != context.Canceled {
		t.Fatal("waiter did not detach")
	}
	result := make(chan c.ProviderSnapshot, 1)
	secondContext := &probeWaitingContext{Context: context.Background(), waiting: make(chan struct{})}
	go func() { snapshot, _ := owner.Probe(secondContext, adapter); result <- snapshot }()
	awaitProbeSignal(t, secondContext.waiting)
	// The shared task stays pending until released; the next waiter receives ready.
	close(release)
	if snapshot := awaitProbeSignal(t, committed); snapshot.Status != "ready" {
		t.Fatal("waiter canceled shared probe", snapshot)
	}
	if snapshot := awaitProbeSignal(t, result); snapshot.Status != "ready" {
		t.Fatal(snapshot)
	}
	owner.SetMaintaining("p", true)
	cached, err := owner.Probe(context.Background(), adapter)
	if err != nil || cached.DisplayName != "cached" {
		t.Fatal("maintenance lost prior snapshot", cached, err)
	}
	if calls.Load() != 1 {
		t.Fatal("shared/maintenance access started redundant probe")
	}
}

// A bounded probe must settle and retain verified installation facts even when
// an adapter ignores cancellation; its eventual ready result cannot commit later.
func TestProbeDeadlineRejectsLateReadyResult(t *testing.T) {
	t.Parallel()
	version := "1.0"
	previous := c.ProviderSnapshot{Installed: true, Version: &version}
	committed := make(chan c.ProviderSnapshot, 2)
	release := make(chan struct{})
	owner := NewProviderProbeTasks(20*time.Millisecond, func(string) *c.ProviderSnapshot { return &previous }, func(_ *ProviderProbeAdapter, _ uint64, s c.ProviderSnapshot) (c.ProviderSnapshot, error) {
		committed <- s
		return s, nil
	})
	adapter := &ProviderProbeAdapter{InstanceID: "p", Checking: func() c.ProviderSnapshot { return c.ProviderSnapshot{Status: "checking"} }, Probe: func(context.Context) (c.ProviderSnapshot, error) {
		<-release
		return c.ProviderSnapshot{Status: "ready"}, nil
	}}
	owner.ReplaceAuthority("p", adapter)
	result, err := owner.Probe(context.Background(), adapter)
	if err != nil || result.Status != "error" || !result.Installed || result.Version == nil {
		t.Fatal("timeout lost installation or failed to settle", result, err)
	}
	close(release)
	if snapshot := awaitProbeSignal(t, committed); snapshot.Status != "error" {
		t.Fatal("late result committed ready", snapshot)
	}
}
