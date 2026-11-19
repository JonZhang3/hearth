package contracts

import "fmt"

// ProviderRefreshParams distinguishes refreshing all instances from selecting one.
type ProviderRefreshParams struct {
	InstanceID *string `json:"instanceId,omitempty"`
}

func ParseProviderRefreshRequest(method string, data []byte) (*ProviderRefreshParams, error) {
	if method != "provider.refresh" {
		return nil, fmt.Errorf("unsupported Provider refresh method: %s", method)
	}
	object := readSchemaObject(data)
	input := &ProviderRefreshParams{InstanceID: object.optionalText("instanceId", 1, -1)}
	return input, object.err
}
