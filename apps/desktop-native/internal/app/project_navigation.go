package app

import (
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProjectNavigationState is the existing app-store selection/session projection;
// generation is shared with all asynchronous worktree restore/selection work.
type ProjectNavigationState struct {
	Application                *c.ApplicationSession
	SelectingWorktreeID        *string
	WorktreeSessions           map[string]*c.WorktreeSession
	SelectedWorktreeSessionID  *string
	WorktreeMutationGeneration uint64
}
type ProjectStateSnapshot struct {
	Projects   []c.ProjectWithWorktrees
	Refreshing bool
	Navigation ProjectNavigationState
}

func cloneNavigation(input ProjectNavigationState) (ProjectNavigationState, error) {
	output := input
	if input.Application != nil {
		raw, err := json.Marshal(input.Application)
		if err != nil {
			return output, err
		}
		output.Application, err = c.ParseApplicationSession(raw)
		if err != nil {
			return output, err
		}
	}
	if input.SelectingWorktreeID != nil {
		id := *input.SelectingWorktreeID
		output.SelectingWorktreeID = &id
	}
	if input.SelectedWorktreeSessionID != nil {
		id := *input.SelectedWorktreeSessionID
		output.SelectedWorktreeSessionID = &id
	}
	output.WorktreeSessions = map[string]*c.WorktreeSession{}
	for id, session := range input.WorktreeSessions {
		raw, err := json.Marshal(session)
		if err != nil {
			return output, err
		}
		value, err := c.ParseWorktreeSession(raw)
		if err != nil {
			return output, err
		}
		output.WorktreeSessions[id] = value
	}
	return output, nil
}

// SetNavigation installs validated state during Store initialization. Async
// restoration must instead use CommitWorktreeRestore with its captured token.
func (s *ProjectListState) SetNavigation(navigation ProjectNavigationState) error {
	owned, err := cloneNavigation(navigation)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.navigation = owned
	return nil
}

// SnapshotWithNavigation reads a list and its reconciled selection atomically.
func (s *ProjectListState) SnapshotWithNavigation() ProjectStateSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	projects, err := cloneProjects(s.projects)
	if err != nil {
		panic(err)
	}
	navigation, err := cloneNavigation(s.navigation)
	if err != nil {
		panic(err)
	}
	return ProjectStateSnapshot{Projects: projects, Refreshing: s.refreshing, Navigation: navigation}
}

// BeginWorktreeRestore matches initializeWorktree's generation advance and
// selectingWorktreeId reset before Provider discovery and snapshot loading.
func (s *ProjectListState) BeginWorktreeRestore() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.navigation.WorktreeMutationGeneration++
	s.navigation.SelectingWorktreeID = nil
	return s.navigation.WorktreeMutationGeneration
}
func (s *ProjectListState) IsWorktreeGeneration(generation uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return generation == s.navigation.WorktreeMutationGeneration
}

// CommitWorktreeRestore prevents a late read from reviving a removed selection.
// The true result authorizes the controller's original Chat hydration follow-up.
func (s *ProjectListState) CommitWorktreeRestore(generation uint64, session *c.WorktreeSession) (bool, error) {
	raw, err := json.Marshal(session)
	if err != nil {
		return false, err
	}
	owned, err := c.ParseWorktreeSession(raw)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if generation != s.navigation.WorktreeMutationGeneration {
		return false, nil
	}
	s.navigation.WorktreeSessions[owned.WorktreeID] = owned
	id := owned.WorktreeID
	s.navigation.SelectedWorktreeSessionID = &id
	return true, nil
}
