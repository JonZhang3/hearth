package runtime

import (
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"slices"
)

// ProviderSelectionEntry is the selection-related projection of one configured
// Provider and its snapshot/probe ownership. Capture it under the registry lock;
// nil generations mean absent proof, distinct from any numeric generation.
type ProviderSelectionEntry struct {
	InstanceID         string
	Enabled            bool
	Snapshot           *ProviderSelectionSnapshot
	AdapterGeneration  *uint64
	SettledGeneration  *uint64
	VerifiedGeneration *uint64
}
type ProviderSelectionSnapshot = c.ProviderSnapshot

// ProviderSelectionView must use the original orderedConfigs order for first
// selection. It is read-only; callers retain persistence and lifecycle ownership.
type ProviderSelectionView []ProviderSelectionEntry

func (entry ProviderSelectionEntry) verified() bool {
	return entry.Snapshot != nil && entry.Snapshot.Status == "ready" && entry.AdapterGeneration != nil && entry.VerifiedGeneration != nil && *entry.AdapterGeneration == *entry.VerifiedGeneration
}
func (entry ProviderSelectionEntry) settled() bool {
	return entry.AdapterGeneration != nil && entry.SettledGeneration != nil && *entry.AdapterGeneration == *entry.SettledGeneration
}
func (view ProviderSelectionView) find(id string) *ProviderSelectionEntry {
	for i := range view {
		if view[i].InstanceID == id {
			return &view[i]
		}
	}
	return nil
}

// KnownSelection accepts cached catalog membership without claiming execution
// readiness. Settings additionally validate the explicitly selected effort.
func (view ProviderSelectionView) KnownSelection(selection c.ModelSelection, validateEffort bool) bool {
	entry := view.find(selection.InstanceID)
	if entry == nil || !entry.Enabled || entry.Snapshot == nil {
		return false
	}
	for _, model := range entry.Snapshot.Models {
		if model.ID == selection.Model && model.Availability != "unavailable" {
			effort := core.GetReasoningEffort(&selection)
			return !validateEffort || effort == "" || slices.Contains(model.ReasoningEfforts, effort)
		}
	}
	return false
}
func (view ProviderSelectionView) OperationalSelection(selection c.ModelSelection) bool {
	entry := view.find(selection.InstanceID)
	return entry != nil && entry.verified() && view.KnownSelection(selection, false)
}
func (view ProviderSelectionView) ResolveOperationalSelection(selection c.ModelSelection) *c.ModelSelection {
	if !view.OperationalSelection(selection) {
		return nil
	}
	for _, model := range view.find(selection.InstanceID).Snapshot.Models {
		if model.ID == selection.Model {
			normalized := core.NormalizeModelSelection(selection, model)
			return &normalized
		}
	}
	return nil
}

// resolveChatLaunch uses a fresh CLI catalog for Providers whose adapter
// performs execution verification during launch. Cached catalogs and checks
// from replaced adapters must never authorize a new process.
func (view ProviderSelectionView) resolveChatLaunch(selection c.ModelSelection, kind string) *c.ModelSelection {
	if kind == "codex" {
		return view.ResolveOperationalSelection(selection)
	}
	entry := view.find(selection.InstanceID)
	if entry == nil || !entry.settled() || entry.Snapshot == nil || entry.Snapshot.Kind != kind ||
		entry.Snapshot.Status != "ready" || !entry.Snapshot.Installed || !view.KnownSelection(selection, false) {
		return nil
	}
	for _, model := range entry.Snapshot.Models {
		if model.ID == selection.Model {
			resolved := core.NormalizeModelSelection(selection, model)
			return &resolved
		}
	}
	return nil
}

// FirstOperationalSelection waits for earlier enabled Providers when settling
// the initial preference, rather than letting probe completion order pick it.
func (view ProviderSelectionView) FirstOperationalSelection(requireSettled bool) *c.ModelSelection {
	for _, entry := range view {
		if !entry.Enabled {
			continue
		}
		if requireSettled && !entry.settled() {
			return nil
		}
		if !entry.verified() {
			continue
		}
		var selected *c.ProviderModel
		for i := range entry.Snapshot.Models {
			model := &entry.Snapshot.Models[i]
			if model.Availability == "unavailable" {
				continue
			}
			if selected == nil {
				selected = model
			}
			if model.IsDefault {
				selected = model
				break
			}
		}
		if selected != nil {
			result := core.NormalizeModelSelection(c.ModelSelection{InstanceID: entry.InstanceID, Model: selected.ID}, *selected)
			return &result
		}
	}
	return nil
}

// TerminalLaunchable also allows authentication, but only after the active
// adapter generation has settled. This does not imply Chat execution readiness:
// a CLI too old for Chats still runs by itself.
func (entry ProviderSelectionEntry) TerminalLaunchable() bool {
	return entry.Snapshot != nil && entry.Snapshot.Installed && (entry.Snapshot.Status == "ready" || entry.Snapshot.Status == "unauthenticated" || entry.Snapshot.Status == "incompatible" && entry.Snapshot.NeededVersion != nil) && entry.settled()
}
