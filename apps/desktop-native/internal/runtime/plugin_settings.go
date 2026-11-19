package runtime

import (
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"sync"
)

// PluginSettings owns the local desktop policy revision. Incoming relay policies
// remain in PluginPolicyState and never invoke this preference writer.
type PluginSettings struct {
	mu       sync.Mutex
	writes   KeyedOperationQueue
	owner    string
	revision uint64
	catalog  *BundledPluginCatalog
	policy   *PluginPolicyState
	read     func() []string
	save     func([]string) error
	changed  func()
}

// NewPluginSettings requires the original Provider settings boundary. Save must
// preserve unrelated settings; changed may read Snapshot but must not synchronously
// wait for another SetEnabled mutation on the same settings owner.
func NewPluginSettings(catalog *BundledPluginCatalog, read func() []string, save func([]string) error, changed func(), requiresPolicy bool) *PluginSettings {
	if catalog == nil || read == nil || save == nil || changed == nil {
		panic("plugin settings require catalog, preference IO and change notification")
	}
	s := &PluginSettings{owner: uuid.NewString(), catalog: catalog, read: read, save: save, changed: changed}
	s.policy = NewPluginPolicyState(catalog.PluginIDs(), func() []string {
		s.mu.Lock()
		defer s.mu.Unlock()
		return append([]string{}, s.read()...)
	}, requiresPolicy)
	return s
}
func (s *PluginSettings) Policy() *PluginPolicyState { return s.policy }

// Snapshot is detached from persisted preferences and keeps owner identity stable
// for this desktop lifetime. A new desktop receives a new identity at revision zero.
func (s *PluginSettings) Snapshot() c.PluginPolicy {
	s.mu.Lock()
	defer s.mu.Unlock()
	return c.PluginPolicy{Owner: s.owner, Revision: s.revision, Disabled: append([]string{}, s.read()...)}
}

// SetEnabled preserves preference order while applying Set semantics, including
// IDs absent from this bundle. Save failures cannot publish a successful revision.
func (s *PluginSettings) SetEnabled(ctx context.Context, id string, enabled bool) ([]c.PluginSummary, error) {
	value, err := s.writes.Run("plugins", func() (any, error) {
		if _, err := s.catalog.Read(ctx, s.policy, id); err != nil {
			return nil, err
		}
		s.mu.Lock()
		ids := []string{}
		seen := map[string]bool{}
		for _, current := range s.read() {
			if seen[current] || enabled && current == id {
				continue
			}
			seen[current] = true
			ids = append(ids, current)
		}
		if !enabled && !seen[id] {
			ids = append(ids, id)
		}
		if err := s.save(ids); err != nil {
			s.mu.Unlock()
			return nil, err
		}
		s.revision++
		s.mu.Unlock()
		s.changed()
		return s.catalog.List(ctx, s.policy), nil
	})
	if err != nil {
		return nil, err
	}
	return value.([]c.PluginSummary), nil
}
