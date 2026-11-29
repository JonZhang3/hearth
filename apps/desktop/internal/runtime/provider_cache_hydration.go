package runtime

import c "github.com/JonZhang3/hearth/internal/contracts"

type ProviderCacheReader interface {
	GetProviderSnapshotCache(string) (*c.ProviderSnapshotCache, error)
	GetProviderModelCatalog(string) (*c.ProviderModelCatalog, error)
}

// HydrateProviderSnapshot prefers a matching full cache over the model catalog.
// The caller supplies the current config's checking snapshot. A cache may display
// known models immediately, but never restores execution proof or ready status.
func HydrateProviderSnapshot(storage ProviderCacheReader, checking c.ProviderSnapshot, fingerprint string) (*c.ProviderSnapshot, error) {
	cached, err := storage.GetProviderSnapshotCache(checking.InstanceID)
	if err != nil {
		return nil, err
	}
	if cached != nil && cached.Kind == checking.Kind && cached.ConfigFingerprint == fingerprint {
		snapshot := cached.Snapshot
		snapshot.DisplayName = checking.DisplayName
		snapshot.Status = "checking"
		stale := len(snapshot.Models) > 0
		snapshot.ModelsStale = &stale
		return &snapshot, nil
	}
	catalog, err := storage.GetProviderModelCatalog(checking.InstanceID)
	if err != nil {
		return nil, err
	}
	if catalog == nil || catalog.Kind != checking.Kind || catalog.ConfigFingerprint != fingerprint {
		return nil, nil
	}
	checking.Models = catalog.Models
	stale := true
	checking.ModelsStale = &stale
	checking.CheckedAt = catalog.DiscoveredAt
	return &checking, nil
}
