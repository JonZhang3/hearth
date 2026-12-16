package ui

import (
	"time"

	n "github.com/egoist/mygo/ui"
)

// HoverCardState retains timers and the outgoing panel without taking modal focus.
type HoverCardState struct {
	motion            popupMotion
	open, panelInside bool
	dismissed         bool
	enter, leave      time.Time
}

type HoverCardOptions struct {
	Label                     string
	OpenDelay, CloseDelay     time.Duration
	Width, SideOffset, Radius float32
	Side                      SheetSide
	AlignStart                bool
	KeepAnchorFocus           bool // Keeps a keyboard preview open while its trigger has visible focus.
	KeepOpen                  bool // Treats a controlled preview's active gesture as pointer presence.
	Suppressed                bool // Closes the card while a competing row overlay is open.
	OnOpenChange              func(bool)
}

// HoverCard opens on pointer hover. Once open, it can keep focus or a text
// selection inside its content.
func (t *Theme) HoverCard(ctx *n.Context, state *HoverCardState, anchor n.Element, controlled *bool, o HoverCardOptions, content func(n.Element)) {
	open := &state.open
	if controlled != nil {
		open = controlled
	}
	change := func(value bool) {
		if *open == value {
			return
		}
		*open = value
		if o.OnOpenChange != nil {
			o.OnOpenChange(value)
		}
		ctx.AnimationFrame()
	}
	openDelay, closeDelay := o.OpenDelay, o.CloseDelay
	if openDelay == 0 {
		openDelay = 700 * time.Millisecond
	}
	if closeDelay == 0 {
		closeDelay = 300 * time.Millisecond
	}
	hovered := ctx.Preferences().Hover() && anchor.Hovered()
	inside := hovered || o.KeepAnchorFocus && anchor.FocusVisible() || (*open && (state.panelInside || o.KeepOpen))
	if !inside {
		state.dismissed = false
	}
	if o.Suppressed || t.transientBlocked(ctx) {
		state.enter, state.leave = time.Time{}, time.Time{}
		state.dismissed = hovered
		change(false)
	} else if inside && !state.dismissed {
		state.leave = time.Time{}
		if state.enter.IsZero() {
			state.enter = ctx.Now()
		}
		if ctx.Now().Sub(state.enter) >= openDelay {
			change(true)
		} else if !*open {
			ctx.After(state.enter.Add(openDelay).Sub(ctx.Now()))
		}
	} else {
		state.enter = time.Time{}
		if state.leave.IsZero() {
			state.leave = ctx.Now()
		}
		if ctx.Now().Sub(state.leave) >= closeDelay {
			change(false)
		} else if *open {
			ctx.After(state.leave.Add(closeDelay).Sub(ctx.Now()))
		}
	}
	motion := &state.motion
	if *open && !motion.present {
		motion.start(ctx, false)
	}
	if !*open && !motion.measured {
		motion.present = false
	}
	t.advancePopupMotion(ctx, motion, *open)
	if !motion.present {
		state.panelInside = false
		return
	}
	n.Overlay(ctx, func() {
		shadow := n.Box(ctx.Key(&motion.collapsed)).Absolute().Size(0, 0).IgnoreInput(true).AccessHidden(true)
		panel := t.HoverCardContent(ctx, anchor, o).Key(state).IgnoreInput(!*open).AccessHidden(!*open)
		t.observeTransientInput(panel)
		panel.Children(func() { content(panel) })
		if *open {
			trigger := anchor.Bounds()
			motion.measure(ctx, panel.Bounds(), trigger.X+trigger.W/2, trigger.Y+trigger.H/2)
		}
		t.paintPopupMotion(ctx, panel, shadow, motion, o.radius(), "floating")
		panelInside := *open && (ctx.Preferences().Hover() && panel.Hovered() || panel.FocusWithin() || panel.Pressed())
		if panelInside != state.panelInside {
			state.panelInside = panelInside
			// The trigger reads the portal's pointer and focus state on the next frame.
			ctx.AnimationFrame()
		}
		if *open && panel.OverlayShortcut(0, n.KeyEscape) {
			state.dismissed = true
			change(false)
		}
	})
}

func (o HoverCardOptions) radius() float32 {
	if o.Radius > 0 {
		return o.Radius
	}
	return RadiusXL
}

// HoverCardContent creates the nonmodal portal surface and collision attachment.
func (t *Theme) HoverCardContent(ctx *n.Context, anchor n.Element, o HoverCardOptions) n.Element {
	width, offset := o.Width, o.SideOffset
	if width == 0 {
		width = 256
	}
	if offset == 0 {
		offset = 4
	}
	panel := n.Column(ctx).Absolute().Width(width).Padding(10).Radius(o.radius()).Background(t.Tokens.Color("popover")).TextColor(t.Tokens.Color("popover-foreground")).FontSize(t.UIFontSize).Border(1, t.Tokens.Color("edge-strong")).Role(n.RoleGroup).Label(o.Label)
	switch o.Side {
	case SheetLeft:
		panel.AttachTo(anchor, n.AnchorLeft, n.AnchorRight).MarginEnd(offset)
	case SheetRight:
		at, self := n.AnchorRight, n.AnchorLeft
		if o.AlignStart {
			at, self = n.AnchorTopRight, n.AnchorTopLeft
		}
		panel.AttachTo(anchor, at, self).MarginStart(offset)
	case SheetTop:
		at, self := n.AnchorTop, n.AnchorBottom
		if o.AlignStart {
			at, self = n.AnchorTopLeft, n.AnchorBottomLeft
		}
		panel.AttachTo(anchor, at, self).Margin(0, 0, offset, 0)
	default:
		panel.AttachTo(anchor, n.AnchorBottom, n.AnchorTop).Margin(offset, 0, 0, 0)
	}
	return panel
}
