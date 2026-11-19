package ui

import (
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	n "github.com/egoist/mygo/ui"
)

type ButtonState string

const (
	ButtonIdle    ButtonState = "idle"
	ButtonLoading ButtonState = "loading"
	ButtonSuccess ButtonState = "success"
	ButtonError   ButtonState = "error"
)

type StatefulButtonOptions struct {
	MotionButtonOptions
	State                               ButtonState
	LoadingText, SuccessText, ErrorText string
	// Content overrides plain text for individual states; rich content rolls as one layer.
	Content map[ButtonState]SwapContent
	Icon    SwapContent
}

type statefulIconState struct {
	layers   []swapLayer
	sequence uint64
}

// StatefulButton disables loading actions immediately while keeping one button
// mounted across asynchronous states, label widths and icon entrances/exits.
func (t *Theme) StatefulButton(ctx *n.Context, o StatefulButtonOptions) n.Element {
	state := o.State
	if state == "" {
		state = ButtonIdle
	}
	label := o.Label
	switch state {
	case ButtonLoading:
		label = o.LoadingText
		if label == "" {
			label = "Loading"
		}
	case ButtonSuccess:
		label = o.SuccessText
		if label == "" {
			label = "Done"
		}
	case ButtonError:
		label = o.ErrorText
		if label == "" {
			label = "Try again"
		}
	}
	content := SwapContent{Text: label}
	if custom, ok := o.Content[state]; ok {
		content = custom
		label = custom.Text
	}
	button := o.MotionButtonOptions
	button.Disabled = button.Disabled || state == ButtonLoading
	button.Label = label
	button.NoHover = true
	font := t.UIFontSize
	if button.Size == "sm" {
		font -= 2
	}
	if button.Size == "lg" {
		font += 2
	}
	button.Children = func() {
		n.Row(ctx).AlignItems(n.Center).Clip().Role(n.RoleStatus).Label(label).Children(func() {
			if state != ButtonIdle {
				t.statefulIcon(ctx.Key("leading-icon"), string(state), statefulIconContent(state), true)
			} else {
				t.statefulIcon(ctx.Key("leading-icon"), "", SwapContent{}, false)
			}
			t.ActionSwapTextContent(ctx.Key("label"), ActionSwapOptions{Value: string(state) + "-" + label, Content: content, Animation: SwapCascade, Stateful: true, FontSize: font})
			hasIcon := state == ButtonIdle && (o.Icon.Icon != "" || o.Icon.Render != nil)
			t.statefulIcon(ctx.Key("trailing-icon"), "idle", o.Icon, hasIcon)
		})
	}
	return t.MotionButton(ctx, button).Busy(state == ButtonLoading)
}

func statefulIconContent(state ButtonState) SwapContent {
	switch state {
	case ButtonSuccess:
		return SwapContent{Icon: "Tick02Icon"}
	case ButtonError:
		return SwapContent{Icon: "Cancel01Icon"}
	case ButtonLoading:
		return SwapContent{Icon: "Loading03Icon"}
	default:
		return SwapContent{}
	}
}

func (t *Theme) statefulIcon(ctx *n.Context, key string, content SwapContent, show bool) n.Element {
	root := n.Box(ctx).Height(24).Clip().AccessHidden(true).IgnoreInput(true)
	s := n.Local(root, "icons", func() statefulIconState { return statefulIconState{} })
	last := ""
	if len(s.layers) > 0 {
		if s.layers[len(s.layers)-1].leaving.IsZero() {
			last = s.layers[len(s.layers)-1].value
		}
	}
	if !show {
		key = ""
	}
	if key != last {
		for i := range s.layers {
			if s.layers[i].leaving.IsZero() {
				s.layers[i].leaving = ctx.Now()
			}
		}
		if key != "" {
			s.sequence++
			s.layers = append(s.layers, swapLayer{id: s.sequence, value: key, content: content})
		}
	}
	if !show {
		for i := range s.layers {
			if s.layers[i].leaving.IsZero() {
				s.layers[i].leaving = ctx.Now()
			}
		}
	}
	width := float32(0)
	if show {
		width = 24
	}
	anim := swapSpring()
	if ctx.Preferences().ReduceMotion {
		anim = n.Animation{Duration: 150 * time.Millisecond, NonMotion: true}
	}
	if ctx.Preferences().ReduceMotion {
		root.Width(width)
	} else {
		root.Width(root.AnimateTo("width", width, anim))
	}
	root.Children(func() {
		live := s.layers[:0]
		for _, layer := range s.layers {
			leaving := !layer.leaving.IsZero()
			duration := 160 * time.Millisecond
			if ctx.Preferences().ReduceMotion {
				duration = 150 * time.Millisecond
			}
			if leaving && ctx.Now().Sub(layer.leaving) >= duration {
				continue
			}
			live = append(live, layer)
			part := n.Box(ctx.Key(layer.id)).Absolute().Size(24, 24).Center()
			initial := n.Local(part, "initial", func() bool { return false })
			if !*initial {
				part.Jump("opacity", 0)
				part.Jump("scale", .7)
				part.Jump("blur", 6)
				*initial = true
			}
			alpha, scale, blur := float32(1), float32(1), float32(0)
			a := anim
			if leaving {
				alpha, scale, blur = 0, .7, 6
				a = n.Animation{Duration: duration, Ease: n.CubicBezier(.16, 1, .3, 1)}
			}
			part.Opacity(part.AnimateTo("opacity", alpha, a))
			if !ctx.Preferences().ReduceMotion {
				v := part.AnimateTo("scale", scale, a)
				part.Scale(v, v).Blur(part.AnimateTo("blur", blur, a))
			}
			part.Children(func() {
				if layer.content.Render != nil {
					layer.content.Render(ctx)
					return
				}
				if layer.content.Icon == "" {
					return
				}
				glyph := n.Icon(ctx, icons.Get(layer.content.Icon, false)).Size(16, 16)
				if layer.value == string(ButtonLoading) && !ctx.Preferences().ReduceMotion {
					born := n.Local(glyph, "spin", func() time.Time { return ctx.Now() })
					glyph.Rotate(float32(ctx.Now().Sub(*born)%time.Second) / float32(time.Second) * 360)
					ctx.AnimationFrame()
				}
			})
			if leaving {
				ctx.AnimationFrame()
			}
		}
		s.layers = live
	})
	return root
}
