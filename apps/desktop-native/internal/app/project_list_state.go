package app

import (
	"encoding/json"
	"maps"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProjectListState owns the original Store projection shared by project changes
// and workspace restoration. List mutations and navigation cleanup commit under
// one lock; initialization and Provider/SSH effects remain in the controller.
type ProjectListState struct {
	mu         sync.Mutex
	projects   []c.ProjectWithWorkspaces
	versions   map[string]uint64
	baseline   map[string]uint64
	refreshing bool
	request    uint64
	navigation ProjectNavigationState
	now        func() time.Time
}

func NewProjectListState() *ProjectListState {
	return &ProjectListState{projects: []c.ProjectWithWorkspaces{}, versions: map[string]uint64{}, navigation: ProjectNavigationState{WorkspaceSessions: map[string]*c.WorkspaceSession{}}, now: time.Now}
}
func cloneProjects(projects []c.ProjectWithWorkspaces) ([]c.ProjectWithWorkspaces, error) {
	raw, err := json.Marshal(projects)
	if err != nil {
		return nil, err
	}
	return c.ParseProjectList(raw)
}

// BeginRefresh shares the in-flight ID; an async caller joins the existing work
// when accepted is false rather than starting another refresh operation.
func (s *ProjectListState) BeginRefresh() (id uint64, accepted bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refreshing {
		return s.request, false
	}
	s.request++
	s.refreshing = true
	s.baseline = maps.Clone(s.versions)
	return s.request, true
}
func (s *ProjectListState) CompleteRefresh(id uint64, projects []c.ProjectWithWorkspaces, refreshErr error) {
	var owned []c.ProjectWithWorkspaces
	if refreshErr == nil {
		owned, refreshErr = cloneProjects(projects)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.refreshing || id != s.request {
		return
	}
	s.refreshing = false
	defer func() { s.baseline = nil }()
	if refreshErr != nil {
		return
	} // Original background refresh suppresses failure.
	s.projects = MergeRefreshedProjects(s.projects, owned, s.baseline, s.versions)
}
func (s *ProjectListState) Snapshot() ([]c.ProjectWithWorkspaces, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	projects, err := cloneProjects(s.projects)
	if err != nil {
		panic(err)
	}
	return projects, s.refreshing
}

// SetInitial installs a validated initial list without marking a user mutation.
func (s *ProjectListState) SetInitial(projects []c.ProjectWithWorkspaces) error {
	owned, err := cloneProjects(projects)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.projects = owned
	return nil
}
func (s *ProjectListState) ApplyProjectMutation(project c.ProjectWithWorkspaces) error {
	owned, err := cloneProjects([]c.ProjectWithWorkspaces{project})
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.versions[project.Project.ID]++
	for i, entry := range s.projects {
		if entry.Project.ID == project.Project.ID {
			s.projects[i] = owned[0]
		}
	}
	return nil
}
func (s *ProjectListState) ApplyProjectListMutation(projects []c.ProjectWithWorkspaces, projectID string) error {
	owned, err := cloneProjects(projects)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.versions[projectID]++
	application := s.navigation.Application
	next := ReconcileApplicationProjects(application, owned, s.now().UTC().Format("2006-01-02T15:04:05.000Z"))
	live := map[string]bool{}
	for _, entry := range owned {
		for _, workspace := range entry.Workspaces {
			live[workspace.ID] = true
		}
	}
	selectionRemoved := s.navigation.SelectingWorkspaceID != nil && !live[*s.navigation.SelectingWorkspaceID]
	if next != application || selectionRemoved {
		s.navigation.WorkspaceMutationGeneration++
	}
	s.navigation.Application = next
	if selectionRemoved {
		s.navigation.SelectingWorkspaceID = nil
	}
	for id := range s.navigation.WorkspaceSessions {
		if !live[id] {
			delete(s.navigation.WorkspaceSessions, id)
		}
	}
	if s.navigation.SelectedWorkspaceSessionID != nil && !live[*s.navigation.SelectedWorkspaceSessionID] {
		s.navigation.SelectedWorkspaceSessionID = nil
	}
	s.projects = owned
	return nil
}

// MergeRefreshedProjects retains mutations accepted after the refresh began,
// including newly added projects and deletions that a stale response resurrects.
func MergeRefreshedProjects(current, refreshed []c.ProjectWithWorkspaces, baseline, versions map[string]uint64) []c.ProjectWithWorkspaces {
	currentByID := map[string]c.ProjectWithWorkspaces{}
	for _, entry := range current {
		currentByID[entry.Project.ID] = entry
	}
	refreshedIDs := map[string]bool{}
	result := []c.ProjectWithWorkspaces{}
	for _, entry := range refreshed {
		id := entry.Project.ID
		refreshedIDs[id] = true
		if versions[id] == baseline[id] {
			result = append(result, entry)
		} else if current, exists := currentByID[id]; exists {
			result = append(result, current)
		}
	}
	for _, entry := range current {
		if !refreshedIDs[entry.Project.ID] && versions[entry.Project.ID] != baseline[entry.Project.ID] {
			result = append(result, entry)
		}
	}
	return result
}

// ReconcileApplicationProjects preserves offline workspaces: only missing IDs
// clear navigation, exactly as the original initialization/list-mutation helper.
func ReconcileApplicationProjects(application *c.ApplicationSession, projects []c.ProjectWithWorkspaces, updatedAt string) *c.ApplicationSession {
	if application == nil {
		return nil
	}
	projectExists := application.CurrentProjectID == nil
	workspaceExists := application.CurrentWorkspaceID == nil
	for _, entry := range projects {
		if application.CurrentProjectID != nil && entry.Project.ID == *application.CurrentProjectID {
			projectExists = true
		}
		for _, workspace := range entry.Workspaces {
			if application.CurrentWorkspaceID != nil && workspace.ID == *application.CurrentWorkspaceID {
				workspaceExists = true
			}
		}
	}
	if projectExists && workspaceExists {
		return application
	}
	next := *application
	next.CurrentProjectID = nil
	next.CurrentWorkspaceID = nil
	next.CurrentView = "standalone-chat"
	next.UpdatedAt = updatedAt
	return &next
}
