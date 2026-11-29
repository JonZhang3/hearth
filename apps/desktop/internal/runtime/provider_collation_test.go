package runtime

import (
	c "github.com/JonZhang3/hearth/internal/contracts"
	"testing"
)

// Initial model choice must respect default-instance priority and stable ties,
// rather than silently switching the user's account after registry sorting.
func TestProviderOrderPreservesInitialSelectionOwnership(t *testing.T) {
	t.Parallel()
	configs := []c.ProviderInstanceConfig{
		{InstanceID: "custom", Kind: "codex", DisplayName: "A", Enabled: true},
		{InstanceID: "pi", Kind: "pi", DisplayName: "Pi", Enabled: true},
		{InstanceID: "claude", Kind: "claude", DisplayName: "Claude", Enabled: true},
	}
	ordered, err := OrderedProviderConfigs(configs, "en-US")
	if err != nil {
		t.Fatal(err)
	}
	generation := uint64(1)
	view := ProviderSelectionView{}
	for _, config := range ordered {
		view = append(view, ProviderSelectionEntry{InstanceID: config.InstanceID, Enabled: true, AdapterGeneration: &generation, SettledGeneration: &generation, VerifiedGeneration: &generation, Snapshot: &c.ProviderSnapshot{Status: "ready", Models: []c.ProviderModel{{ID: "m", Availability: "available"}}}})
	}
	if selected := view.FirstOperationalSelection(true); selected == nil || selected.InstanceID != "claude" {
		t.Fatal("custom account displaced default instance", selected)
	}
	if configs[0].InstanceID != "custom" {
		t.Fatal("sorting mutated storage snapshot")
	}
	// Canonically equivalent names compare equal: original stored order owns ties.
	configs = []c.ProviderInstanceConfig{{InstanceID: "first", Kind: "codex", DisplayName: "é"}, {InstanceID: "second", Kind: "codex", DisplayName: "e\u0301"}}
	ordered, err = OrderedProviderConfigs(configs, "en-US")
	if err != nil {
		t.Fatal(err)
	}
	if ordered[0].InstanceID != "first" {
		t.Fatal("equivalent label changed account priority")
	}
}
