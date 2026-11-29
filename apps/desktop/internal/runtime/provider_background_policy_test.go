package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"sync/atomic"
	"testing"
	"time"
)

// Periodic CLI probes may run only while fresh UI demand and host constraints
// permit them. Client clocks cannot extend a lease and hidden UI revokes demand.
func TestProviderBackgroundLeaseAndHostConstraints(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	policy := NewProviderBackgroundPolicy(func() time.Time { return now })
	if policy.ShouldRefresh() {
		t.Fatal("background probes admitted without demand")
	}
	activity := c.ProviderBackgroundActivity{Visible: true, Focused: true, Scope: "provider-status", TTLMS: 1000, ObservedAt: "2099-01-01T00:00:00Z"}
	if err := policy.ReportActivity(activity); err != nil {
		t.Fatal(err)
	}
	if !policy.ShouldRefresh() {
		t.Fatal("fresh active demand rejected")
	}
	for _, host := range []c.ProviderHostPowerState{{Locked: true, ThermalState: "unknown"}, {Suspended: true, ThermalState: "nominal"}, {LowPower: true, ThermalState: "fair"}, {ThermalState: "serious"}, {ThermalState: "critical"}} {
		if err := policy.UpdateHostState(host); err != nil {
			t.Fatal(err)
		}
		if policy.ShouldRefresh() {
			t.Fatal("constrained host launched periodic probes", host)
		}
	}
	if err := policy.UpdateHostState(c.ProviderHostPowerState{ThermalState: "fair"}); err != nil {
		t.Fatal(err)
	}
	if !policy.ShouldRefresh() {
		t.Fatal("unconstrained host lost current lease")
	}
	now = now.Add(time.Second)
	if policy.ShouldRefresh() {
		t.Fatal("expired lease or future client timestamp admitted probes")
	}
	activity.Focused = false
	activity.RecentlyInteracted = true
	if err := policy.ReportActivity(activity); err != nil {
		t.Fatal(err)
	}
	if !policy.ShouldRefresh() {
		t.Fatal("recent interaction lease lost")
	}
	activity.Visible = false
	if err := policy.ReportActivity(activity); err != nil {
		t.Fatal(err)
	}
	if policy.ShouldRefresh() {
		t.Fatal("hidden UI retained probe authority")
	}
	activity.Visible = true
	activity.TTLMS = 120001
	if err := policy.ReportActivity(activity); err == nil || policy.ShouldRefresh() {
		t.Fatal("invalid lease changed authority", err)
	}
}

// Startup must not launch all CLIs at once or probe an adapter replaced while a
// previous CLI is pending. Stop must revoke admitted work before it can commit.
func TestProviderBackgroundStartupSerialAndStop(t *testing.T) {
	t.Parallel()
	var stopped atomic.Bool
	entered := make(chan string, 4)
	release := make(chan struct{})
	defer close(release)
	commits := make(chan string, 4)
	probes := NewProviderProbeTasks(time.Second, func(string) *c.ProviderSnapshot { return nil }, func(adapter *ProviderProbeAdapter, _ uint64, snapshot c.ProviderSnapshot) (c.ProviderSnapshot, error) {
		commits <- adapter.InstanceID
		return snapshot, nil
	})
	makeAdapter := func(id string) *ProviderProbeAdapter {
		return &ProviderProbeAdapter{InstanceID: id, Checking: func() c.ProviderSnapshot { return c.ProviderSnapshot{InstanceID: id, Status: "checking"} }, Probe: func(ctx context.Context) (c.ProviderSnapshot, error) {
			entered <- id
			select {
			case <-release:
			case <-ctx.Done():
			}
			return c.ProviderSnapshot{InstanceID: id, Status: "ready"}, nil
		}}
	}
	first, second := makeAdapter("first"), makeAdapter("second")
	probes.ReplaceAuthority("first", first)
	probes.ReplaceAuthority("second", second)
	scheduler := NewProviderBackgroundScheduler(ProviderBackgroundRegistry{
		ListAdapters: func() []ProviderBackgroundAdapter {
			return []ProviderBackgroundAdapter{{Kind: "codex", Adapter: first}, {Kind: "opencode", Adapter: second}}
		},
		IsAuthoritative: func(*ProviderProbeAdapter) bool { return true }, BeginProbe: probes.Begin,
		GetApplicationSettings: func() (*c.ProviderApplicationSettings, error) { return &c.ProviderApplicationSettings{}, nil }, RefreshMaintenance: func() error { t.Error("startup after shutdown queried releases"); return nil },
		BackgroundStopped: stopped.Load, StopBackground: func() { stopped.Store(true); probes.Invalidate("first"); probes.Invalidate("second") },
	}, NewProviderBackgroundPolicy(nil))
	defer scheduler.Stop()
	done := scheduler.Start(context.Background())
	if scheduler.Start(context.Background()) != done {
		t.Fatal("startup duplicated")
	}
	select {
	case id := <-entered:
		if id != "first" {
			t.Fatal("startup reordered CLIs", id)
		}
	case <-time.After(time.Second):
		t.Fatal("startup did not begin")
	}
	select {
	case id := <-entered:
		t.Fatal("startup launched concurrent CLI", id)
	default:
	}
	scheduler.Stop()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("stop left startup waiting")
	}
	select {
	case id := <-entered:
		t.Fatal("startup continued after shutdown", id)
	default:
	}
	select {
	case id := <-commits:
		t.Fatal("shutdown probe committed", id)
	default:
	}
}

