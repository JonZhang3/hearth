package app

import (
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProjectNavigationState is the existing app-store selection/session projection;
// generation is shared with all asynchronous workspace restore/selection work.
type ProjectNavigationState struct {
	Application                 *c.ApplicationSession
	SelectingWorkspaceID        *string
	WorkspaceSessions           map[string]*c.WorkspaceSession
	SelectedWorkspaceSessionID  *string
	WorkspaceMutationGeneration uint64
}
type ProjectStateSnapshot struct {
	Projects   []c.ProjectWithWorkspaces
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
	if input.SelectingWorkspaceID != nil {
		id := *input.SelectingWorkspaceID
		output.SelectingWorkspaceID = &id
	}
	if input.SelectedWorkspaceSessionID != nil {
		id := *input.SelectedWorkspaceSessionID
		output.SelectedWorkspaceSessionID = &id
	}
	output.WorkspaceSessions = map[string]*c.WorkspaceSession{}
	for id, session := range input.WorkspaceSessions {
		raw, err := json.Marshal(session)
		if err != nil {
			return output, err
		}
		value, err := c.ParseWorkspaceSession(raw)
		if err != nil {
			return output, err
		}
		output.WorkspaceSessions[id] = value
	}
	return output, nil
}

// SetNavigation installs validated state during Store initialization. Async
// restoration must instead use CommitWorkspaceRestore with its captured token.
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

// BeginWorkspaceRestore matches initializeWorkspace's generation advance and
// selectingWorkspaceId reset before Provider discovery and snapshot loading.
func (s *ProjectListState) BeginWorkspaceRestore() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.navigation.WorkspaceMutationGeneration++
	s.navigation.SelectingWorkspaceID = nil
	return s.navigation.WorkspaceMutationGeneration
}
func (s *ProjectListState) IsWorkspaceGeneration(generation uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return generation == s.navigation.WorkspaceMutationGeneration
}

// CommitWorkspaceRestore prevents a late read from reviving a removed selection.
// The true result authorizes the controller's original Chat hydration follow-up.
func (s *ProjectListState) CommitWorkspaceRestore(generation uint64, session *c.WorkspaceSession) (bool, error) {
	raw, err := json.Marshal(session)
	if err != nil {
		return false, err
	}
	owned, err := c.ParseWorkspaceSession(raw)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if generation != s.navigation.WorkspaceMutationGeneration {
		return false, nil
	}
	s.navigation.WorkspaceSessions[owned.WorkspaceID] = owned
	id := owned.WorkspaceID
	s.navigation.SelectedWorkspaceSessionID = &id
	return true, nil
}
