package runtime

import (
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProviderBackgroundService preserves RuntimeHost routing: activity updates
// readiness policy first, then the already-started account-usage owner; host power
// updates affect readiness only. Account usage must not be started by a UI report.
type ProviderBackgroundService struct {
	policy              *ProviderBackgroundPolicy
	usageStarted        func() bool
	reportUsageActivity func(c.ProviderBackgroundActivity) error
}

func NewProviderBackgroundService(policy *ProviderBackgroundPolicy, usageStarted func() bool, reportUsageActivity func(c.ProviderBackgroundActivity) error) *ProviderBackgroundService {
	if policy == nil || usageStarted == nil || reportUsageActivity == nil {
		panic("Provider background routing requires policy and account usage ownership")
	}
	return &ProviderBackgroundService{policy: policy, usageStarted: usageStarted, reportUsageActivity: reportUsageActivity}
}
func (service *ProviderBackgroundService) Handle(_ context.Context, request c.Request) (any, error) {
	input, err := c.ParseProviderBackgroundRequest(request.Method, request.Params)
	if err != nil {
		return nil, err
	}
	switch value := input.(type) {
	case *c.ProviderBackgroundActivity:
		if err = service.policy.ReportActivity(*value); err != nil {
			return nil, err
		}
		if service.usageStarted() {
			err = service.reportUsageActivity(*value)
		}
		return nil, err
	case *c.ProviderHostPowerState:
		return nil, service.policy.UpdateHostState(*value)
	default:
		panic("validated Provider background request has unknown type")
	}
}
