package app

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"time"
)

type WorkspaceRestoreAPI interface {
	GetWorkspaceSession(context.Context, string) (*c.WorkspaceSession, error)
	UpdateWorkspaceSession(context.Context, *c.WorkspaceSession) (*c.WorkspaceSession, error)
}

// WorkspaceRestorer ports initializeWorkspace's restore closure. Invoke Restore
// and state-changing UI actions on the same dispatcher. Blocking Provider/RPC
// work runs off that thread; every completion returns to it before deciding the
// next action. The outer initializer still owns SSH paint deferral and errors.
type WorkspaceRestorer struct {
	state     *ProjectListState
	api       WorkspaceRestoreAPI
	dispatch  func(func())
	providers func(context.Context, c.Workspace) error
	hydrate   func(*c.WorkspaceSession)
	changed   func()
	now       func() time.Time
}

func NewWorkspaceRestorer(state *ProjectListState, api WorkspaceRestoreAPI, dispatch func(func()), providers func(context.Context, c.Workspace) error, hydrate func(*c.WorkspaceSession), changed func()) *WorkspaceRestorer {
	if state == nil || api == nil || dispatch == nil || providers == nil || hydrate == nil || changed == nil {
		panic("workspace restoration requires original state, API and effect owners")
	}
	return &WorkspaceRestorer{state: state, api: api, dispatch: dispatch, providers: providers, hydrate: hydrate, changed: changed, now: time.Now}
}

// Restore uses the initializer's captured generation and selected ID. A missing
// Workspace skips Provider discovery, as the original does, but still reads the
// selected session. done reports completion to the outer initializer exactly once.
func (r *WorkspaceRestorer) Restore(ctx context.Context, workspace *c.Workspace, workspaceID string, generation uint64, done func(bool, error)) {
	if done == nil {
		panic("workspace restore completion is required")
	}
	if !r.state.IsWorkspaceGeneration(generation) {
		done(false, nil)
		return
	}
	if workspace == nil {
		r.read(ctx, workspaceID, generation, done)
		return
	}
	raw, err := json.Marshal(workspace)
	if err != nil {
		done(false, err)
		return
	}
	owned, err := c.ParseWorkspace(raw)
	if err != nil {
		done(false, err)
		return
	}
	go func() {
		err := r.providers(ctx, *owned)
		r.dispatch(func() {
			if err != nil {
				done(false, err)
				return
			}
			r.read(ctx, workspaceID, generation, done)
		})
	}()
}
func (r *WorkspaceRestorer) read(ctx context.Context, id string, generation uint64, done func(bool, error)) {
	if !r.state.IsWorkspaceGeneration(generation) {
		done(false, nil)
		return
	}
	go func() {
		persisted, err := r.api.GetWorkspaceSession(ctx, id)
		r.dispatch(func() {
			if err != nil {
				done(false, err)
				return
			}
			if !r.state.IsWorkspaceGeneration(generation) {
				done(false, nil)
				return
			}
			// API implementations must honor the complete session contract. Validate the
			// boundary even for in-process adapters, before inspecting reconstructables.
			raw, err := json.Marshal(persisted)
			if err != nil {
				done(false, err)
				return
			}
			persisted, err = c.ParseWorkspaceSession(raw)
			if err != nil {
				done(false, err)
				return
			}
			prepared := PrepareWorkspaceForWindowOpen(persisted, r.now().UTC().Format("2006-01-02T15:04:05.000Z"))
			if prepared == persisted {
				r.accept(generation, persisted, done)
				return
			}
			go func() {
				session, err := r.api.UpdateWorkspaceSession(ctx, prepared)
				r.dispatch(func() {
					if err != nil {
						done(false, err)
						return
					}
					r.accept(generation, session, done)
				})
			}()
		})
	}()
}
func (r *WorkspaceRestorer) accept(generation uint64, session *c.WorkspaceSession, done func(bool, error)) {
	if !r.state.IsWorkspaceGeneration(generation) {
		done(false, nil)
		return
	}
	accepted, err := r.state.CommitWorkspaceRestore(generation, session)
	if err != nil || !accepted {
		done(false, err)
		return
	}
	r.changed()
	r.hydrate(session)
	done(true, nil)
}
