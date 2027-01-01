package runtime

import (
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"sync"
	"time"
)

// ProviderBackgroundPolicy gates periodic readiness probes using current UI demand
// and host power state. It does not gate manual refreshes or version maintenance.
type ProviderBackgroundPolicy struct {
	mu                sync.Mutex
	now               func() time.Time
	activityExpiresAt int64
	activityEligible  bool
	host              c.ProviderHostPowerState
}

func NewProviderBackgroundPolicy(now func() time.Time) *ProviderBackgroundPolicy {
	if now == nil {
		now = time.Now
	}
	return &ProviderBackgroundPolicy{now: now, host: c.ProviderHostPowerState{ThermalState: "unknown"}}
}
func (policy *ProviderBackgroundPolicy) ReportActivity(activity c.ProviderBackgroundActivity) error {
	raw, err := json.Marshal(activity)
	if err != nil {
		return err
	}
	validated, err := c.ParseProviderBackgroundActivity(raw)
	if err != nil {
		return err
	}
	policy.mu.Lock()
	defer policy.mu.Unlock()
	policy.activityEligible = validated.Scope == "provider-status" && validated.Visible && (validated.Focused || validated.RecentlyInteracted)
	policy.activityExpiresAt = policy.now().UnixMilli() + int64(validated.TTLMS)
	return nil
}
func (policy *ProviderBackgroundPolicy) UpdateHostState(host c.ProviderHostPowerState) error {
	raw, err := json.Marshal(host)
	if err != nil {
		return err
	}
	validated, err := c.ParseProviderHostPowerState(raw)
	if err != nil {
		return err
	}
	policy.mu.Lock()
	policy.host = *validated
	policy.mu.Unlock()
	return nil
}
func (policy *ProviderBackgroundPolicy) ShouldRefresh() bool {
	policy.mu.Lock()
	defer policy.mu.Unlock()
	constrained := policy.host.Suspended || policy.host.Locked || policy.host.LowPower || policy.host.ThermalState == "serious" || policy.host.ThermalState == "critical"
	return policy.activityEligible && policy.activityExpiresAt > policy.now().UnixMilli() && !constrained
}
