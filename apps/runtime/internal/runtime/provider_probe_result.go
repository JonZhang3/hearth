package runtime

import (
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ReconcileProviderProbeSnapshot applies the original runProbe catalog rules.
// Call only after authoritative adapter/account and both generation checks.
// Discovered models must be saved before publishing the returned snapshot; an
// empty discovered list must not replace the durable last-known model catalog.
func ReconcileProviderProbeSnapshot(snapshot c.ProviderSnapshot, previous *c.ProviderSnapshot, adapterKind string) (c.ProviderSnapshot, []c.ProviderModel) {
	rawModels := make([]json.RawMessage, 0, len(snapshot.Models))
	for _, model := range snapshot.Models {
		raw, err := json.Marshal(model)
		if err != nil {
			continue
		}
		rawModels = append(rawModels, raw)
	}
	discovered := c.NormalizeProviderModels(rawModels)
	stale := false
	if len(discovered) > 0 {
		snapshot.Models = discovered
	} else if previous != nil && len(previous.Models) > 0 && (adapterKind != "opencode" || snapshot.Status != "ready") {
		snapshot.Models = previous.Models
		stale = true
	}
	snapshot.ModelsStale = &stale
	return snapshot, discovered
}

// ProviderProbeFailureSnapshot keeps installation facts from the previous probe:
// a deadline or transport failure is not evidence that the CLI was uninstalled.
func ProviderProbeFailureSnapshot(checking c.ProviderSnapshot, previous *c.ProviderSnapshot, message string) c.ProviderSnapshot {
	if previous != nil && previous.Installed {
		checking.Installed = true
		checking.Version = previous.Version
	}
	checking.Status = "error"
	checking.Message = &message
	return checking
}
