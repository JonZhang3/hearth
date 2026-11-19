package runtime

import (
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"time"
)

type ProviderProbeStorage interface {
	ProviderApplicationSettingsStorage
	SaveProviderModelCatalog(c.ProviderModelCatalog) (*c.ProviderModelCatalog, error)
	SaveProviderSnapshotCache(c.ProviderSnapshotCache) (*c.ProviderSnapshotCache, error)
}

// ProviderProbeCommitIdentity comes from the authoritative adapter and current
// persisted config fingerprint. Full config remains owned by ProviderRegistry.
type ProviderProbeCommitIdentity struct {
	InstanceID, Kind, ConfigFingerprint string
	MetadataOnly                        bool
}
type CommittedProviderProbe struct {
	Snapshot            c.ProviderSnapshot
	ApplicationSettings c.ProviderApplicationSettings
	TerminalLaunchable  bool
}

// CommitProviderProbe ports the synchronous admitted-result section of runProbe.
// Call under the probe owner's admission lock with the current ordered view;
// generation/account checks must already have passed. View mutations intentionally
// precede full-cache persistence, preserving the original failure boundary.
// Publish the returned data only after all writes succeed; maintenance metadata
// and event identity still belong to the full registry publication owner.
func CommitProviderProbe(storage ProviderProbeStorage, view ProviderSelectionView, identity ProviderProbeCommitIdentity, generation uint64, snapshot c.ProviderSnapshot) (*CommittedProviderProbe, error) {
	entry := view.find(identity.InstanceID)
	if entry == nil {
		return nil, errors.New("probe commit requires configured Provider selection entry")
	}
	snapshot, discovered := ReconcileProviderProbeSnapshot(snapshot, entry.Snapshot, identity.Kind)
	if len(discovered) > 0 {
		_, err := storage.SaveProviderModelCatalog(c.ProviderModelCatalog{InstanceID: identity.InstanceID, Kind: identity.Kind, ConfigFingerprint: identity.ConfigFingerprint, Models: discovered, DiscoveredAt: time.Now().UTC().Format("2006-01-02T15:04:05.000Z")})
		if err != nil {
			return nil, err
		}
	}
	entry.Snapshot = &snapshot
	entry.SettledGeneration = &generation
	entry.VerifiedGeneration = nil
	if snapshot.Status == "ready" && !identity.MetadataOnly {
		entry.VerifiedGeneration = &generation
	}
	_, err := storage.SaveProviderSnapshotCache(c.ProviderSnapshotCache{InstanceID: identity.InstanceID, Kind: identity.Kind, ConfigFingerprint: identity.ConfigFingerprint, Snapshot: snapshot, CheckedAt: snapshot.CheckedAt})
	if err != nil {
		return nil, err
	}
	if atomic, ok := storage.(interface {
		seedProviderModelSelections(*c.ModelSelection) (*c.ProviderApplicationSettings, error)
	}); ok {
		settings, err := atomic.seedProviderModelSelections(view.FirstOperationalSelection(true))
		if err != nil {
			return nil, err
		}
		return &CommittedProviderProbe{Snapshot: snapshot, ApplicationSettings: *settings, TerminalLaunchable: entry.Enabled && entry.TerminalLaunchable()}, nil
	}
	settings, err := storage.GetProviderApplicationSettings()
	if err != nil {
		return nil, err
	}
	if settings.CommitMessageModel == nil || settings.DefaultChatModel == nil {
		if initial := view.FirstOperationalSelection(true); initial != nil {
			if settings.CommitMessageModel == nil {
				settings.CommitMessageModel = initial
			}
			if settings.DefaultChatModel == nil {
				settings.DefaultChatModel = initial
			}
			settings, err = storage.SaveProviderApplicationSettings(*settings)
			if err != nil {
				return nil, err
			}
		}
	}
	return &CommittedProviderProbe{Snapshot: snapshot, ApplicationSettings: *settings, TerminalLaunchable: entry.Enabled && entry.TerminalLaunchable()}, nil
}
