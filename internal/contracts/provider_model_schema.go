package contracts

import (
	"encoding/json"
	"math"
)

// MarshalJSON distinguishes omitted variant metadata from a present empty list.
func (model ProviderModel) MarshalJSON() ([]byte, error) {
	type alias ProviderModel
	var variants *[]string
	if model.VariantOptions != nil {
		variants = &model.VariantOptions
	}
	return json.Marshal(struct {
		alias
		Variants *[]string `json:"variantOptions,omitempty"`
	}{alias(model), variants})
}
func ParseProviderModel(data []byte) (*ProviderModel, error) {
	o := readSchemaObject(data)
	for key, value := range map[string]string{"isDefault": "false", "reasoningEfforts": "[]", "supportsAutoReasoning": "false", "serviceTiers": "[]", "availability": `"available"`} {
		o.defaultValue(key, value)
	}
	model := &ProviderModel{ID: o.text("id", 1, -1), Name: o.text("name", 1, -1), Description: o.optionalText("description", 0, -1), Provider: o.optionalText("provider", 0, -1), ProviderName: o.optionalText("providerName", 0, -1), IsDefault: o.boolean("isDefault"), ReasoningEfforts: o.stringArray("reasoningEfforts", -1, 1, -1), SupportsAutoReasoning: o.boolean("supportsAutoReasoning"), ServiceTiers: o.stringArray("serviceTiers", -1, 1, -1), Availability: o.oneOf("availability", "available", "unavailable", "unknown")}
	if _, exists := o.fields["supportsImages"]; exists {
		value := o.boolean("supportsImages")
		model.SupportsImages = &value
	}
	if _, exists := o.fields["reasoning"]; exists {
		value := o.boolean("reasoning")
		model.Reasoning = &value
	}
	if value := o.optionalText("defaultReasoningEffort", 1, -1); value != nil {
		model.DefaultReasoningEffort = *value
	}
	if value := o.optionalText("defaultServiceTier", 1, -1); value != nil {
		model.DefaultServiceTier = *value
	}
	if _, exists := o.fields["variantOptions"]; exists {
		model.VariantOptions = o.stringArray("variantOptions", -1, 1, -1)
	}
	if _, exists := o.fields["contextWindowTokens"]; exists {
		value := o.number("contextWindowTokens", 0, math.MaxFloat64, false)
		if value <= 0 {
			o.fail("contextWindowTokens", "expected positive number")
		}
		model.ContextWindowTokens = &value
	}
	return model, o.err
}

// NormalizeProviderModels drops invalid entries and keeps the first valid model
// for each ID, preserving discovery order like ProviderRegistry.normalizeModels.
func NormalizeProviderModels(models []json.RawMessage) []ProviderModel {
	result := []ProviderModel{}
	seen := map[string]bool{}
	for _, raw := range models {
		model, err := ParseProviderModel(raw)
		if err != nil || seen[model.ID] {
			continue
		}
		seen[model.ID] = true
		result = append(result, *model)
	}
	return result
}
