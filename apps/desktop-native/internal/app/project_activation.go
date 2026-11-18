package app

import (
	"context"
	"fmt"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"sync"
	"time"
)

// ProjectActivationRuntime is the original project and session transport boundary.
type ProjectActivationRuntime interface {
	ListProjects(context.Context) ([]c.ProjectWithWorkspaces, error)
	AddProject(context.Context, c.ProjectAddInput) (*c.ProjectAddResult, error)
	GetApplicationSession(context.Context) (*c.ApplicationSession, error)
	UpdateApplicationSession(context.Context, *c.ApplicationSession) (*c.ApplicationSession, error)
	GetWorkspaceSession(context.Context, string) (*c.WorkspaceSession, error)
}

// ProjectActivation serializes navigation commits, keeping failed reads from
// changing the selected workspace or persisting a half-activated selection.
// Resource-bearing sessions remain owned by their feature controllers.
type ProjectActivation struct {
	mu      sync.Mutex
	runtime ProjectActivationRuntime
}
type ActivatedProjects struct {
	Projects    []c.ProjectWithWorkspaces
	Application *c.ApplicationSession
	Session     *c.WorkspaceSession
}

func NewProjectActivation(runtime ProjectActivationRuntime) *ProjectActivation {
	return &ProjectActivation{runtime: runtime}
}
func (a *ProjectActivation) Load(ctx context.Context) (*ActivatedProjects, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.load(ctx)
}
func (a *ProjectActivation) load(ctx context.Context) (*ActivatedProjects, error) {
	projects, err := a.runtime.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	application, err := a.runtime.GetApplicationSession(ctx)
	if err != nil {
		return nil, err
	}
	result := &ActivatedProjects{Projects: projects, Application: application}
	if application.CurrentWorkspaceID != nil {
		for _, p := range projects {
			for _, w := range p.Workspaces {
				if w.ID == *application.CurrentWorkspaceID {
					result.Session, err = a.runtime.GetWorkspaceSession(ctx, w.ID)
					return result, err
				}
			}
		}
	}
	return result, nil
}
func (a *ProjectActivation) Add(ctx context.Context, input c.ProjectAddInput) (*c.ProjectAddResult, *ActivatedProjects, error) {
	return a.AddWhileCurrent(ctx, input, func() bool { return true })
}

// AddWhileCurrent keeps the added project even if its activation is superseded.
func (a *ProjectActivation) AddWhileCurrent(ctx context.Context, input c.ProjectAddInput, current func() bool) (*c.ProjectAddResult, *ActivatedProjects, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	added, err := a.runtime.AddProject(ctx, input)
	if err != nil {
		return nil, nil, err
	}
	if added.Status != "added" || !current() {
		return added, nil, nil
	}
	projects, err := a.runtime.ListProjects(ctx)
	if err != nil {
		return added, nil, err
	}
	var selected *c.Workspace
	for _, p := range projects {
		if p.Project.ID != added.Project.Project.ID {
			continue
		}
		for _, w := range p.Workspaces {
			if selected == nil || w.IsMainWorktree {
				copy := w
				selected = &copy
			}
			if added.WorkspaceID != nil && w.ID == *added.WorkspaceID {
				copy := w
				selected = &copy
				break
			}
		}
	}
	if selected == nil {
		return added, nil, fmt.Errorf("added project has no workspace")
	}
	result, err := a.activateWhileCurrent(ctx, projects, *selected, current)
	return added, result, err
}
func (a *ProjectActivation) Select(ctx context.Context, id string) (*ActivatedProjects, error) {
	return a.SelectWhileCurrent(ctx, id, func() bool { return true })
}

