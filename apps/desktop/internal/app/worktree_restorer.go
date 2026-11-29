package app

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"time"
)

type WorktreeRestoreAPI interface {
	GetWorktreeSession(context.Context, string) (*c.WorktreeSession, error)
	UpdateWorktreeSession(context.Context, *c.WorktreeSession) (*c.WorktreeSession, error)
}

// WorktreeRestorer ports initializeWorktree's restore closure. Invoke Restore
// and state-changing UI actions on the same dispatcher. Blocking Provider/RPC
// work runs off that thread; every completion returns to it before deciding the
// next action. The outer initializer still owns SSH paint deferral and errors.
type WorktreeRestorer struct {
	state     *ProjectListState
	api       WorktreeRestoreAPI
	dispatch  func(func())
	providers func(context.Context, c.Worktree) error
	hydrate   func(*c.WorktreeSession)
	changed   func()
	now       func() time.Time
}

func NewWorktreeRestorer(state *ProjectListState, api WorktreeRestoreAPI, dispatch func(func()), providers func(context.Context, c.Worktree) error, hydrate func(*c.WorktreeSession), changed func()) *WorktreeRestorer {
	if state == nil || api == nil || dispatch == nil || providers == nil || hydrate == nil || changed == nil {
		panic("worktree restoration requires original state, API and effect owners")
	}
	return &WorktreeRestorer{state: state, api: api, dispatch: dispatch, providers: providers, hydrate: hydrate, changed: changed, now: time.Now}
}

// Restore uses the initializer's captured generation and selected ID. A missing
// Worktree skips Provider discovery, as the original does, but still reads the
// selected session. done reports completion to the outer initializer exactly once.
func (r *WorktreeRestorer) Restore(ctx context.Context, worktree *c.Worktree, worktreeID string, generation uint64, done func(bool, error)) {
	if done == nil {
		panic("worktree restore completion is required")
	}
	if !r.state.IsWorktreeGeneration(generation) {
		done(false, nil)
		return
	}
	if worktree == nil {
		r.read(ctx, worktreeID, generation, done)
		return
	}
	raw, err := json.Marshal(worktree)
	if err != nil {
		done(false, err)
		return
	}
	owned, err := c.ParseWorktree(raw)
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
			r.read(ctx, worktreeID, generation, done)
		})
	}()
}
func (r *WorktreeRestorer) read(ctx context.Context, id string, generation uint64, done func(bool, error)) {
	if !r.state.IsWorktreeGeneration(generation) {
		done(false, nil)
		return
	}
	go func() {
		persisted, err := r.api.GetWorktreeSession(ctx, id)
		r.dispatch(func() {
			if err != nil {
				done(false, err)
				return
			}
			if !r.state.IsWorktreeGeneration(generation) {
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
			persisted, err = c.ParseWorktreeSession(raw)
			if err != nil {
				done(false, err)
				return
			}
			prepared := PrepareWorktreeForWindowOpen(persisted, r.now().UTC().Format("2006-01-02T15:04:05.000Z"))
			if prepared == persisted {
				r.accept(generation, persisted, done)
				return
			}
			go func() {
				session, err := r.api.UpdateWorktreeSession(ctx, prepared)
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
func (r *WorktreeRestorer) accept(generation uint64, session *c.WorktreeSession, done func(bool, error)) {
	if !r.state.IsWorktreeGeneration(generation) {
		done(false, nil)
		return
	}
	accepted, err := r.state.CommitWorktreeRestore(generation, session)
	if err != nil || !accepted {
		done(false, err)
		return
	}
	r.changed()
	r.hydrate(session)
	done(true, nil)
}
