package ui

import (
	n "github.com/egoist/mygo/ui"
	"time"
)

// AgentDisclosureState retains the subtree and its measured natural height across reversals.
type AgentDisclosureState struct {
	measured    float32
	initialized bool
	naturalOpen bool
	opened      bool
}

type AgentDisclosureFrame struct{ Height, Opacity, Y float32 }

// AgentDisclosureOptions preserves caller height, transition and frame subscriptions.
// A nil OpenHeight measures the natural content height.
type AgentDisclosureOptions struct {
	OpenHeight *float32
	Transition *n.Animation
	OnUpdate   func(AgentDisclosureFrame)
	// LazyMount defers building hidden detail until first opened, then retains it across closes.
	LazyMount bool
}

// AgentDisclosure keeps height, opacity and movement on the same native frame clock.
// Closed content stays mounted for undo/state retention but loses all input and AX ownership.
func (t *Theme) AgentDisclosure(ctx *n.Context, state *AgentDisclosureState, open bool, content func()) n.Element {
	return t.AgentDisclosureWithOptions(ctx, state, open, AgentDisclosureOptions{}, content)
}

func (t *Theme) AgentDisclosureWithOptions(ctx *n.Context, state *AgentDisclosureState, open bool, o AgentDisclosureOptions, content func()) n.Element {
	root := n.Column(ctx).Key(state).FillWidth().Clip().IgnoreInput(!open).AccessHidden(!open).TransformOrigin(.5, 0)
	duration := 140 * time.Millisecond
	if open {
		duration = 220 * time.Millisecond
	}
	animation := n.Animation{Duration: duration, Ease: n.CubicBezier(.16, 1, .3, 1)}
	if o.Transition != nil {
		animation = *o.Transition
	}
	height, opacity, y := float32(0), float32(0), float32(-4)
	if open {
		height, opacity, y = state.measured, 1, 0
		if o.OpenHeight != nil {
			height = *o.OpenHeight
		}
	}
	// A remounted open panel must participate in layout before its first measurement.
	if !state.initialized {
		state.initialized = true
		state.naturalOpen = open
		root.Jump("height", height)
		root.Jump("opacity", opacity)
		root.Jump("y", y)
	}
	if !open {
		state.naturalOpen = false
	}
	frame := AgentDisclosureFrame{Opacity: root.AnimateTo("opacity", opacity, animation)}
	if state.naturalOpen && o.OpenHeight == nil {
		// Keep the next collapse seeded at the latest measured height.
		frame.Height = root.Jump("height", height)
	} else {
		frame.Height = root.AnimateTo("height", height, animation)
		root.Height(frame.Height)
		if open && height > 0 && frame.Height == height {
			state.naturalOpen = true
		}
	}
	root.Opacity(frame.Opacity)
	if !ctx.Preferences().ReduceMotion {
		frame.Y = root.AnimateTo("y", y, animation)
		root.Translate(0, frame.Y)
	}
	if o.OnUpdate != nil {
		o.OnUpdate(frame)
	}
	if open {
		state.opened = true
	}
	// A folded turn may contain hundreds of tool outputs. Only measure them
	// once the user opens it, while retaining mounted state across reversals.
	if o.LazyMount && !state.opened {
		return root
	}
	root.Children(func() {
		inner := n.Column(ctx).FillWidth().Shrink(0)
		inner.Children(content)
		if height := inner.LayoutBounds().H; height > 0 && height != state.measured {
			state.measured = height
			ctx.AnimationFrame()
		}
	})
	return root
}
