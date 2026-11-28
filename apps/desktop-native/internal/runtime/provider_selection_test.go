package runtime

import (
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"strings"
	"testing"
)

// Cached catalog membership may keep a saved choice valid, but cannot authorize
// execution using an old adapter's readiness or another Provider's credentials.
func TestProviderSelectionRequiresCurrentExecutionProof(t *testing.T) {
	t.Parallel()
	old, current := uint64(1), uint64(2)
	entry := ProviderSelectionEntry{InstanceID: "chosen", Enabled: true, AdapterGeneration: &current, VerifiedGeneration: &old, SettledGeneration: &old, Snapshot: &ProviderSelectionSnapshot{Status: "ready", Installed: true, Models: []c.ProviderModel{{ID: "model", Availability: "available", ReasoningEfforts: []string{"high"}}}}}
	view := ProviderSelectionView{entry}
	selection := c.ModelSelection{InstanceID: "chosen", Model: "model", Options: map[string]any{"reasoningEffort": "stale"}}
	if !view.KnownSelection(selection, false) || view.KnownSelection(selection, true) {
		t.Fatal("catalog membership confused with effort validation")
	}
	if view.OperationalSelection(selection) || view.ResolveOperationalSelection(selection) != nil || view[0].TerminalLaunchable() {
		t.Fatal("old adapter proof authorized execution")
	}
	view[0].VerifiedGeneration = &current
	view[0].SettledGeneration = &current
	resolved := view.ResolveOperationalSelection(selection)
	if resolved == nil || resolved.InstanceID != "chosen" || resolved.Options["reasoningEffort"] != "high" {
		t.Fatal("ready selection lost identity or normalization", resolved)
	}
	selection.InstanceID = "other"
	if view.ResolveOperationalSelection(selection) != nil {
		t.Fatal("selection switched to another configured account")
	}
	view[0].Snapshot.Status = "unauthenticated"
	if !view[0].TerminalLaunchable() || view.FirstOperationalSelection(false) != nil {
		t.Fatal("authentication Terminal readiness became Chat readiness")
	}
}

// Initial default preference must follow configured order, not whichever probe
// completes first; a settled failure may allow the next ready Provider.
func TestInitialProviderSelectionWaitsForEarlierProbe(t *testing.T) {
	t.Parallel()
	generation := uint64(1)
	ready := func(id string) ProviderSelectionEntry {
		return ProviderSelectionEntry{InstanceID: id, Enabled: true, AdapterGeneration: &generation, SettledGeneration: &generation, VerifiedGeneration: &generation, Snapshot: &ProviderSelectionSnapshot{Status: "ready", Models: []c.ProviderModel{{ID: "first", Availability: "available"}, {ID: "default", Availability: "available", IsDefault: true}}}}
	}
	view := ProviderSelectionView{ready("earlier"), ready("later")}
	view[0].SettledGeneration = nil
	view[0].VerifiedGeneration = nil
	if view.FirstOperationalSelection(true) != nil {
		t.Fatal("later probe completion stole initial preference")
	}
	view[0].SettledGeneration = &generation
	if got := view.FirstOperationalSelection(true); got == nil || got.InstanceID != "later" || got.Model != "default" {
		t.Fatal("settled unavailable provider blocked fallback", got)
	}
	view[0].VerifiedGeneration = &generation
	if got := view.FirstOperationalSelection(true); got == nil || got.InstanceID != "earlier" {
		t.Fatal("configured order lost", got)
	}
	view[0].Enabled = false
	if got := view.FirstOperationalSelection(true); got == nil || got.InstanceID != "later" {
		t.Fatal("disabled provider remained executable", got)
	}
}

