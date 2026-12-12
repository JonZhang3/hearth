package runtime

import c "github.com/JonZhang3/hearth/internal/contracts"

type ProviderCacheReader interface {
	GetProviderSnapshotCache(string) (*c.ProviderSnapshotCache, error)
}

// HydrateProviderSnapshot restores a matching cached probe result.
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
	return nil, nil
}
