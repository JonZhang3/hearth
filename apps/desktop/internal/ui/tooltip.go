package ui

import (
	"time"

	n "github.com/egoist/mygo/ui"
)

// TooltipOptions controls placement and the extra gap between the tooltip and its trigger.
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
		Text: text, Font: t.UIMonospaceFont, Size: t.UIFontSize, Weight: 400,
		Background: t.Tokens.Color("muted"), Radius: t.UIFontSize * .32,
		PaddingX: t.UIFontSize * .30, PaddingY: t.UIFontSize * .06,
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
	side, edge := n.AnchorTop, n.AnchorBottom
	switch options.Side {
	case n.AnchorBottom:
		side, edge = n.AnchorBottom, n.AnchorTop
	case n.AnchorLeft:
		side, edge = n.AnchorLeft, n.AnchorRight
	case n.AnchorRight:
		side, edge = n.AnchorRight, n.AnchorLeft
	}
	gap := PopupTriggerGap + max(0, options.SideOffset)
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
	paint := func(tip n.Element) {
		tip.Column().AttachTo(anchor, side, edge).AttachedOrigin()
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
			body := n.Box(ctx).MaxWidth(maxWidth).Padding(5, 11).Radius(RadiusLG).
				Background(t.Tokens.Color("popover")).TextColor(t.Tokens.Color("popover-foreground")).
				Border(1, t.Tokens.Color("edge-strong")).FontSize(t.CaptionFontSize()).FixedLineHeight(t.UIFontSize + 2)
			t.Tokens.Elevate(body, "floating")
			body.Children(content)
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
