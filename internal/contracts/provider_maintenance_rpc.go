package contracts

import (
	"encoding/json"
	"fmt"
)

const ProviderMaintenanceExecuteBatchMethod = "provider.maintenance.executeBatch"

// Why an install or update failed, where the user can put it right.
const (
	// ProviderMaintenanceCommandMissing names the tool to install in the detail "command".
	ProviderMaintenanceCommandMissing = "PROVIDER_MAINTENANCE_COMMAND_MISSING"
	// ProviderMaintenanceAgentMissing follows an installer that succeeded.
	ProviderMaintenanceAgentMissing = "PROVIDER_MAINTENANCE_AGENT_MISSING"
)

type ProviderMaintenancePrepareParams struct {
	Input ProviderMaintenancePrepareInput `json:"input"`
}
type ProviderMaintenanceExecuteParams struct {
	ResolutionID string `json:"resolutionId"`
}

type ProviderMaintenanceExecuteBatchParams struct {
	ResolutionIDs []string `json:"resolutionIds"`
}

// ProviderMaintenanceBatchOutcome reports the outcome of one confirmed operation.
type ProviderMaintenanceBatchOutcome struct {
	ResolutionID string        `json:"resolutionId"`
	Error        *RuntimeError `json:"error,omitempty"`
}

func ParseProviderMaintenanceRequest(method string, data []byte) (any, error) {
	o := readSchemaObject(data)
	switch method {
	case "provider.maintenance.prepare":
		input, err := ParseProviderMaintenancePrepareInput(o.fields["input"])
		o.accept("input", err)
		if o.err != nil {
			return nil, o.err
		}
		return ProviderMaintenancePrepareParams{Input: *input}, nil
	case "provider.maintenance.execute":
		value := ProviderMaintenanceExecuteParams{ResolutionID: o.uuid("resolutionId")}
		return value, o.err
	case ProviderMaintenanceExecuteBatchMethod:
		items := o.array("resolutionIds", 1, -1)
		ids := make([]string, 0, len(items))
		seen := make(map[string]bool, len(items))
		for _, item := range items {
			var id string
			if json.Unmarshal(item, &id) != nil || !schemaUUID.MatchString(id) || seen[id] {
				o.fail("resolutionIds", "expected distinct resolution IDs")
				break
			}
			seen[id] = true
			ids = append(ids, id)
		}
		return ProviderMaintenanceExecuteBatchParams{ResolutionIDs: ids}, o.err
	default:
		return nil, fmt.Errorf("unsupported Provider maintenance method: %s", method)
	}
}