// A malformed or duplicate discovery entry must not overwrite the first valid
// model and thereby change whether a persisted selection is executable.
func TestProviderDiscoveryRejectsMalformedAndDuplicateModels(t *testing.T) {
	t.Parallel()
	models := c.NormalizeProviderModels([]json.RawMessage{
		json.RawMessage(`{"id":"chosen","name":"Invalid","reasoningEfforts":[""]}`),
		json.RawMessage(`{"id":"chosen","name":"Valid","availability":"available","reasoningEfforts":["high"]}`),
		json.RawMessage(`{"id":"chosen","name":"Duplicate","availability":"unavailable"}`),
		json.RawMessage(`{"id":"other","name":"Other","contextWindowTokens":-1}`),
	})
	if len(models) != 1 || models[0].Name != "Valid" {
		t.Fatal("discovery overwrote valid catalog", models)
	}
	generation := uint64(1)
	view := ProviderSelectionView{{InstanceID: "provider", Enabled: true, AdapterGeneration: &generation, VerifiedGeneration: &generation, Snapshot: &ProviderSelectionSnapshot{Status: "ready", Models: models}}}
	selected := c.ModelSelection{InstanceID: "provider", Model: "chosen", Options: map[string]any{"reasoningEffort": "high"}}
	if !view.KnownSelection(selected, true) || !view.OperationalSelection(selected) {
		t.Fatal("valid discovery became unavailable")
	}
	selected.Model = "other"
	if view.OperationalSelection(selected) {
		t.Fatal("invalid discovery authorized model execution")
	}
}

// A capability from another Provider must not authorize an action merely because
// its name is familiar; malformed snapshots cannot enter the trusted catalog.
func TestProviderSnapshotRejectsForeignCapabilities(t *testing.T) {
	t.Parallel()
	raw := []byte(`{"instanceId":"chosen","kind":"codex","displayName":"Chosen","status":"ready","installed":true,"auth":{"status":"authenticated","account":" user "},"version":null,"models":[{"id":"model","name":"Model"}],"capabilities":{"provider":"codex","resume":true,"features":["thread.fork"]},"checkedAt":"2026-11-07T00:00:00Z"}`)
	snapshot, err := c.ParseProviderSnapshot(raw)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Auth.Account != "user" {
		t.Fatal("authentication metadata not normalized")
	}
	generation := uint64(1)
	view := ProviderSelectionView{{InstanceID: "chosen", Enabled: true, AdapterGeneration: &generation, VerifiedGeneration: &generation, Snapshot: snapshot}}
	if !view.OperationalSelection(c.ModelSelection{InstanceID: "chosen", Model: "model"}) {
		t.Fatal("validated ready snapshot not usable")
	}
	for _, invalid := range []string{
		strings.Replace(string(raw), `"thread.fork"`, `"resources.reload"`, 1),
		strings.Replace(string(raw), `"resume":true`, `"resume":false`, 1),
		strings.Replace(string(raw), `"id":"model"`, `"id":""`, 1),
		strings.Replace(string(raw), `"version":null,`, ``, 1),
	} {
		if _, err := c.ParseProviderSnapshot([]byte(invalid)); err == nil {
			t.Fatal("untrusted snapshot accepted", invalid)
		}
	}
}

// An explicit native CLI launch must use the current Provider generation.
// A ready cached catalog cannot authorize a process after a Provider change.
func TestExplicitNativeChatLaunchRequiresCurrentProviderCatalog(t *testing.T) {
	t.Parallel()
	active, old := uint64(3), uint64(2)
	selection := c.ModelSelection{InstanceID: "pi", Model: "fixture"}
	view := ProviderSelectionView{{InstanceID: "pi", Enabled: true, AdapterGeneration: &active, SettledGeneration: &active,
		Snapshot: &ProviderSelectionSnapshot{Kind: "pi", Installed: true, Status: "ready", Models: []c.ProviderModel{{ID: "fixture", Availability: "available"}}}}}
	if view.resolveNativeChatLaunch(selection, "pi") == nil || view.ResolveOperationalSelection(selection) != nil {
		t.Fatal("fresh native launch and global verified selection lost their distinct ownership")
	}
	view[0].SettledGeneration = &old
	if view.resolveNativeChatLaunch(selection, "pi") != nil {
		t.Fatal("replaced Provider's cached model could launch")
	}
	view[0].SettledGeneration = &active
	view[0].Snapshot.Status = "unauthenticated"
	if view.resolveNativeChatLaunch(selection, "pi") != nil {
		t.Fatal("unauthenticated model could launch")
	}
}
