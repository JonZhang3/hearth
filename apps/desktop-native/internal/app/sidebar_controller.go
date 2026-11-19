package app

import (
	"context"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// SidebarPreferencesAPI mirrors the original preload surface. Its context belongs
// to the application Runtime, not the mounted Sidebar: unmount must not cancel a
// persistence operation that was already accepted.
type SidebarPreferencesAPI interface {
	GetSidebarState(context.Context) (*c.SidebarState, error)
	PinSidebarItem(context.Context, c.SidebarPinInput) (*c.SidebarState, error)
	MoveSidebarItem(context.Context, c.SidebarMoveInput) (*c.SidebarState, error)
	OnSidebarChanged(func()) func()
	OnRuntimeRestart(func()) func()
}

// SidebarPreferencesController executes the original provider's async flow.
// Public methods and callbacks run on one UI dispatcher. Dispatch must enqueue
// work onto that owner; API operations run off the UI thread. Changed requests a
// render, while reportError receives the original translation key.
type SidebarPreferencesController struct {
	state       *SidebarPreferencesState
	api         SidebarPreferencesAPI
	ctx         context.Context
	dispatch    func(func())
	changed     func()
	reportError func(string)
	mounted     bool
	lifetime    uint64
	unsubscribe []func()
}

func NewSidebarPreferencesController(ctx context.Context, api SidebarPreferencesAPI, dispatch func(func()), changed func(), reportError func(string)) *SidebarPreferencesController {
	if ctx == nil || api == nil || dispatch == nil || changed == nil || reportError == nil {
		panic("sidebar controller requires Runtime, dispatcher and effect owners")
	}
	return &SidebarPreferencesController{state: NewSidebarPreferencesState(), ctx: ctx, api: api, dispatch: dispatch, changed: changed, reportError: reportError}
}

func (p *SidebarPreferencesController) Snapshot() SidebarPreferencesSnapshot {
	return p.state.Snapshot()
}

// Mount includes both original effects: initial subscription load and the initial
// projects-dependent refresh. Reattachment must invalidate queued old events too.
func (p *SidebarPreferencesController) Mount() {
	if p.mounted {
		return
	}
	p.mounted = true
	p.lifetime++
	lifetime := p.lifetime
	p.read(p.state.Mount(), nil)
	refresh := func() {
		p.dispatch(func() {
			if p.mounted && p.lifetime == lifetime {
				p.ProjectsChanged()
			}
		})
	}
	p.unsubscribe = []func(){p.api.OnSidebarChanged(refresh), p.api.OnRuntimeRestart(refresh)}
	p.ProjectsChanged()
}

func (p *SidebarPreferencesController) Unmount() {
	if !p.mounted {
		return
	}
	p.mounted = false
	p.lifetime++
	p.state.Unmount()
	for _, unsubscribe := range p.unsubscribe {
		unsubscribe()
	}
	p.unsubscribe = nil
}

func (p *SidebarPreferencesController) ProjectsChanged() {
	if p.mounted {
		p.read(p.state.BeginRefresh(), nil)
	}
}

func (p *SidebarPreferencesController) effect(effect SidebarPreferenceEffect) {
	if effect.Changed {
		p.changed()
	}
	if effect.ErrorKey != "" {
		p.reportError(effect.ErrorKey)
	}
}

func (p *SidebarPreferencesController) read(ticket uint64, done func()) {
	go func() {
		value, err := p.api.GetSidebarState(p.ctx)
		p.dispatch(func() {
			p.effect(p.state.CompleteRefresh(ticket, value, err))
			if done != nil {
				done()
			}
		})
	}()
}

// Pin toggles the accepted snapshot, not an optimistic or stale local row value.
func (p *SidebarPreferencesController) Pin(target c.SidebarTarget) {
	pinned := false
	for _, pin := range p.state.Snapshot().State.Pins {
		if pin.Target == target {
			pinned = true
			break
		}
	}
	p.mutate(func() (*c.SidebarState, error) {
		return p.api.PinSidebarItem(p.ctx, c.SidebarPinInput{Target: target, Pinned: !pinned})
	})
}

func (p *SidebarPreferencesController) Move(input c.SidebarMoveInput) {
	// The row may be recycled while the asynchronous operation is pending.
	if input.Before != nil {
		before := *input.Before
		input.Before = &before
	}
	p.mutate(func() (*c.SidebarState, error) { return p.api.MoveSidebarItem(p.ctx, input) })
}

func (p *SidebarPreferencesController) mutate(operation func() (*c.SidebarState, error)) {
	if !p.mounted {
		return
	}
	id, accepted := p.state.BeginMutation()
	if !accepted {
		return
	}
	p.changed()
	go func() {
		value, err := operation()
		p.dispatch(func() {
			effect := p.state.ResolveMutation(id, value, err)
			p.effect(effect)
			finish := func() {
				p.state.FinishMutation(id)
				if p.mounted {
					p.changed()
				}
			}
			if effect.Refresh != 0 {
				p.read(effect.Refresh, finish)
			} else {
				finish()
			}
		})
	}()
}
