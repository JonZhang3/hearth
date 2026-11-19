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
	a.mu.Lock()
	defer a.mu.Unlock()
	added, err := a.runtime.AddProject(ctx, input)
	if err != nil {
		return nil, nil, err
	}
	if added.Status != "added" {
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
	result, err := a.activate(ctx, projects, *selected)
	return added, result, err
}
func (a *ProjectActivation) Select(ctx context.Context, id string) (*ActivatedProjects, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	projects, err := a.runtime.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range projects {
		for _, w := range p.Workspaces {
			if w.ID == id {
				return a.activate(ctx, projects, w)
			}
		}
	}
	return nil, fmt.Errorf("workspace is no longer available")
}
func (a *ProjectActivation) activate(ctx context.Context, projects []c.ProjectWithWorkspaces, w c.Workspace) (*ActivatedProjects, error) {
	session, err := a.runtime.GetWorkspaceSession(ctx, w.ID)
	if err != nil {
		return nil, err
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
	return a.selectRemovalFallback(ctx, before.CurrentProjectID)
}

// AfterWorkspaceRemoval keeps unrelated navigation and otherwise selects the
// nearest available Workspace before falling back to standalone Chat.
func (a *ProjectActivation) AfterWorkspaceRemoval(ctx context.Context, removedWorkspaceID string, before c.ApplicationSession) (*ActivatedProjects, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if before.CurrentWorkspaceID == nil || *before.CurrentWorkspaceID != removedWorkspaceID {
		return a.load(ctx)
	}
	return a.selectRemovalFallback(ctx, before.CurrentProjectID)
}

func (a *ProjectActivation) selectRemovalFallback(ctx context.Context, preferredProjectID *string) (*ActivatedProjects, error) {
	projects, err := a.runtime.ListProjects(ctx)
	if err != nil {
		return nil, err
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
		return a.activate(ctx, projects, *fallback)
	}
	application, err := a.runtime.GetApplicationSession(ctx)
	if err != nil {
		return nil, err
	}
	next := *application
	next.CurrentProjectID = nil
	next.CurrentWorkspaceID = nil
	next.CurrentView = "standalone-chat"
	next.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	persisted, err := a.runtime.UpdateApplicationSession(ctx, &next)
	if err != nil {
		return nil, err
	}
	return &ActivatedProjects{Projects: projects, Application: persisted}, nil
}

// ActivateProject selects the persisted main Workspace after clone or creation.
// Reading the authoritative list keeps registration and navigation ownership separate.
func (a *ProjectActivation) ActivateProject(ctx context.Context, id string) (*ActivatedProjects, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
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
			return a.activate(ctx, projects, *selected)
		}
	}
	return nil, fmt.Errorf("added project has no workspace")
}