// Periodic work must not start OpenCode's service for inventory. Lack of UI
// demand suppresses readiness probes but does not disable opted-in release checks.
func TestProviderBackgroundPeriodicKeepsIndependentReleaseChecks(t *testing.T) {
	t.Parallel()
	policy := NewProviderBackgroundPolicy(nil)
	begun := make(chan string, 8)
	maintenance := make(chan struct{}, 8)
	var stopped atomic.Bool
	adapters := []ProviderBackgroundAdapter{{Kind: "codex", Adapter: &ProviderProbeAdapter{InstanceID: "codex"}}, {Kind: "opencode", Adapter: &ProviderProbeAdapter{InstanceID: "opencode"}}, {Kind: "pi", Adapter: &ProviderProbeAdapter{InstanceID: "pi"}}}
	scheduler := NewProviderBackgroundScheduler(ProviderBackgroundRegistry{
		ListAdapters: func() []ProviderBackgroundAdapter { return adapters }, IsAuthoritative: func(*ProviderProbeAdapter) bool { return true },
		BeginProbe: func(adapter *ProviderProbeAdapter) ProviderProbeAwaiter {
			begun <- adapter.InstanceID
			return func(context.Context) (c.ProviderSnapshot, error) { return c.ProviderSnapshot{}, nil }
		},
		GetApplicationSettings: func() (*c.ProviderApplicationSettings, error) {
			return &c.ProviderApplicationSettings{CheckForUpdates: true}, nil
		},
		RefreshMaintenance: func() error { maintenance <- struct{}{}; return nil }, BackgroundStopped: stopped.Load, StopBackground: func() { stopped.Store(true) },
	}, policy)
	defer scheduler.Stop()
	scheduler.tick()
	select {
	case <-maintenance:
	case <-time.After(time.Second):
		t.Fatal("opted-in release check depended on visible UI")
	}
	select {
	case id := <-begun:
		t.Fatal("periodic CLI launched without UI demand", id)
	default:
	}
	if err := policy.ReportActivity(c.ProviderBackgroundActivity{Visible: true, Focused: true, Scope: "provider-status", TTLMS: 120000, ObservedAt: "2026-11-07T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	scheduler.tick()
	allowed := map[string]bool{"codex": true, "pi": true}
	for range 2 {
		select {
		case id := <-begun:
			if !allowed[id] {
				t.Fatal("wrong periodic CLI", id)
			}
			delete(allowed, id)
		case <-time.After(time.Second):
			t.Fatal("eligible CLI not probed")
		}
	}
	select {
	case id := <-begun:
		t.Fatal("OpenCode inventory service started", id)
	default:
	}
	select {
	case <-maintenance:
	case <-time.After(time.Second):
		t.Fatal("release checks omitted during readiness refresh")
	}
	scheduler.Stop()
	scheduler.tick()
	select {
	case id := <-begun:
		t.Fatal("stopped scheduler admitted CLI", id)
	default:
	}
	select {
	case <-maintenance:
		t.Fatal("stopped scheduler queried release")
	default:
	}
}

// Activity reports cannot initialize the account usage subsystem. Once started,
// usage observes the same validated lease after readiness policy has applied it;
// a usage failure does not roll back that already-applied readiness lease.
func TestProviderBackgroundRoutingPreservesUsageOwnership(t *testing.T) {
	t.Parallel()
	policy := NewProviderBackgroundPolicy(nil)
	started := false
	received := make(chan c.ProviderBackgroundActivity, 2)
	usageFailure := errors.New("usage owner failed")
	service := NewProviderBackgroundService(policy, func() bool { return started }, func(activity c.ProviderBackgroundActivity) error {
		if !policy.ShouldRefresh() {
			t.Error("usage forwarded before readiness policy")
		}
		received <- activity
		return usageFailure
	})
	activity := c.ProviderBackgroundActivity{Visible: true, Focused: true, Scope: "provider-status", TTLMS: 1000, ObservedAt: "2026-11-07T00:00:00Z"}
	raw, _ := json.Marshal(activity)
	request := c.Request{Method: "provider.backgroundActivity.report", Params: raw}
	value, err := service.Handle(context.Background(), request)
	if err != nil || value != nil || !policy.ShouldRefresh() {
		t.Fatal("activity policy not applied", value, err)
	}
	select {
	case <-received:
		t.Fatal("activity initialized absent usage owner")
	default:
	}
	started = true
	value, err = service.Handle(context.Background(), request)
	if !errors.Is(err, usageFailure) || value != nil || !policy.ShouldRefresh() {
		t.Fatal("usage failure rolled back policy or was hidden", value, err)
	}
	if got := <-received; got.ObservedAt != activity.ObservedAt || got.TTLMS != activity.TTLMS {
		t.Fatal("usage lease changed", got)
	}
	value, err = service.Handle(context.Background(), c.Request{Method: "provider.hostPower.update", Params: json.RawMessage(`{"suspended":false,"locked":true,"lowPower":false,"thermalState":"unknown"}`)})
	if err != nil || value != nil || policy.ShouldRefresh() {
		t.Fatal("host constraints did not stop readiness probes", value, err)
	}
	select {
	case <-received:
		t.Fatal("power update incorrectly forwarded to usage")
	default:
	}
	request.Params = json.RawMessage(`{"visible":true,"focused":true,"recentlyInteracted":false,"scope":"provider-status","ttlMs":999,"observedAt":"2026-11-07T00:00:00Z"}`)
	if _, err = service.Handle(context.Background(), request); err == nil {
		t.Fatal("invalid lease accepted")
	}
	select {
	case <-received:
		t.Fatal("invalid lease reached usage owner")
	default:
	}
}
