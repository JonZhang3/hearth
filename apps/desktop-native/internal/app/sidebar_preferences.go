package app

import (
	"maps"
	"slices"
	"sync"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

const sidebarUpdateErrorKey = "navigation.sidebarUpdateFailed"

// SidebarPreferencesState owns only the original provider's asynchronous state.
// UI, drag geometry, transport subscriptions and translated toasts stay with their
// respective owners. Complete methods return effects for the UI dispatcher.
type SidebarPreferencesState struct {
	mu                             sync.Mutex
	state                          c.SidebarState
	mounted, loaded, busy, pending bool
	request, mutation              uint64
}

type SidebarPreferencesSnapshot struct {
	State        c.SidebarState
	Busy, Loaded bool
}
type SidebarPreferenceEffect struct {
	Changed  bool
	ErrorKey string
	// Refresh identifies the required post-commit read. The mutation remains busy
	// until that read settles and FinishMutation is called, even on refresh failure.
	Refresh uint64
}

// NewSidebarPreferencesState starts unloaded, as the original provider does.
func NewSidebarPreferencesState() *SidebarPreferencesState {
	return &SidebarPreferencesState{state: c.SidebarState{ProjectOrder: []string{}, WorkspaceOrders: map[string][]string{}, Pins: []c.SidebarPin{}}}
}
func cloneSidebarState(value c.SidebarState) c.SidebarState {
	value.ProjectOrder = slices.Clone(value.ProjectOrder)
	value.Pins = slices.Clone(value.Pins)
	value.WorkspaceOrders = maps.Clone(value.WorkspaceOrders)
	for key, ids := range value.WorkspaceOrders {
		value.WorkspaceOrders[key] = slices.Clone(ids)
	}
	return value
}

// Mount starts the initial read. A newly constructed owner represents a new UI
// lifetime; remounting this owner models the original effect reattachment.
func (s *SidebarPreferencesState) Mount() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mounted = true
	s.request++
	return s.request
}

// Unmount invalidates reads without canceling a Runtime mutation already accepted.
func (s *SidebarPreferencesState) Unmount() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mounted = false
	s.request++
}

// BeginRefresh is shared by initial load, project changes, sidebar.changed and
// Runtime restart. Only the most recently requested read may publish its result.
func (s *SidebarPreferencesState) BeginRefresh() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.request++
	return s.request
}

// Snapshot returns a detached view; consumers cannot mutate accepted preferences.
func (s *SidebarPreferencesState) Snapshot() SidebarPreferencesSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return SidebarPreferencesSnapshot{State: cloneSidebarState(s.state), Busy: s.busy || !s.loaded, Loaded: s.loaded}
}

// CompleteRefresh suppresses stale successes and stale errors alike.
func (s *SidebarPreferencesState) CompleteRefresh(request uint64, value *c.SidebarState, err error) SidebarPreferenceEffect {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.mounted || request != s.request {
		return SidebarPreferenceEffect{}
	}
	if err != nil || value == nil {
		return SidebarPreferenceEffect{ErrorKey: sidebarUpdateErrorKey}
	}
	s.state = cloneSidebarState(*value)
	s.loaded = true
	return SidebarPreferenceEffect{Changed: true}
}

// BeginMutation excludes concurrent preference writes and invalidates prior reads.
// The caller invokes exactly one original pin or move operation for an accepted ID.
func (s *SidebarPreferencesState) BeginMutation() (uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending {
		return 0, false
	}
	s.pending = true
	s.busy = true
	s.request++
	s.mutation++
	return s.mutation, true
}

// ResolveMutation publishes the committed snapshot before requesting a fresh read.
// A mutation error remains visible even after unmount, matching the original toast
// ownership; a refresh error is instead guarded by its request/lifetime generation.
func (s *SidebarPreferencesState) ResolveMutation(mutation uint64, value *c.SidebarState, err error) SidebarPreferenceEffect {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.pending || mutation != s.mutation {
		return SidebarPreferenceEffect{}
	}
	if err != nil || value == nil {
		s.pending = false
		if s.mounted {
			s.busy = false
		}
		return SidebarPreferenceEffect{ErrorKey: sidebarUpdateErrorKey}
	}
	s.request++
	effect := SidebarPreferenceEffect{}
	if s.mounted {
		s.state = cloneSidebarState(*value)
		effect.Changed = true
	}
	s.request++
	effect.Refresh = s.request
	return effect
}

// FinishMutation releases the write exclusion after the post-commit read settles.
func (s *SidebarPreferencesState) FinishMutation(mutation uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.pending || mutation != s.mutation {
		return
	}
	s.pending = false
	if s.mounted {
		s.busy = false
	}
}
