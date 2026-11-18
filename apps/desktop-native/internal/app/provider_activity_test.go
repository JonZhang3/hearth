package app

import (
	"context"
	r "github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"testing"
	"time"
)

type activityPolicyBridge struct {
	policy  *r.ProviderBackgroundPolicy
	reports chan c.ProviderBackgroundActivity
}

func (bridge *activityPolicyBridge) ReportProviderBackgroundActivity(_ context.Context, activity c.ProviderBackgroundActivity) error {
	if err := bridge.policy.ReportActivity(activity); err != nil {
		return err
	}
	bridge.reports <- activity
	return nil
}

// A focused detached window must retain background demand while the main window
// is minimized; destroyed/hidden windows and expired interaction cannot keep CLIs
// probing. Unmounted window ownership must stop generating new activity leases.
func TestProviderActivityAggregatesNativeWindowsAndInteraction(t *testing.T) {
	now := time.Unix(1000, 0)
	policy := r.NewProviderBackgroundPolicy(func() time.Time { return now })
	bridge := &activityPolicyBridge{policy: policy, reports: make(chan c.ProviderBackgroundActivity, 8)}
	windows := []ProviderActivityWindow{{Visible: true, Minimized: true}, {Visible: true, Focused: true}}
	dispatched := make(chan func(), 8)
	controller := NewProviderActivityController(context.Background(), bridge, func(callback func()) { dispatched <- callback }, func() []ProviderActivityWindow { return windows }, func() time.Time { return now })
	defer controller.Unmount()
	receive := func() c.ProviderBackgroundActivity {
		t.Helper()
		select {
		case report := <-bridge.reports:
			return report
		case <-time.After(time.Second):
			t.Fatal("activity report did not arrive")
			return c.ProviderBackgroundActivity{}
		}
	}
	controller.Mount()
	report := receive()
	if !report.Visible || !report.Focused || !policy.ShouldRefresh() {
		t.Fatal("detached focus lost behind minimized main window", report)
	}
	windows[1].Destroyed = true
	controller.Report()
	report = receive()
	if report.Visible || report.Focused || policy.ShouldRefresh() {
		t.Fatal("destroyed window retained background demand", report)
	}
	windows[0].Minimized = false
	now = now.Add(46 * time.Second)
	controller.Report()
	report = receive()
	if !report.Visible || report.RecentlyInteracted || policy.ShouldRefresh() {
		t.Fatal("visible idle unfocused window retained interaction", report)
	}
	controller.Interaction()
	report = receive()
	if !report.RecentlyInteracted || !policy.ShouldRefresh() {
		t.Fatal("real interaction did not renew demand", report)
	}
	windows[0].Visible = false
	controller.Report()
	report = receive()
	if policy.ShouldRefresh() {
		t.Fatal("recent interaction kept hidden window active", report)
	}
	controller.Unmount()
	controller.Interaction()
	controller.Report()
	select {
	case report := <-bridge.reports:
		t.Fatal("unmounted controller renewed lease", report)
	default:
	}
}
