package contracts

import "fmt"

type ProviderMaintenancePrepareParams struct {
	Input ProviderMaintenancePrepareInput `json:"input"`
}
type ProviderMaintenanceExecuteParams struct {
	ResolutionID string `json:"resolutionId"`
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
	default:
		return nil, fmt.Errorf("unsupported Provider maintenance method: %s", method)
	}
}
