package ui

import (
	"time"

	n "github.com/egoist/mygo/ui"
)

// TooltipOptions controls placement and the extra gap between the arrow and its trigger.
// Side is one of AnchorTop, AnchorBottom, AnchorLeft or AnchorRight. It defaults to top.
type TooltipOptions struct {
	Side       n.Anchor
	SideOffset float32
	HoverDelay time.Duration
	MaxWidth   float32
	// Hidden keeps the tooltip closed, as when its label would only repeat
	// visible text. Keep calling the tooltip so an open one still exits.
	Hidden bool
}

type tooltipState struct {
	DialogState
	focused, hovered, focusAllowed bool
	hoverSince                     time.Time
}

// TooltipIfTruncated shows text on anchor only while measured, the
// SingleLine or MaxLines element displaying it, was cut short in the last
// frame: a tooltip must add information, never repeat a visible label.
func (t *Theme) TooltipIfTruncated(ctx *n.Context, anchor, measured n.Element, text string) {
	t.TooltipWithOptions(ctx, anchor, text, TooltipOptions{Hidden: !measured.Truncated()})
}

// InlineCodeSpan styles a run of code inside prose, as chat Markdown and
// catalog messages with `command` text show it.
func (t *Theme) InlineCodeSpan(text string) n.Span {
	return n.Span{
		Text: text, Font: t.UIMonospaceFont, Size: t.UIFontSize, Weight: 500,
		Background: t.Tokens.Color("muted"), Radius: t.UIFontSize * .375,
		PaddingX: t.UIFontSize * .375, PaddingY: t.UIFontSize * .125,
	}
}

// Tooltip describes an existing control without adding a second input owner.
// Continue calling it while the anchor is mounted so its exit can finish.
func (t *Theme) Tooltip(ctx *n.Context, anchor n.Element, label string) n.Element {
	return t.TooltipWithOptions(ctx, anchor, label, TooltipOptions{})
}

// TooltipWithOptions uses the same shared surface with a preferred side and offset.
func (t *Theme) TooltipWithOptions(ctx *n.Context, anchor n.Element, label string, options TooltipOptions) n.Element {
	return t.TooltipContent(ctx, anchor, label, options, func() { n.Text(ctx, label) })
}

