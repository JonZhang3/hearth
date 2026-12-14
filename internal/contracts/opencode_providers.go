package contracts

import (
	"encoding/json"
	"strings"
)

const (
	OpenCodeProvidersGetMethod  = "provider.openCodeProviders.get"
	OpenCodeProvidersSaveMethod = "provider.openCodeProviders.save"
	OpenCodeProvidersTestMethod = "provider.openCodeProviders.test"
	// OpenCodeProvidersCatalogMethod lists the Providers OpenCode includes,
	// which a built-in Provider entry may configure.
	OpenCodeProvidersCatalogMethod = "provider.openCodeProviders.catalog"
)

// OpenCodeProviderEntry is a Provider of OpenCode's global configuration, in
// the OpenCode 1.x format, with every file that defines it. OpenCode merges
// those files, so Hearth edits only an entry that one file defines. API holds
// the entry's npm package.
type OpenCodeProviderEntry struct {
	CustomProvider
	Paths []string `json:"paths"`
}

// OpenCodeProvidersDocument is a read of the global configuration files in
// Directory. Revision names the content of all of them as read.
type OpenCodeProvidersDocument struct {
	Directory string                  `json:"directory"`
	Revision  string                  `json:"revision"`
	Providers []OpenCodeProviderEntry `json:"providers"`
}

type OpenCodeProvidersGetParams struct {
	InstanceID string `json:"instanceId"`
}

// OpenCodeProvidersSaveParams changes one Provider of the files read at
// Revision. EditID names the Provider to replace with Provider, or to remove
// when Provider is nil; an empty EditID adds Provider.
type OpenCodeProvidersSaveParams struct {
	InstanceID string          `json:"instanceId"`
	Revision   string          `json:"revision"`
	EditID     string          `json:"editId,omitempty"`
	Provider   *CustomProvider `json:"provider,omitempty"`
}

// OpenCodeProvidersTestParams asks OpenCode to answer one prompt through
// Provider, as the form holds it, without saving it.
type OpenCodeProvidersTestParams struct {
	InstanceID string         `json:"instanceId"`
	Provider   CustomProvider `json:"provider"`
}

// OpenCodeProvidersCatalog lists the Providers OpenCode includes, by name.
type OpenCodeProvidersCatalog struct {
	Providers []CustomProviderChoice `json:"providers"`
}

func invalidOpenCodeProvidersRequest() error {
	return &RuntimeError{Code: "INVALID_REQUEST", Message: "Invalid OpenCode providers request."}
}

func ParseOpenCodeProvidersGetRequest(data []byte) (*OpenCodeProvidersGetParams, error) {
	var input OpenCodeProvidersGetParams
	if err := json.Unmarshal(data, &input); err != nil || strings.TrimSpace(input.InstanceID) == "" {
		return nil, invalidOpenCodeProvidersRequest()
	}
	return &input, nil
}

func ParseOpenCodeProvidersSaveRequest(data []byte) (*OpenCodeProvidersSaveParams, error) {
	var input OpenCodeProvidersSaveParams
	if err := json.Unmarshal(data, &input); err != nil || strings.TrimSpace(input.InstanceID) == "" || input.EditID == "" && input.Provider == nil {
		return nil, invalidOpenCodeProvidersRequest()
	}
	if input.Provider != nil {
		if err := ValidateCustomProviders([]CustomProvider{*input.Provider}); err != nil {
			return nil, err
		}
	}
	return &input, nil
}

func ParseOpenCodeProvidersTestRequest(data []byte) (*OpenCodeProvidersTestParams, error) {
	var input OpenCodeProvidersTestParams
	if err := json.Unmarshal(data, &input); err != nil || strings.TrimSpace(input.InstanceID) == "" {
		return nil, invalidOpenCodeProvidersRequest()
	}
	if err := ValidateCustomProviders([]CustomProvider{input.Provider}); err != nil {
		return nil, err
	}
	return &input, nil
}
