package runtime

import (
	"context"
	"io"
	"path/filepath"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A phone must not wait until each agent was checked, another computer gets the
// result of checks that ran side by side.
func TestListOnDemandAnswersPhonesAtOnce(t *testing.T) {
	storage, err := OpenSQLiteStorage(filepath.Join(t.TempDir(), "host.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = storage.Close() }()
	bus, err := NewRuntimeEventBus("test")
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	host, err := OpenHostProviders(t.Context(), storage, bus, t.TempDir(), func() map[string]string { return map[string]string{} })
	if err != nil {
		t.Fatal(err)
	}
	started, release := make(chan string, 8), make(chan struct{})
	agents := []string{"codex", "claude"}
	configs, err := storage.ListProviders()
	if err != nil {
		t.Fatal(err)
	}
	for _, config := range configs {
		var adapter *ProviderProbeAdapter
		for _, kind := range agents {
			if config.InstanceID == kind {
				config.Enabled = true
				real, err := host.NewProbe(config)
				if err != nil {
					t.Fatal(err)
				}
				adapter = &ProviderProbeAdapter{InstanceID: kind, Checking: real.Checking, Probe: func(context.Context) (c.ProviderSnapshot, error) {
					started <- kind
					<-release
					snapshot := real.Checking()
					snapshot.Status, snapshot.Installed, snapshot.CheckedAt = "ready", true, time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
					return snapshot, nil
				}}
			}
		}
		if err := host.Registry.ReplaceAdapter(config, adapter, nil); err != nil {
			t.Fatal(err)
		}
	}
	status := func(entries []c.ProviderSettingsEntry, kind string) string {
		for _, entry := range entries {
			if entry.Config.InstanceID == kind && entry.Snapshot != nil {
				return entry.Snapshot.Status
			}
		}
		return ""
	}
	entries, err := host.ListOnDemand(remotePeer{device: "phone", phone: true}.context(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range agents {
		if got := status(entries, kind); got != "checking" {
			t.Errorf("%s is %q for the phone", kind, got)
		}
		awaitProbeSignal(t, started) // Both began, though none has ended.
	}
	answer := make(chan []c.ProviderSettingsEntry, 1)
	go func() {
		entries, err := host.ListOnDemand(remotePeer{device: "laptop"}.context(t.Context()))
		if err != nil {
			t.Error(err)
		}
		answer <- entries
	}()
	select {
	case <-answer:
		t.Fatal("the other computer did not wait")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	entries = awaitProbeSignal(t, answer)
	for _, kind := range agents {
		if got := status(entries, kind); got != "ready" {
			t.Errorf("%s is %q for the computer", kind, got)
		}
	}
	if len(started) != 0 {
		t.Error("an agent was checked twice")
	}
}

// Other computers do not know the event for phones. Skipping more of them than
// a channel takes at once must not hold up what comes after.
func TestOnlyPhonesHearOfProviders(t *testing.T) {
	for _, phone := range []bool{true, false} {
		transport := pairDeviceForTest(t, noRequests, func(access *RemoteAccess, session io.ReadWriteCloser) {
			server := access.server
			for range 40 {
				if _, err := server.Events.Publish(c.RuntimeEvent{Type: c.HostProvidersChanged}); err != nil {
					t.Error(err)
				}
			}
			if _, err := server.Events.Publish(c.RuntimeEvent{Type: "projects.changed"}); err != nil {
				t.Error(err)
			}
			if phone {
				access.ServePhone("phone", session, 1<<20)
			} else {
				access.ServeComputer("laptop", session, 1<<20, func(string) bool { return false })
			}
		})
		client, err := transport.attach(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		events := make(chan string, 64)
		client.OnEventChecked(func(envelope c.RuntimeEventEnvelope) error {
			events <- envelope.Event.Type
			return nil
		})
		if err := client.ResumeEvents(nil, func() {}); err != nil {
			t.Fatal(err)
		}
		told := 0
		for awaitProbeSignal(t, events) == c.HostProvidersChanged {
			told++
		}
		if want := map[bool]int{true: 40, false: 0}[phone]; told != want {
			t.Errorf("phone %v was told %d times, not %d", phone, told, want)
		}
	}
}
