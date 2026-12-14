package contracts

import (
	"encoding/json"
	"strings"
)

const (
	PiModelsGetMethod  = "provider.piModels.get"
	PiModelsSaveMethod = "provider.piModels.save"
	PiModelsTestMethod = "provider.piModels.test"
	// PiModelsCatalogMethod lists the Providers the instance's Pi includes,
	// for choosing one to configure.
	PiModelsCatalogMethod = "provider.piModels.catalog"
)

// PiModelsCatalog lists Pi's built-in Providers by name.
type PiModelsCatalog struct {
	Providers []CustomProviderChoice `json:"providers"`
}

// PiModelsDocument is a read of models.json. Revision names the file content
// it was read from; an empty Revision means the file did not exist.
type PiModelsDocument struct {
	Path      string           `json:"path"`
	Revision  string           `json:"revision"`
	Providers []CustomProvider `json:"providers"`
}

type PiModelsGetParams struct {
	InstanceID string `json:"instanceId"`
}

// PiModelsSaveParams replaces the file's providers with Providers, in order.
// Revision must name the content the edit started from.
type PiModelsSaveParams struct {
	InstanceID string           `json:"instanceId"`
	Revision   string           `json:"revision"`
	Providers  []CustomProvider `json:"providers"`
}

// PiModelsTestParams asks Pi to answer one prompt through Provider, as the
// form holds it, without saving it.
type PiModelsTestParams struct {
	InstanceID string         `json:"instanceId"`
	Provider   CustomProvider `json:"provider"`
}

func ParsePiModelsTestRequest(data []byte) (*PiModelsTestParams, error) {
	var input PiModelsTestParams
	if err := json.Unmarshal(data, &input); err != nil || strings.TrimSpace(input.InstanceID) == "" {
		return nil, &RuntimeError{Code: "INVALID_REQUEST", Message: "Invalid Pi models request."}
	}
	if err := ValidateCustomProviders([]CustomProvider{input.Provider}); err != nil {
		return nil, err
	}
	return &input, nil
}

func ParsePiModelsGetRequest(data []byte) (*PiModelsGetParams, error) {
	var input PiModelsGetParams
	if err := json.Unmarshal(data, &input); err != nil || strings.TrimSpace(input.InstanceID) == "" {
		return nil, &RuntimeError{Code: "INVALID_REQUEST", Message: "Invalid Pi models request."}
	}
	return &input, nil
}

func ParsePiModelsSaveRequest(data []byte) (*PiModelsSaveParams, error) {
	var input PiModelsSaveParams
	if err := json.Unmarshal(data, &input); err != nil || strings.TrimSpace(input.InstanceID) == "" {
		return nil, &RuntimeError{Code: "INVALID_REQUEST", Message: "Invalid Pi models request."}
	}
	if err := ValidateCustomProviders(input.Providers); err != nil {
		return nil, err
	}
	return &input, nil
}
