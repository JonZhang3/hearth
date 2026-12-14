package main

import (
	"context"
	"strconv"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// customProvidersBackend returns the custom Provider configuration of the
// instance's Agent. Only Pi and OpenCode have one.
func (d *desktop) customProvidersBackend(entry c.ProviderSettingsEntry) customProvidersBackend {
	if entry.Config.Kind == "opencode" {
		return d.openCodeProvidersBackend(entry)
	}
	return d.piModelsBackend(entry.Config.InstanceID)
}

// piModelsBackend edits a Pi instance's models.json. A save sends the file's
// whole Provider list back.
func (d *desktop) piModelsBackend(instance string) customProvidersBackend {
	tr := d.tr
	return customProvidersBackend{
		apis: []string{"openai-completions", "openai-responses", "anthropic-messages", "google-generative-ai"},
		// Local servers ignore the key, but Pi lists a model only when its
		// Provider has one.
		presets: []customProvidersPreset{
			{value: "openai", api: "openai-completions"},
			{value: "anthropic", api: "anthropic-messages"},
			{value: "ollama", api: "openai-completions", baseURL: "http://localhost:11434/v1", apiKey: "ollama"},
			{value: "lmstudio", api: "openai-completions", baseURL: "http://localhost:1234/v1", apiKey: "lm-studio"},
			{value: "vllm", api: "openai-completions", baseURL: "http://localhost:8000/v1", apiKey: "vllm"},
			{value: "builtin"},
		},
		load: func(ctx context.Context) (*customProvidersDocument, error) {
			return piModelsDocument(d.client.GetPiModels(ctx, instance))
		},
		save: func(ctx context.Context, revision string, current []c.CustomProvider, editID string, edited *c.CustomProvider) (*customProvidersDocument, error) {
			return piModelsDocument(d.client.SavePiModels(ctx, instance, revision, customProvidersSaveList(current, editID, edited)))
		},
		test: func(ctx context.Context, provider c.CustomProvider) (*c.ProviderConnectionTestResult, error) {
			return d.client.TestPiModels(ctx, instance, provider)
		},
		// Without Pi's list, as for a Pi not installed from npm, the Provider ID
		// is typed in.
		builtinProviders: func(ctx context.Context) ([]c.CustomProviderChoice, error) {
			catalog, err := d.client.PiModelsCatalog(ctx, instance)
			if err != nil {
				return nil, err
			}
			return catalog.Providers, nil
		},
		conflict: "PI_MODELS_CONFLICT",
		errorText: func(err *c.RuntimeError) string {
			switch err.Code {
			case "PI_MODELS_CONFLICT":
				return tr.SettingsProvidersPiModelsConflict()
			case "PI_MODELS_RELATIVE_AGENT_DIR":
				return tr.SettingsProvidersPiModelsRelativeAgentDir()
			case "PI_MODELS_UNREADABLE":
				path, _ := err.Details["path"].(string)
				return tr.SettingsProvidersCustomProvidersUnreadable(path)
			}
			return ""
		},
		// Pi appends /v1 for Anthropic and nothing for the others.
		baseURLPlaceholder: func(api string) string {
			switch api {
			case "anthropic-messages":
				return "https://api.example.com"
			case "google-generative-ai":
				return "https://api.example.com/v1beta"
			}
			return "https://api.example.com/v1"
		},
		baseURLHint: func(api, baseURL string) string {
			if api == "anthropic-messages" && strings.HasSuffix(strings.TrimRight(baseURL, "/"), "/v1") {
				return tr.SettingsProvidersPiModelsAnthropicVersionPath()
			}
			return ""
		},
		removeDescription: tr.SettingsProvidersPiModelsRemoveDescription,
		testTimeout:       tr.SettingsProvidersPiModelsTestTimeout,
		testNoModel:       tr.SettingsProvidersPiModelsTestNoModel,
	}
}

func piModelsDocument(document *c.PiModelsDocument, err error) (*customProvidersDocument, error) {
	if err != nil {
		return nil, err
	}
	return &customProvidersDocument{revision: document.Revision, providers: document.Providers}, nil
}

// openCodeProvidersBackend edits the provider entries of a local OpenCode
// instance's global configuration in the OpenCode 1.x format. A save changes
// only the entry edited.
func (d *desktop) openCodeProvidersBackend(entry c.ProviderSettingsEntry) customProvidersBackend {
	tr := d.tr
	instance := entry.Config.InstanceID
	backend := customProvidersBackend{
		apis: []string{"@ai-sdk/openai-compatible", "@ai-sdk/openai", "@ai-sdk/anthropic", "@ai-sdk/google"},
		presets: []customProvidersPreset{
			{value: "openai", api: "@ai-sdk/openai-compatible"},
			{value: "anthropic", api: "@ai-sdk/anthropic"},
			{value: "ollama", api: "@ai-sdk/openai-compatible", baseURL: "http://localhost:11434/v1"},
			{value: "lmstudio", api: "@ai-sdk/openai-compatible", baseURL: "http://127.0.0.1:1234/v1"},
			{value: "vllm", api: "@ai-sdk/openai-compatible", baseURL: "http://localhost:8000/v1"},
			{value: "builtin"},
		},
		load: func(ctx context.Context) (*customProvidersDocument, error) {
			return d.openCodeProvidersDocument(d.client.GetOpenCodeProviders(ctx, instance))
		},
		save: func(ctx context.Context, revision string, _ []c.CustomProvider, editID string, edited *c.CustomProvider) (*customProvidersDocument, error) {
			return d.openCodeProvidersDocument(d.client.SaveOpenCodeProvider(ctx, instance, revision, editID, edited))
		},
		test: func(ctx context.Context, provider c.CustomProvider) (*c.ProviderConnectionTestResult, error) {
			return d.client.TestOpenCodeProvider(ctx, instance, provider)
		},
		builtinProviders: func(ctx context.Context) ([]c.CustomProviderChoice, error) {
			catalog, err := d.client.OpenCodeProvidersCatalog(ctx, instance)
			if err != nil {
				return nil, err
			}
			return catalog.Providers, nil
		},
		conflict:     "OPENCODE_PROVIDERS_CONFLICT",
		pairedLimits: true,
		errorText: func(err *c.RuntimeError) string {
			switch err.Code {
			case "OPENCODE_PROVIDERS_CONFLICT":
				return tr.SettingsProvidersOpenCodeProvidersConflict()
			case "OPENCODE_PROVIDERS_SHARED":
				return tr.SettingsProvidersOpenCodeProvidersShared()
			case "OPENCODE_PROVIDERS_RELATIVE_CONFIG":
				return tr.SettingsProvidersOpenCodeProvidersRelativeConfig()
			case "OPENCODE_PROVIDERS_LIMITS":
				return tr.SettingsProvidersOpenCodeProvidersLimitsPaired()
			case "OPENCODE_PROVIDERS_DUPLICATE":
				return tr.SettingsProvidersCustomProvidersDuplicateId()
			case "OPENCODE_PROVIDERS_UNREADABLE":
				path, _ := err.Details["path"].(string)
				return tr.SettingsProvidersCustomProvidersUnreadable(path)
			}
			return ""
		},
		// The AI SDK packages take the base URL with its version path.
		baseURLPlaceholder: func(api string) string {
			if api == "@ai-sdk/google" {
				return "https://api.example.com/v1beta"
			}
			return "https://api.example.com/v1"
		},
		removeDescription: tr.SettingsProvidersOpenCodeProvidersRemoveDescription,
		testTimeout:       tr.SettingsProvidersOpenCodeProvidersTestTimeout,
		testNoModel:       tr.SettingsProvidersOpenCodeProvidersTestNoModel,
	}
	if version := openCodeMajorVersion(entry); version >= 2 {
		backend.unsupported = tr.SettingsProvidersOpenCodeProvidersVersion2(*entry.Snapshot.Version)
	}
	return backend
}

func (d *desktop) openCodeProvidersDocument(document *c.OpenCodeProvidersDocument, err error) (*customProvidersDocument, error) {
	if err != nil {
		return nil, err
	}
	result := &customProvidersDocument{revision: document.Revision, providers: make([]c.CustomProvider, 0, len(document.Providers)), locked: map[string]string{}}
	for _, entry := range document.Providers {
		result.providers = append(result.providers, entry.CustomProvider)
		if len(entry.Paths) > 1 {
			result.locked[entry.ID] = d.tr.SettingsProvidersOpenCodeProvidersShared()
		}
	}
	return result, nil
}

// openCodeMajorVersion reads the major version the last probe reported, such
// as 1 for "1.19.6"; 0 means unknown.
func openCodeMajorVersion(entry c.ProviderSettingsEntry) int {
	if entry.Snapshot == nil || entry.Snapshot.Version == nil {
		return 0
	}
	text := strings.TrimPrefix(strings.TrimSpace(*entry.Snapshot.Version), "v")
	major, _, _ := strings.Cut(text, ".")
	value, err := strconv.Atoi(major)
	if err != nil {
		return 0
	}
	return value
}
