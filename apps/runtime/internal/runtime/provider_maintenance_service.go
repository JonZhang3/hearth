package runtime

import (
	"context"
	"errors"
	"sync"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProviderMaintenanceLifecycle binds Registry reconciliation, separate from the
// operation's process runners. Refresh must use the same probe-task owner.
type ProviderMaintenanceLifecycle struct {
	Refresh                func(string) ([]c.ProviderSnapshot, error)
	GetApplicationSettings func() (*c.ProviderApplicationSettings, error)
	RefreshMaintenance     func(string) error
}

// ProviderMaintenanceService preserves the Registry wrapper around confirmation
// execution. Concurrent operations retain a counted maintenance lease per instance.
type ProviderMaintenanceService struct {
	mu          sync.Mutex
	maintaining map[string]int
	operations  *ProviderMaintenanceOperations
	probes      *ProviderProbeTasks
	execution   ProviderMaintenanceExecutionEffects
	lifecycle   ProviderMaintenanceLifecycle
}

// NewProviderMaintenanceService requires all Registry reconciliation owners;
// callers must share this service across maintenance requests for lease counting.
func NewProviderMaintenanceService(operations *ProviderMaintenanceOperations, probes *ProviderProbeTasks, execution ProviderMaintenanceExecutionEffects, lifecycle ProviderMaintenanceLifecycle) *ProviderMaintenanceService {
	if operations == nil || probes == nil || execution.RunCommand == nil || execution.RunInstaller == nil || execution.Invalidate == nil || lifecycle.Refresh == nil || lifecycle.GetApplicationSettings == nil || lifecycle.RefreshMaintenance == nil {
		panic("maintenance service requires execution and Registry lifecycle owners")
	}
	return &ProviderMaintenanceService{maintaining: map[string]int{}, operations: operations, probes: probes, execution: execution, lifecycle: lifecycle}
}
func (service *ProviderMaintenanceService) begin(id string) error {
	service.mu.Lock()
	defer service.mu.Unlock()
	service.maintaining[id]++
	service.probes.BeginMaintenance(id)
	return nil
}
func (service *ProviderMaintenanceService) finish(id string) {
	service.mu.Lock()
	defer service.mu.Unlock()
	remaining := service.maintaining[id] - 1
	if remaining > 0 {
		service.maintaining[id] = remaining
	} else {
		delete(service.maintaining, id)
	}
	service.probes.SetMaintaining(id, remaining > 0)
}

// Execute always reconciles an operation that reached onStart, including failed
// source revalidation and execution. Refresh failure cannot replace its error.
func (service *ProviderMaintenanceService) Execute(resolutionID string) (*c.ProviderMaintenanceResult, error) {
	resolutions, err := service.operations.consumeConfirmations([]string{resolutionID})
	if err != nil {
		return nil, err
	}
	return service.executeConfirmed(resolutions[0])
}

func (service *ProviderMaintenanceService) executeBatch(ids []string) ([]c.ProviderMaintenanceBatchOutcome, error) {
	resolutions, err := service.operations.consumeConfirmations(ids)
	if err != nil {
		return nil, err
	}
	outcomes := make([]c.ProviderMaintenanceBatchOutcome, 0, len(ids))
	for i, resolution := range resolutions {
		outcome := c.ProviderMaintenanceBatchOutcome{ResolutionID: ids[i]}
		if _, err := service.executeConfirmed(resolution); err != nil {
			if !errors.As(err, &outcome.Error) {
				outcome.Error = &c.RuntimeError{Code: "PROVIDER_MAINTENANCE_FAILED", Message: err.Error(), Retryable: true}
			}
		}
		outcomes = append(outcomes, outcome)
	}
	return outcomes, nil
}

func (service *ProviderMaintenanceService) executeConfirmed(resolution providerMaintenanceResolution) (*c.ProviderMaintenanceResult, error) {
	maintainingID := ""
	result, err := service.operations.executeConfirmed(resolution, service.execution, func(id string) error { maintainingID = id; return service.begin(id) })
	var snapshots []c.ProviderSnapshot
	if maintainingID != "" {
		service.finish(maintainingID)
		snapshots, _ = service.lifecycle.Refresh(maintainingID)
	}
	if err != nil {
		return nil, err
	}
	for _, snapshot := range snapshots {
		if snapshot.InstanceID != result.InstanceID {
			continue
		}
		if result.Action == "install" && snapshot.Status == "unavailable" && !snapshot.Installed {
			kind := snapshot.Kind
			return nil, &c.RuntimeError{Code: c.ProviderMaintenanceAgentMissing, Message: "The installer completed, but the configured Provider executable is still unavailable. Check the installation directory, PATH, and configured executable path.", Retryable: true, Provider: &kind}
		}
		break
	}
	settings, err := service.lifecycle.GetApplicationSettings()
	if err != nil {
		return nil, err
	}
	if settings.CheckForUpdates {
		if err = service.lifecycle.RefreshMaintenance(result.InstanceID); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// Handle validates the original RPC envelopes; request cancellation does not
// imply installation cancellation or restore an already-consumed confirmation.
func (service *ProviderMaintenanceService) Handle(_ context.Context, request c.Request) (any, error) {
	input, err := c.ParseProviderMaintenanceRequest(request.Method, request.Params)
	if err != nil {
		return nil, err
	}
	switch value := input.(type) {
	case c.ProviderMaintenancePrepareParams:
		return service.operations.Prepare(value.Input)
	case c.ProviderMaintenanceExecuteParams:
		return service.Execute(value.ResolutionID)
	case c.ProviderMaintenanceExecuteBatchParams:
		return service.executeBatch(value.ResolutionIDs)
	default:
		panic("validated maintenance request has unknown type")
	}
}
