package main

import (
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

// Composer replacements need extra clearance from the bottom of the Chat pane.
const chatComposerReplacementMargin = 10

type chatComposerSurfaceState struct {
	activity    *c.ChatActivity
	count       int
	initialized bool
	exiting     bool
	focus       bool
	started     time.Time
	from        float32
}

func sameComposerSurface(a, b *c.ChatActivity) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.ID == b.ID && a.RequestID == b.RequestID && a.Kind == b.Kind
}

func (s *chatComposerSurfaceState) pose(now time.Time) float32 {
	if s.started.IsZero() {
		return 1
	}
	if s.exiting {
		progress := min(1, float32(now.Sub(s.started))/float32(150*time.Millisecond))
		return s.from * (1 - n.CubicBezier(.7, 0, .84, 0)(progress))
	}
	progress := min(1, float32(now.Sub(s.started))/float32(200*time.Millisecond))
	return s.from + (1-s.from)*n.CubicBezier(.16, 1, .3, 1)(progress)
}

func (d *desktop) chatComposerSurface(ctx *n.Context, view *chatView, active bool) {
	root := n.Column(ctx).Key("composer-transition").FillWidth().MinWidth(0)
	state := n.Local(root, "surface", func() chatComposerSurfaceState { return chatComposerSurfaceState{} })
	activity, count := pendingChatInteraction(view)
	if request, plan := activeChatPlan(view); activity == nil && plan != nil {
		activity = &c.ChatActivity{ID: plan.ID, RequestID: request.ID, Kind: "plan-decision", Detail: plan.Content}
	}
	reduce, now := ctx.Preferences().ReduceMotion, ctx.Now()
	if !state.initialized {
		state.initialized = true
		state.activity, state.count, state.focus = activity, count, active && !ctx.FocusTakesText()
	} else {
		same := sameComposerSurface(state.activity, activity)
		switch {
		case reduce:
			state.focus = state.focus || !same || state.exiting
			state.activity, state.count, state.exiting = activity, count, false
			state.started = time.Time{}
		case state.exiting && same:
			// Reverse a withdrawn exit from its current pose.
			state.from = state.pose(now)
			state.exiting, state.focus, state.started = false, true, now
			state.activity, state.count = activity, count
		case state.exiting && now.Sub(state.started) >= 150*time.Millisecond:
			state.activity, state.count = activity, count
			state.exiting, state.focus, state.started, state.from = false, true, now, 0
		case !state.exiting && !same:
			state.from = state.pose(now)
			state.exiting, state.focus, state.started = true, false, now
		case !state.exiting:
			state.activity, state.count = activity, count
		}
	}

	opacity := state.pose(now)
	entering := !state.exiting && !state.started.IsZero() && now.Sub(state.started) < 200*time.Millisecond
	if state.exiting || entering {
		ctx.AnimationFrame()
		deadline := 200 * time.Millisecond
		if state.exiting {
			deadline = 150 * time.Millisecond
		}
		// Ask for the boundary frame as well as intermediate display frames.
		// A covered window may pause the display link during a surface change.
		ctx.After(max(time.Millisecond, deadline-now.Sub(state.started)))
	}
	if !state.exiting && !entering {
		state.started = time.Time{}
	}
	focus := false
	if !state.exiting && !entering && state.focus {
		// A different active tab or a control focused during entry owns the keyboard.
		focus = active && !root.FocusWithin() && !ctx.FocusTakesText()
		state.focus = false
	}
	interactive := active && !state.exiting
	shown, shownCount := state.activity, state.count
	key := "draft"
	if shown != nil {
		key = "request:" + shown.ID + ":" + shown.RequestID
	}
	root.Children(func() {
		surface := n.Column(ctx.Key(key)).FillWidth().MinWidth(0).
			Opacity(opacity).Translate(0, 12*(1-opacity)).
			IgnoreInput(!interactive).AccessHidden(!interactive)
		if shown != nil {
			surface.Margin(0, 0, chatComposerReplacementMargin, 0)
		}
		surface.Children(func() {
			if shown != nil && shown.Kind == "plan-decision" {
				d.chatPlanDecision(ctx, view, shown, interactive, focus)
			} else if shown != nil {
				d.chatInteraction(ctx, view, shown, shownCount, interactive, focus)
			} else {
				d.chatDockedTasks(ctx, view)
				d.chatQueue(ctx, view, interactive)
				d.chatComposer(ctx, view, interactive, focus)
			}
		})
	})
}
