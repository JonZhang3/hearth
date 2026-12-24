package ui

import (
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	n "github.com/egoist/mygo/ui"
	"time"
)

// MessageBubbleState retains the original measured collapse window independently
// of Provider streaming and the conversation's scroll owner.
type MessageBubbleState struct {
	firstSettle bool
	Open        bool
	fullHeight  float32
	measured    bool
}

// MessageBubbleCollapsible is the four-line measured preview of a long user message.
// Before a click opens or closes it, hold receives the message's text frame and
// the button, to keep one of them in place while the height changes.
func (t *Theme) MessageBubbleCollapsible(ctx *n.Context, state *MessageBubbleState, more, less string, hold func(frame, button n.Element, opening bool), content func()) {
	n.Column(ctx).FillWidth().Children(func() {
		frame := n.Column(ctx).FillWidth().Clip()
		collapsed := float32(96)
		target := collapsed
		if state.measured {
			target = min(collapsed, state.fullHeight)
			if state.Open {
				target = state.fullHeight
			}
		}
		motion := n.Animation{Spring: n.SpringOptions{Stiffness: 360, Damping: 32, Mass: .6}}
		if ctx.Preferences().ReduceMotion {
			motion = n.Animation{Duration: 120 * time.Millisecond, NonMotion: true}
		}
		if !state.measured || state.firstSettle {
			frame.Jump("height", target)
			state.firstSettle = false
		}
		height := frame.AnimateTo("height", target, motion)
		frame.Height(height)
		if !state.Open && state.fullHeight > collapsed+1 {
			opaque := t.Tokens.Color("foreground").Alpha(1)
			frame.MaskLinearGradient(n.LinearGradient{Angle: 180, Stops: []n.GradientStop{{Color: opaque, At: 0}, {Color: opaque, At: max(0, 1-28/max(height, 1))}, {Color: opaque.Alpha(0), At: 1}}})
		}
		frame.Children(func() {
			inner := n.Column(ctx).FillWidth().Shrink(0)
			inner.Children(content)
			if h := inner.Bounds().H; h > 0 && h != state.fullHeight {
				state.fullHeight = h
				if !state.measured {
					state.firstSettle = true
				}
				state.measured = true
				ctx.AnimationFrame()
			}
		})
		label := more
		if state.Open {
			label = less
		}
		button := t.Button(ctx, ButtonOptions{Label: label, Variant: ButtonText, Size: "xs", Children: func() {
			n.Text(ctx, label)
			angle := float32(0)
			if state.Open {
				angle = 180
			}
			swap := n.Animation{Spring: n.SpringOptions{Stiffness: 460, Damping: 30, Mass: .55}}
			if ctx.Preferences().ReduceMotion {
				swap = n.Animation{}
			}
			n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(14, 14).Rotate(frame.AnimateTo("arrow", angle, swap))
		}}).Radius(RadiusMD).PaddingX(4).Margin(8, 0, 0, -5).AlignSelf(n.Start).Controls(frame).Expanded(state.Open)
		tone := t.Tokens.Color("user-bubble-foreground")
		if !button.Hovered() && !button.Pressed() {
			tone = tone.Alpha(.7)
		}
		button.TextColor(tone)
		if button.Clicked() {
			hold(frame, button, !state.Open)
			state.Open = !state.Open
		}
	})
}
