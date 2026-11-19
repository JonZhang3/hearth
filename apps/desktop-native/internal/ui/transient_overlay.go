package ui

import n "github.com/egoist/mygo/ui"

type transientOverlayState struct {
	active, blocked    bool
	modalPresent       bool
	pointerX, pointerY float32
	pointerInside      bool
	observer           func(n.InputEvent)
}

// TransientOverlayProvider scopes hints to the presenting window. Restoring
// native window focus alone must not reopen a tooltip or hover card.
func (t *Theme) TransientOverlayProvider(ctx *n.Context, content func()) n.Element {
	root := n.Column(ctx).Fill()
	state := n.Local(root, "window-interaction", func() transientOverlayState {
		return transientOverlayState{active: ctx.WindowActive()}
	})
	active := ctx.WindowActive()
	if state.active && !active {
		state.blocked = true
	}
	if active && state.blocked {
		// MyGo may skip move observers on passive controls. Track the
		// window pointer until the first real movement after activation.
		x, y, inside := root.PointerPosition()
		if state.active && inside && (!state.pointerInside || x != state.pointerX || y != state.pointerY) {
			state.blocked = false
		}
		state.pointerX, state.pointerY, state.pointerInside = x, y, inside
	}
	state.active = active
	state.observer = t.InputObserver
	previous := t.transient
	t.transient = state
	defer func() { t.transient = previous }()
	t.observeTransientInput(root)
	state.modalPresent = false
	root.Children(content)
	t.modalPresent = state.modalPresent
	return root
}

// Modal applies MyGo's input boundary and exposes it to platform menu callbacks.
func (t *Theme) Modal(element n.Element) n.Element {
	if t.transient != nil {
		t.transient.modalPresent = true
	}
	return element.Modal()
}

// ModalPresent reports whether the most recent window frame presented a modal.
func (t *Theme) ModalPresent() bool { return t.modalPresent }

// Native portals are not descendants of their declaring root, so shared portal
// surfaces register the same capture observer without taking any input ownership.
func (t *Theme) observeTransientInput(element n.Element) {
	state := t.transient
	if state == nil {
		return
	}
	element.ObserveInput(func(event n.InputEvent) {
		if state.observer != nil {
			state.observer(event)
		}
		if state.active && (event.Kind == n.InputKeyDown || event.Kind == n.InputPointerDown || event.Kind == n.InputPointerMove) {
			state.blocked = false
		}
	})
}

func (t *Theme) transientBlocked(ctx *n.Context) bool {
	return !ctx.WindowActive() || t.transient != nil && t.transient.blocked
}
