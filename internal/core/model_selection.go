package core

import (
	c "github.com/JonZhang3/hearth/internal/contracts"
	"maps"
	"slices"
)

const (
	ReasoningEffortOptionID = "reasoningEffort"
	FastModeOptionID        = "fastMode"
	ReasoningAutoOptionID   = "reasoningAuto"
	ModelVariantOptionID    = "variant"
	ReasoningEffortOff      = "off"
)

func selectionString(selection *c.ModelSelection, key string) string {
	if selection == nil {
		return ""
	}
	value, _ := selection.Options[key].(string)
	return value
}
func GetReasoningEffort(selection *c.ModelSelection) string {
	return selectionString(selection, ReasoningEffortOptionID)
}
func GetFastMode(selection *c.ModelSelection) string {
	return selectionString(selection, FastModeOptionID)
}
func GetModelVariant(selection *c.ModelSelection) string {
	return selectionString(selection, ModelVariantOptionID)
}
func GetReasoningAuto(selection *c.ModelSelection) bool {
	if selection == nil {
		return false
	}
	value, _ := selection.Options[ReasoningAutoOptionID].(bool)
	return value
}
func ModelHasReasoningEffort(model *c.ProviderModel) bool {
	return model != nil && len(model.ReasoningEfforts) > 0
}
func ModelHasFastMode(model *c.ProviderModel) bool {
	return model != nil && len(model.ServiceTiers) > 0
}

// ResolveReasoningEffort falls back to the catalog default, then its first effort.
func ResolveReasoningEffort(model c.ProviderModel, requested string) string {
	if requested != "" && slices.Contains(model.ReasoningEfforts, requested) {
		return requested
	}
	if model.DefaultReasoningEffort != "" && slices.Contains(model.ReasoningEfforts, model.DefaultReasoningEffort) {
		return model.DefaultReasoningEffort
	}
	if len(model.ReasoningEfforts) > 0 {
		return model.ReasoningEfforts[0]
	}
	return ""
}

// ResolveFastModeTier disables unsupported tiers instead of picking a new one.
func ResolveFastModeTier(model c.ProviderModel, requested string) string {
	if requested != "" && slices.Contains(model.ServiceTiers, requested) {
		return requested
	}
	if requested == "fast" && slices.Contains(model.ServiceTiers, "priority") {
		return "priority"
	}
	return ""
}

// NormalizeModelSelection prevents stale catalog options reaching Provider
// execution while preserving unrelated options and the user's Provider/model IDs.
func NormalizeModelSelection(selection c.ModelSelection, model c.ProviderModel) c.ModelSelection {
	options := maps.Clone(selection.Options)
	if options == nil {
		options = map[string]any{}
	}
	setString := func(key, value string) {
		delete(options, key)
		if value != "" {
			options[key] = value
		}
	}
	setString(ReasoningEffortOptionID, ResolveReasoningEffort(model, GetReasoningEffort(&selection)))
	setString(FastModeOptionID, ResolveFastModeTier(model, GetFastMode(&selection)))
	delete(options, ReasoningAutoOptionID)
	if GetReasoningAuto(&selection) && model.SupportsAutoReasoning {
		options[ReasoningAutoOptionID] = true
	}
	variant := GetModelVariant(&selection)
	if !slices.Contains(model.VariantOptions, variant) {
		variant = ""
	}
	setString(ModelVariantOptionID, variant)
	if len(options) == 0 {
		options = nil
	}
	return c.ModelSelection{InstanceID: selection.InstanceID, Model: selection.Model, Options: options}
}
func ToggleFastModeSelection(selection c.ModelSelection, model c.ProviderModel) c.ModelSelection {
	options := maps.Clone(selection.Options)
	if options == nil {
		options = map[string]any{}
	}
	if GetFastMode(&selection) != "" {
		delete(options, FastModeOptionID)
	} else if len(model.ServiceTiers) > 0 {
		options[FastModeOptionID] = model.ServiceTiers[0]
	} else {
		delete(options, FastModeOptionID)
	}
	selection.Options = options
	return NormalizeModelSelection(selection, model)
}
