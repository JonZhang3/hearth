package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"sync"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A derived navigation event must never overtake its triggering event for a
// second consumer; otherwise a snapshot watermark can discard an unseen update.
func TestRuntimeEventsKeepReentrantPublicationOrder(t *testing.T) {
	t.Parallel()
	bus, err := NewRuntimeEventBus("runtime-a")
	if err != nil {
		t.Fatal(err)
	}
	a, b := bus.Subscribe(), bus.Subscribe()
	var observed []uint64
	bus.On(func(e c.RuntimeEventEnvelope) {
		if e.Sequence == 1 {
			if _, err := bus.Publish(c.RuntimeEvent{Type: "sidebar.changed"}); err != nil {
				t.Fatal(err)
			}
		}
	})
	bus.On(func(e c.RuntimeEventEnvelope) { observed = append(observed, e.Sequence) })
	if _, err := bus.Publish(c.RuntimeEvent{Type: "sidebar.changed"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(observed, []uint64{1, 2}) {
		t.Fatalf("derived event overtook parent: %v", observed)
	}
	if _, err := bus.Publish(c.RuntimeEvent{Type: "invalid"}); err == nil {
		t.Fatal("invalid event published")
	}
	if bus.Watermark().Sequence != 2 {
		t.Fatal("rejected event advanced watermark")
	}
	bus.Close()
	for _, subscriber := range []*RuntimeEventSubscription{a, b} {
		for sequence := uint64(1); sequence <= 2; sequence++ {
			event, err := subscriber.Next(context.Background())
			if err != nil || event.Sequence != sequence || event.RuntimeInstanceID != "runtime-a" {
				t.Fatalf("lost ordered event: %+v %v", event, err)
			}
		}
		if _, err := subscriber.Next(context.Background()); !errors.Is(err, io.EOF) {
			t.Fatal("closed queue did not drain to EOF")
		}
	}
}

// Concurrent Worktree publishers cannot lose an invalidation or assign the same
// watermark to two events; canceling one wait cannot consume the next update.
func TestRuntimeEventsConcurrentPublishAndCanceledWait(t *testing.T) {
	t.Parallel()
	bus, _ := NewRuntimeEventBus("runtime-b")
	subscriber := bus.Subscribe()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := subscriber.Next(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	for range 12 {
		workers.Go(func() {
			for range 50 {
				if _, err := bus.Publish(c.RuntimeEvent{Type: "sidebar.changed"}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	workers.Wait()
	bus.Close()
	for sequence := uint64(1); sequence <= 600; sequence++ {
		event, err := subscriber.Next(context.Background())
		if err != nil || event.Sequence != sequence {
			t.Fatalf("lost event at %d: %+v %v", sequence, event, err)
		}
	}
	if _, err := subscriber.Next(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
}

// Disposed view listeners cannot receive a later event from a nested publication.
func TestRuntimeEventListenerDisposal(t *testing.T) {
	t.Parallel()
	bus, _ := NewRuntimeEventBus("runtime-c")
	var called []uint64
	var dispose func()
	bus.On(func(e c.RuntimeEventEnvelope) {
		dispose()
		if e.Sequence == 1 {
			_, _ = bus.Publish(c.RuntimeEvent{Type: "sidebar.changed"})
		}
	})
	dispose = bus.On(func(e c.RuntimeEventEnvelope) { called = append(called, e.Sequence) })
	_, _ = bus.Publish(c.RuntimeEvent{Type: "sidebar.changed"})
	if len(called) != 0 {
		t.Fatal("disposed view received an event")
	}
	bus.Close()
}

// Queued authentication identity must survive producer reuse; otherwise an
// answer can be attributed to the wrong host or connection generation.
func TestSSHEventQueueOwnsAuthenticationIdentity(t *testing.T) {
	t.Parallel()
	bus, err := NewRuntimeEventBus("runtime-ssh")
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	subscriber := bus.Subscribe()
	prompt := &c.SSHPrompt{ID: "12345678-1234-4234-8234-123456789abc", ConnectionProfileID: "host-a", Generation: "12345678-1234-4234-8234-123456789abc", Kind: "password", Message: "Password"}
	if _, err := bus.Publish(c.RuntimeEvent{Type: "ssh.prompt", SSH: &c.SSHConnectionEvent{Type: "ssh.prompt", Prompt: prompt}}); err != nil {
		t.Fatal(err)
	}
	prompt.ConnectionProfileID = "host-b"
	prompt.Generation = "00000000-0000-0000-0000-000000000000"
	event, err := subscriber.Next(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if event.Event.SSH.Prompt.ConnectionProfileID != "host-a" || event.Event.SSH.Prompt.Generation == prompt.Generation {
		t.Fatal("queued authentication changed owner")
	}
	if _, err := bus.Publish(c.RuntimeEvent{Type: "ssh.prompt.closed", SSH: &c.SSHConnectionEvent{Type: "ssh.prompt.closed", ID: "bad"}}); err == nil {
		t.Fatal("invalid prompt identity accepted")
	}
	if bus.Watermark().Sequence != 1 {
		t.Fatal("invalid authentication event consumed watermark")
	}
}

// A malformed Provider state must not consume a watermark and hide the next
// valid update. Published payloads must be detached from mutable producer data.
func TestProviderChangedPublicationPreservesValidatedState(t *testing.T) {
	t.Parallel()
	bus, err := NewRuntimeEventBus("provider-runtime")
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	subscriber := bus.Subscribe()
	snapshot, err := c.ParseProviderSnapshot([]byte(`{"instanceId":"p","kind":"codex","displayName":"P","status":"ready","installed":true,"auth":{"status":"unknown"},"version":null,"models":[{"id":"m","name":"M"}],"capabilities":{"provider":"codex","resume":true,"features":[]},"checkedAt":"2026-11-07T00:00:00Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	settings, err := c.ParseProviderApplicationSettings([]byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	committed := CommittedProviderProbe{Snapshot: *snapshot, ApplicationSettings: *settings, TerminalLaunchable: true}
	config := c.ProviderInstanceConfig{InstanceID: "p", Kind: "codex"}
	maintenance := c.ProviderMaintenanceInfo{Methods: []c.ProviderMaintenanceMethod{}}
	invalid := maintenance
	invalid.Methods = []c.ProviderMaintenanceMethod{{ID: "bad", Label: "Bad", PackageManager: "unrecognized", Actions: []string{"update"}}}
	if _, err = PublishProviderProbe(bus, config, committed, invalid); err == nil || bus.Watermark().Sequence != 0 {
		t.Fatal("invalid Provider update advanced watermark", err)
	}
	if _, err = PublishProviderProbe(bus, config, committed, maintenance); err != nil {
		t.Fatal(err)
	}
	committed.Snapshot.Models[0].Name = "mutated producer"
	envelope, err := subscriber.Next(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := c.ParseRuntimeEventEnvelope(raw)
	if err != nil {
		t.Fatal(err)
	}
	event := decoded.Event.ProviderChanged
	if event == nil || event.ProviderInstanceID != "p" || event.Payload.Snapshot.Models[0].Name != "M" || !event.Payload.TerminalLaunchable || decoded.Sequence != 1 {
		t.Fatal("Provider state lost at event boundary", decoded)
	}
}