// SelectWhileCurrent reads the destination before taking the activation lock.
// Only the current intent can commit the application selection.
func (a *ProjectActivation) SelectWhileCurrent(ctx context.Context, id string, current func() bool) (*ActivatedProjects, error) {
	if !current() {
		return nil, nil
	}
	projects, err := a.runtime.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range projects {
		for _, workspace := range p.Workspaces {
			if workspace.ID != id {
				continue
			}
			session, err := a.runtime.GetWorkspaceSession(ctx, id)
			if err != nil {
				return nil, err
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			return a.persistActivation(ctx, projects, workspace, session, current)
		}
	}
	return nil, fmt.Errorf("workspace is no longer available")
}

func (a *ProjectActivation) activateWhileCurrent(ctx context.Context, projects []c.ProjectWithWorkspaces, w c.Workspace, current func() bool) (*ActivatedProjects, error) {
	session, err := a.runtime.GetWorkspaceSession(ctx, w.ID)
	if err != nil {
		return nil, err
	}
	return a.persistActivation(ctx, projects, w, session, current)
}

func (a *ProjectActivation) persistActivation(ctx context.Context, projects []c.ProjectWithWorkspaces, w c.Workspace, session *c.WorkspaceSession, current func() bool) (*ActivatedProjects, error) {
	if !current() {
		return nil, nil
	}
	application, err := a.runtime.GetApplicationSession(ctx)
	if err != nil {
		return nil, err
	}
	next := *application
	next.CurrentProjectID = &w.ProjectID
	next.CurrentWorkspaceID = &w.ID
	next.CurrentView = "workspace"
	next.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if !current() {
		return nil, nil
	}
	persisted, err := a.runtime.UpdateApplicationSession(ctx, &next)
	if err != nil {
		return nil, err
	}
	return &ActivatedProjects{Projects: projects, Application: persisted, Session: session}, nil
}

// AfterProjectRemoval uses the selection captured before the mutation. Runtime
// removal may already have cleared its durable selection before this callback.
func (a *ProjectActivation) AfterProjectRemoval(ctx context.Context, removedProjectID string, before c.ApplicationSession) (*ActivatedProjects, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if before.CurrentProjectID == nil || *before.CurrentProjectID != removedProjectID {
		return a.load(ctx)
	}
	return a.selectRemovalFallback(ctx, before.CurrentProjectID, func() bool { return true })
}

// AfterWorkspaceRemoval keeps unrelated navigation and otherwise selects the
// nearest available Workspace before falling back to standalone Chat.
func (a *ProjectActivation) AfterWorkspaceRemoval(ctx context.Context, removedWorkspaceID string, before c.ApplicationSession) (*ActivatedProjects, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if before.CurrentWorkspaceID == nil || *before.CurrentWorkspaceID != removedWorkspaceID {
		return a.load(ctx)
	}
	return a.selectRemovalFallback(ctx, before.CurrentProjectID, func() bool { return true })
}

// RecoverMissingWorkspace chooses a fallback only while the recovery intent is current.
func (a *ProjectActivation) RecoverMissingWorkspace(ctx context.Context, preferredProjectID *string, current func() bool) (*ActivatedProjects, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !current() {
		return nil, nil
	}
	return a.selectRemovalFallback(ctx, preferredProjectID, current)
}

func (a *ProjectActivation) selectRemovalFallback(ctx context.Context, preferredProjectID *string, current func() bool) (*ActivatedProjects, error) {
	// Runtime clears the durable selection when it deletes the active owner.
	// Any selection already present here may have arrived while removal ran.
	projects, err := a.runtime.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	application, err := a.runtime.GetApplicationSession(ctx)
	if err != nil {
		return nil, err
	}
	if application.CurrentWorkspaceID != nil {
		for _, project := range projects {
			for _, workspace := range project.Workspaces {
				if workspace.ID == *application.CurrentWorkspaceID {
					session, err := a.runtime.GetWorkspaceSession(ctx, workspace.ID)
					return &ActivatedProjects{Projects: projects, Application: application, Session: session}, err
				}
			}
		}
	}
	var fallback *c.Workspace
	for _, project := range projects {
		if preferredProjectID == nil || project.Project.ID != *preferredProjectID {
			continue
		}
		for _, workspace := range project.Workspaces {
			if workspace.Availability != "available" {
				continue
			}
			if fallback == nil || workspace.IsMainWorktree {
				value := workspace
				fallback = &value
			}
			if workspace.IsMainWorktree {
				break
			}
		}
	}
	if fallback == nil {
		for _, project := range projects {
			for _, workspace := range project.Workspaces {
				if workspace.Availability == "available" {
					value := workspace
					fallback = &value
					break
				}
			}
			if fallback != nil {
				break
			}
		}
	}
	if fallback != nil {
		return a.activateWhileCurrent(ctx, projects, *fallback, current)
	}
	next := *application
	next.CurrentProjectID = nil
	next.CurrentWorkspaceID = nil
	next.CurrentView = "standalone-chat"
	next.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if !current() {
		return nil, nil
	}
	persisted, err := a.runtime.UpdateApplicationSession(ctx, &next)
	if err != nil {
		return nil, err
	}
	return &ActivatedProjects{Projects: projects, Application: persisted}, nil
}

// ActivateProject selects the persisted main Workspace after clone or creation.
// Reading the authoritative list keeps registration and navigation ownership separate.
func (a *ProjectActivation) ActivateProject(ctx context.Context, id string) (*ActivatedProjects, error) {
	return a.ActivateProjectWhileCurrent(ctx, id, func() bool { return true })
}

// ActivateProjectWhileCurrent applies the same selection guard as Workspace navigation.
func (a *ProjectActivation) ActivateProjectWhileCurrent(ctx context.Context, id string, current func() bool) (*ActivatedProjects, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !current() {
		return nil, nil
	}
	projects, err := a.runtime.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range projects {
		if p.Project.ID != id {
			continue
		}
		var selected *c.Workspace
		for i := range p.Workspaces {
			w := &p.Workspaces[i]
			if selected == nil || w.IsMainWorktree {
				selected = w
			}
			if w.IsMainWorktree {
				break
			}
		}
		if selected != nil {
			return a.activateWhileCurrent(ctx, projects, *selected, current)
		}
	}
	return nil, fmt.Errorf("added project has no workspace")
}
