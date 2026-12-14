package contracts

// ProviderModel is the selectable catalog metadata used by the Composer.
type ProviderModel struct {
	SupportsImages *bool   `json:"supportsImages,omitempty"`
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Description    *string `json:"description,omitempty"`
	Provider       *string `json:"provider,omitempty"`
	// ProviderName is Provider's display name, for an Agent such as OpenCode
	// whose models come from several Providers.
	ProviderName           *string  `json:"providerName,omitempty"`
	Reasoning              *bool    `json:"reasoning,omitempty"`
	IsDefault              bool     `json:"isDefault"`
	ReasoningEfforts       []string `json:"reasoningEfforts"`
	DefaultReasoningEffort string   `json:"defaultReasoningEffort,omitempty"`
	SupportsAutoReasoning  bool     `json:"supportsAutoReasoning"`
	ServiceTiers           []string `json:"serviceTiers"`
	DefaultServiceTier     string   `json:"defaultServiceTier,omitempty"`
	VariantOptions         []string `json:"variantOptions,omitempty"`
	ContextWindowTokens    *float64 `json:"contextWindowTokens,omitempty"`
	Availability           string   `json:"availability"`
}
type ModelSelection struct {
	InstanceID string         `json:"instanceId"`
	Model      string         `json:"model"`
	Options    map[string]any `json:"options,omitempty"`
}
type ProviderAuth struct {
	Status       string `json:"status"`
	Account      string `json:"account,omitempty"`
	Label        string `json:"label,omitempty"`
	LoginCommand string `json:"loginCommand,omitempty"`
}
