package contracts

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// CustomProvider is one Provider entry of an Agent's own configuration, such
// as Pi's models.json or OpenCode's opencode.json. API names the wire protocol
// in the Agent's terms: a Pi api value or an OpenCode npm package. Raw keeps
// the entry as the file holds it, so fields Hearth does not edit survive a
// save. An entry without BaseURL configures a Provider the Agent includes.
type CustomProvider struct {
	ID      string                `json:"id"`
	Name    string                `json:"name,omitempty"`
	BaseURL string                `json:"baseUrl,omitempty"`
	API     string                `json:"api,omitempty"`
	APIKey  string                `json:"apiKey,omitempty"`
	Models  []CustomProviderModel `json:"models"`
	Raw     json.RawMessage       `json:"raw,omitempty"`
}

// CustomProviderModel is one model of a CustomProvider. Raw plays the same
// role as CustomProvider.Raw.
type CustomProviderModel struct {
	ID            string          `json:"id"`
	Name          string          `json:"name,omitempty"`
	Reasoning     bool            `json:"reasoning,omitempty"`
	Images        bool            `json:"images,omitempty"`
	ContextWindow int             `json:"contextWindow,omitempty"`
	MaxTokens     int             `json:"maxTokens,omitempty"`
	Raw           json.RawMessage `json:"raw,omitempty"`
}

// ProviderConnectionTestResult reports a connection test. Reason is
// "no_model" when the Agent lists no model for the Provider, "timeout" when
// it did not answer in time, and "failed" otherwise; Message carries the
// Agent's error with the key masked.
type ProviderConnectionTestResult struct {
	OK         bool   `json:"ok"`
	Model      string `json:"model,omitempty"`
	DurationMs int64  `json:"durationMs"`
	Reason     string `json:"reason,omitempty"`
	Message    string `json:"message,omitempty"`
}

// CustomProviderChoice is a Provider an Agent includes, which a built-in
// Provider entry may configure.
type CustomProviderChoice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

var customProviderID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// ValidateCustomProviders checks only the structure a write needs: unique,
// nonempty Provider IDs and object entries. A save may send every entry of
// the file back, and one entry the Agent accepts but the editor's form would
// not must not block saving the others; the form checks the entry it edits.
func ValidateCustomProviders(providers []CustomProvider) error {
	invalid := func(format string, args ...any) error {
		return &RuntimeError{Code: "CUSTOM_PROVIDERS_INVALID", Message: fmt.Sprintf(format, args...)}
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

// CustomProviderIDValid reports whether the form accepts id for a Provider.
func CustomProviderIDValid(id string) bool {
	return customProviderID.MatchString(id)
}

// CustomProviderBaseURLValid reports whether value is an absolute HTTP URL.
func CustomProviderBaseURLValid(value string) bool {
	parsed, err := url.Parse(value)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != ""
}

func isJSONObject(raw json.RawMessage) bool {
	var object map[string]json.RawMessage
	return json.Unmarshal(raw, &object) == nil && object != nil
}
