package runtime

import (
	"context"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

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