// TooltipContent shows structured content using the shared tooltip surface.
// Description is the accessible text equivalent of the visual content.
func (t *Theme) TooltipContent(ctx *n.Context, anchor n.Element, description string, options TooltipOptions, content func()) n.Element {
	if description == "" {
		return anchor
	}
	// A tooltip adds information; one repeating a label the control fully
	// shows stays closed (ShowsLabel), but keeps its state so it can exit.
	hidden := options.Hidden
	if v := n.Local(anchor, "visible-label", func() visibleLabel { return visibleLabel{} }); v.text == description && !v.element.Truncated() {
		hidden = true
	}
	const arrowSpace, radius = float32(6), RadiusLG
	side, edge := n.AnchorTop, n.AnchorBottom
	switch options.Side {
	case n.AnchorBottom:
		side, edge = n.AnchorBottom, n.AnchorTop
	case n.AnchorLeft:
		side, edge = n.AnchorLeft, n.AnchorRight
	case n.AnchorRight:
		side, edge = n.AnchorRight, n.AnchorLeft
	}
	horizontal := side == n.AnchorLeft || side == n.AnchorRight
	gap := 4 + max(0, options.SideOffset)
	if !hidden {
		anchor.Description(description)
	}
	maxWidth := options.MaxWidth
	if maxWidth <= 0 {
		maxWidth = 320
	}
	state := n.Local(anchor, "product-tooltip", func() tooltipState { return tooltipState{} })
	blocked := hidden || t.transientBlocked(ctx)
	focused := anchor.FocusVisible()
	hovered := ctx.Preferences().Hover() && anchor.Hovered()
	if blocked || !hovered {
		state.hoverSince = time.Time{}
	} else if state.hoverSince.IsZero() {
		state.hoverSince = ctx.Now()
	}
	hoverReady := hovered
	if options.HoverDelay > 0 && hovered && !blocked {
		if wait := options.HoverDelay - ctx.Now().Sub(state.hoverSince); wait > 0 {
			hoverReady = false
			ctx.After(wait)
		}
	}
	// Once the pointer takes over, MyGo can fall back to the old keyboard
	// focus on pointer exit. Only a fresh keyboard focus may open that tip.
	if blocked || !focused || (state.hovered && !hovered) {
		state.focusAllowed = false
	} else if !state.focused {
		state.focusAllowed = true
	}
	state.focused, state.hovered = focused, hovered
	shown := false
	fill := t.Tokens.Color("foreground")
	paint := func(tip n.Element) {
		tip.Column().AttachTo(anchor, side, edge).AttachedOrigin()
		// Reserve room for the arrow inside the animated layer on either resolved side.
		if horizontal {
			tip.PaddingX(arrowSpace)
		} else {
			tip.PaddingY(arrowSpace)
		}
		switch side {
		case n.AnchorBottom:
			tip.Margin(gap, 0, 0, 0)
		case n.AnchorLeft:
			tip.Margin(0, gap, 0, 0)
		case n.AnchorRight:
			tip.Margin(0, 0, 0, gap)
		default:
			tip.Margin(0, 0, gap, 0)
		}
		p := state.progress
		tip.Opacity(p).Scale(.95+.05*p, .95+.05*p)
		tip.Children(func() {
			body := n.Box(ctx).MaxWidth(maxWidth).Padding(6, 12).Radius(radius).
				Background(fill).TextColor(t.Tokens.Color("background")).FontSize(t.CaptionFontSize()).FixedLineHeight(t.UIFontSize + 2)
			t.Tokens.Elevate(body, "raised")
			body.Children(content)
		})
		tip.DrawOver(func(p *n.Painter, box n.Rect) {
			_, edge := tip.AttachedAnchors()
			target, layout := anchor.Bounds(), tip.LayoutBounds()
			cross, length := target.X+target.W/2-layout.X, box.W
			if horizontal {
				cross, length = target.Y+target.H/2-layout.Y, box.H
			}
			// Sliding the body into the window must not pull the arrow away
			// from the target or into the body's rounded corners.
			inset := min(radius+6, length/2)
			cross = max(inset, min(cross, length-inset))
			point := func(along, outward float32) (float32, float32) {
				switch edge {
				case n.AnchorTop:
					return box.X + cross + along, box.Y + arrowSpace - outward
				case n.AnchorLeft:
					return box.X + arrowSpace - outward, box.Y + cross + along
				case n.AnchorRight:
					return box.X + box.W - arrowSpace + outward, box.Y + cross + along
				default:
					return box.X + cross + along, box.Y + box.H - arrowSpace + outward
				}
			}
			path := new(n.Path).MoveTo(point(-6, -1)).LineTo(point(-1.5, 4.5))
			cx, cy := point(0, arrowSpace)
			x, y := point(1.5, 4.5)
			path.QuadTo(cx, cy, x, y).LineTo(point(6, -1)).Close()
			p.FillPath(path, fill)
		})
	}
	n.TooltipBase(ctx, anchor, func(tip n.Element) {
		if blocked || (!hoverReady && !state.focusAllowed) {
			tip.Hidden(true)
			return
		}
		shown = true
		state.updateDuration(ctx, true, true, 150*time.Millisecond)
		paint(tip)
	})
	if !shown {
		if state.target {
			state.focusAllowed = false
		}
		if state.updateDuration(ctx, false, ctx.WindowActive(), 150*time.Millisecond) {
			n.Overlay(ctx, func() {
				paint(n.Box(ctx).IgnoreInput(true).AccessHidden(true))
			})
		}
	}
	return anchor
}
