package contracts

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

const (
	PiModelsGetMethod  = "provider.piModels.get"
	PiModelsSaveMethod = "provider.piModels.save"
	PiModelsTestMethod = "provider.piModels.test"
)

// PiModelsProvider is one entry of a Pi instance's models.json. Raw keeps the
// entry as the file holds it, so fields Hearth does not edit survive a save.
// An entry without BaseURL configures a Provider that Pi already includes.
type PiModelsProvider struct {
	ID      string          `json:"id"`
	Name    string          `json:"name,omitempty"`
	BaseURL string          `json:"baseUrl,omitempty"`
	API     string          `json:"api,omitempty"`
	APIKey  string          `json:"apiKey,omitempty"`
	Models  []PiModelsModel `json:"models"`
	Raw     json.RawMessage `json:"raw,omitempty"`
}

// PiModelsModel is one model of a models.json Provider. Raw plays the same
// role as PiModelsProvider.Raw.
type PiModelsModel struct {
	ID            string          `json:"id"`
	Name          string          `json:"name,omitempty"`
	Reasoning     bool            `json:"reasoning,omitempty"`
	Images        bool            `json:"images,omitempty"`
	ContextWindow int             `json:"contextWindow,omitempty"`
	MaxTokens     int             `json:"maxTokens,omitempty"`
	Raw           json.RawMessage `json:"raw,omitempty"`
}

// PiModelsDocument is a read of models.json. Revision names the file content
// it was read from; an empty Revision means the file did not exist.
type PiModelsDocument struct {
	Path      string             `json:"path"`
	Revision  string             `json:"revision"`
	Providers []PiModelsProvider `json:"providers"`
}

type PiModelsGetParams struct {
	InstanceID string `json:"instanceId"`
}

// PiModelsSaveParams replaces the file's providers with Providers, in order.
// Revision must name the content the edit started from.
type PiModelsSaveParams struct {
	InstanceID string             `json:"instanceId"`
	Revision   string             `json:"revision"`
	Providers  []PiModelsProvider `json:"providers"`
}

// PiModelsTestParams asks Pi to answer one prompt through Provider, as the
// form holds it, without saving it.
type PiModelsTestParams struct {
	InstanceID string           `json:"instanceId"`
	Provider   PiModelsProvider `json:"provider"`
}

// PiModelsTestResult reports a connection test. Reason is "no_model" when Pi
// lists no model for the Provider, "timeout" when Pi did not answer in time,
// and "failed" otherwise; Message carries Pi's error with the key masked.
type PiModelsTestResult struct {
	OK         bool   `json:"ok"`
	Model      string `json:"model,omitempty"`
	DurationMs int64  `json:"durationMs"`
	Reason     string `json:"reason,omitempty"`
	Message    string `json:"message,omitempty"`
}

func ParsePiModelsTestRequest(data []byte) (*PiModelsTestParams, error) {
	var input PiModelsTestParams
	if err := json.Unmarshal(data, &input); err != nil || strings.TrimSpace(input.InstanceID) == "" {
		return nil, &RuntimeError{Code: "INVALID_REQUEST", Message: "Invalid Pi models request."}
	}
	if err := ValidatePiModelsProviders([]PiModelsProvider{input.Provider}); err != nil {
		return nil, err
	}
	return &input, nil
}

var piModelsProviderID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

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
	if err := ValidatePiModelsProviders(input.Providers); err != nil {
		return nil, err
	}
	return &input, nil
}

// ValidatePiModelsProviders checks only the structure a write needs: unique,
// nonempty Provider IDs and object entries. A save sends every entry of the
// file back, and one entry Pi accepts but the editor's form would not must
// not block saving the others; the form checks the entry it edits.
func ValidatePiModelsProviders(providers []PiModelsProvider) error {
	invalid := func(format string, args ...any) error {
		return &RuntimeError{Code: "PI_MODELS_INVALID", Message: fmt.Sprintf(format, args...)}
	}
	seen := map[string]bool{}
	for _, provider := range providers {
		if strings.TrimSpace(provider.ID) == "" {
			return invalid("A Provider has no ID.")
		}
		if seen[provider.ID] {
			return invalid("Provider ID %q is duplicated.", provider.ID)
		}
		seen[provider.ID] = true
		if len(provider.Raw) > 0 && !isJSONObject(provider.Raw) {
			return invalid("Provider %q is not a JSON object.", provider.ID)
		}
		for _, model := range provider.Models {
			if model.ContextWindow < 0 || model.MaxTokens < 0 {
				return invalid("Model %q has a negative token limit.", model.ID)
			}
			if len(model.Raw) > 0 && !isJSONObject(model.Raw) {
				return invalid("Model %q is not a JSON object.", model.ID)
			}
		}
	}
	return nil
}

// PiModelsProviderIDValid reports whether the form accepts id for a Provider.
func PiModelsProviderIDValid(id string) bool {
	return piModelsProviderID.MatchString(id)
}

// PiModelsBaseURLValid reports whether value is an absolute HTTP URL.
func PiModelsBaseURLValid(value string) bool {
	parsed, err := url.Parse(value)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != ""
}

func isJSONObject(raw json.RawMessage) bool {
	var object map[string]json.RawMessage
	return json.Unmarshal(raw, &object) == nil && object != nil
}
