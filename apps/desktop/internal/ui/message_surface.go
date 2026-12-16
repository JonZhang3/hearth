package ui

import (
	"time"

	n "github.com/egoist/mygo/ui"
)

type MessageBubbleVariant string

const (
	BubbleSolid   MessageBubbleVariant = "solid"
	BubbleSoft    MessageBubbleVariant = "soft"
	BubbleUser    MessageBubbleVariant = "user"
	BubbleTint    MessageBubbleVariant = "tint"
	BubbleOutline MessageBubbleVariant = "outline"
	BubbleGhost   MessageBubbleVariant = "ghost"
	BubbleDanger  MessageBubbleVariant = "danger"
)

type MessageBubbleOptions struct {
	Variant   MessageBubbleVariant
	Align     MessageSide
	AnimateIn bool
	// Render preserves the caller's existing button/link input owner.
	Render      func(*n.Context) n.Element
	Interactive bool
}

func (t *Theme) MessageBubble(ctx *n.Context, scope MessageContext, align MessageSide) n.Element {
	if align == "" {
		align = scope.Side
	}
	e := n.Column(ctx).FillWidth().AlignItems(n.Start)
	if align == MessageEnd {
		e.AlignItems(n.End)
	}
	return e
}

// The padding between a message bubble and its text.
const MessageBubblePadX, MessageBubblePadY = 14, 10

// MessageBubbleText lays out e as a message bubble lays out its text.
func (t *Theme) MessageBubbleText(e n.Element) n.Element {
	return e.MinWidth(36).MaxWidthPercent(82).Padding(MessageBubblePadY, MessageBubblePadX).FontSize(t.UIFontSize).FixedLineHeight(24).TextColor(t.Tokens.Color("foreground"))
}

// MessageBubbleContent separates the spring-animated material from the delayed
// text reveal, keeping layout measurements and text/selection ownership stable.
func (t *Theme) MessageBubbleContent(ctx *n.Context, scope MessageContext, o MessageBubbleOptions, content func()) n.Element {
	var root n.Element
	if o.Render != nil {
		root = o.Render(ctx).Column()
	} else {
		root = n.Column(ctx)
	}
	variant := o.Variant
	if variant == "" {
		variant = BubbleSoft
	}
	t.MessageBubbleText(root).Radius(Radius2XL)
	if variant == BubbleGhost {
		root.FillWidth().MaxWidthPercent(100).Radius(0).Padding(0)
	}
	align := o.Align
	if align == "" {
		align = scope.Side
	}
	root.Children(func() {
		if variant != BubbleGhost {
			fill, edge := t.Tokens.Color("muted"), n.Transparent
			switch variant {
			case BubbleSolid:
				fill = t.Tokens.Color("foreground")
				root.TextColor(t.Tokens.Color("background"))
			case BubbleUser:
				fill = t.Tokens.Color("user-bubble")
				root.TextColor(t.Tokens.Color("user-bubble-foreground"))
			case BubbleTint:
				fill = t.Tokens.Color("primary").Alpha(.1)
			case BubbleOutline:
				fill, edge = t.Tokens.Color("background"), t.Tokens.Color("edge")
			case BubbleDanger:
				fill = t.Tokens.Color("destructive").Alpha(.1)
				root.TextColor(t.Tokens.Color("destructive"))
			}
			surface := n.Box(ctx).Absolute().Fill().Radius(Radius2XL).Background(fill).Border(1, edge).IgnoreInput(true).AccessHidden(true).TransformOrigin(0, 1)
			if align == MessageEnd {
				surface.TransformOrigin(1, 1)
			}
			first := n.Local(surface, "entrance", func() bool { return false })
			if !*first {
				if o.AnimateIn && !ctx.Preferences().ReduceMotion {
					surface.Jump("opacity", 0)
					surface.Jump("scale", .92)
				}
				*first = true
			}
			if o.AnimateIn {
				surface.Opacity(surface.AnimateTo("opacity", 1, n.Animation{Duration: 120 * time.Millisecond, Ease: n.CubicBezier(.16, 1, .3, 1)}))
				scale := surface.AnimateTo("scale", 1, n.Animation{Spring: n.SpringOptions{Stiffness: 520, Damping: 27, Mass: .52}})
				surface.Scale(scale, scale)
			}
		}
		body := n.Column(ctx).MinWidth(0).ZIndex(1)
		initial := n.Local(body, "entrance", func() bool { return false })
		if !*initial {
			if o.AnimateIn {
				body.Jump("opacity", 0)
			}
			*initial = true
		}
		if o.AnimateIn {
			delay := 40 * time.Millisecond
			if ctx.Preferences().ReduceMotion {
				delay = 0
			}
			body.Opacity(body.AnimateTo("opacity", 1, n.Animation{Duration: 120 * time.Millisecond, Delay: delay, Ease: n.CubicBezier(.16, 1, .3, 1), NonMotion: true}))
		}
		body.Children(content)
	})
	if o.Interactive {
		t.focus(root, false)
		if root.Pressed() && !ctx.Preferences().ReduceMotion {
			root.Scale(.99, .99)
		}
	}
	return root
}

func (t *Theme) MessageBubbleGroup(ctx *n.Context, compact bool) n.Element {
	gap := float32(12)
	if compact {
		gap = 6
	}
	return n.Column(ctx).FillWidth().Gap(gap)
}
