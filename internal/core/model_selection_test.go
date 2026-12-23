package core

import (
	c "github.com/JonZhang3/hearth/internal/contracts"
	"reflect"
	"testing"
)

// Stale model options must not reach execution or silently select another
// Provider/model. Normalization must not mutate the persisted user preference.
func TestModelSelectionNormalizesCapabilitiesWithoutChangingOwnership(t *testing.T) {
	selection := c.ModelSelection{InstanceID: "chosen-provider", Model: "chosen-model", Options: map[string]any{ReasoningEffortOptionID: "retired", FastModeOptionID: "retired", ReasoningAutoOptionID: true, ModelVariantOptionID: "retired", "custom": 42}}
	model := c.ProviderModel{ReasoningEfforts: []string{"low", "high"}, DefaultReasoningEffort: "high", ServiceTiers: []string{"priority"}, VariantOptions: []string{"supported"}}
	got := NormalizeModelSelection(selection, model)
	if got.InstanceID != selection.InstanceID || got.Model != selection.Model || !reflect.DeepEqual(got.Options, map[string]any{ReasoningEffortOptionID: "high", "custom": 42}) {
		t.Fatal("stale capabilities or changed owner", got)
	}
	if selection.Options[FastModeOptionID] != "retired" || selection.Options[ReasoningEffortOptionID] != "retired" {
		t.Fatal("normalization rewrote persisted preferences")
	}
	got = ToggleFastModeSelection(got, model)
	if GetFastMode(&got) != "priority" {
		t.Fatal("toggle did not enable offered tier", got)
	}
	got = ToggleFastModeSelection(got, model)
	if GetFastMode(&got) != "" {
		t.Fatal("toggle did not disable priority tier", got)
	}
	// A request beside the Chat must not think as hard as the Chat itself.
	hard := c.ModelSelection{Options: map[string]any{ReasoningEffortOptionID: "max", ModelVariantOptionID: "max", FastModeOptionID: "priority"}}
	for want, model := range map[string]c.ProviderModel{
		"high": {ReasoningEfforts: []string{"high", "max"}, VariantOptions: []string{"high", "max"}, ServiceTiers: []string{"priority"}},
		"":     {VariantOptions: []string{"max-custom", "deep"}},
	} {
		if light := LightestModelSelection(hard, model); GetReasoningEffort(&light) != want || GetModelVariant(&light) != want || GetFastMode(&light) != "" {
			t.Fatalf("a short request runs with %v, want %q", light.Options, want)
		}
	}
	model = c.ProviderModel{}
	got = NormalizeModelSelection(selection, model)
	if !reflect.DeepEqual(got.Options, map[string]any{"custom": 42}) {
		t.Fatal("unsupported options reached execution", got)
	}
}
