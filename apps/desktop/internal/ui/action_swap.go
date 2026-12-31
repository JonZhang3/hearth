package ui

import (
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	n "github.com/egoist/mygo/ui"
)

type ActionSwapAnimation string

const (
	SwapBlur    ActionSwapAnimation = "blur"
	SwapFade    ActionSwapAnimation = "fade"
	SwapRoll    ActionSwapAnimation = "roll"
	SwapCascade ActionSwapAnimation = "cascade"
)

// SwapContent's renderer receives the current build context even for an exiting
// copy. Never retain an Element or a previous frame's Context in this callback.
type SwapContent struct {
	Text, Icon string
	Render     func(*n.Context)
}

type ActionSwapOptions struct {
	Value      string
	Content    SwapContent
	Animation  ActionSwapAnimation
	FontSize   float32
	FontWeight int
	// Stateful uses the stateful button's six-pixel blur and animated text width.
	Stateful bool
}

type swapLayer struct {
	id      uint64
	value   string
	content SwapContent
	initial bool
	leaving time.Time
}
type swapState struct {
	sequence uint64
	layers   []swapLayer
	mode     ActionSwapAnimation
}

func swapSpring() n.Animation {
	return n.Animation{Spring: n.SpringOptions{Stiffness: 460, Damping: 30, Mass: .55}}
}

func (t *Theme) ActionSwapTextContent(ctx *n.Context, o ActionSwapOptions) n.Element {
	return t.actionSwap(ctx, o, false)
}
func (t *Theme) ActionSwapIcon(ctx *n.Context, o ActionSwapOptions) n.Element {
	return t.actionSwap(ctx, o, true)
}

func (t *Theme) actionSwap(ctx *n.Context, o ActionSwapOptions, icon bool) n.Element {
	font := o.FontSize
	if font == 0 {
		font = t.UIFontSize
	}
	weight := o.FontWeight
	if weight == 0 {
		weight = 500
	}
	mode := o.Animation
	if mode == "" {
		mode = SwapBlur
	}
	cascade := !icon && mode == SwapCascade && o.Content.Render == nil && !ctx.Preferences().ReduceMotion
	root := n.Box(ctx).MaxWidthPercent(100).FontSize(font).FontWeight(weight).Label(o.Content.Text)
	if icon {
		root.Size(16, 16).Clip().AccessHidden(true)
	} else {
		root.ClipInset(0, -999, 0, -999, 0)
	}
	state := n.Local(root, "swap-layers", func() swapState { return swapState{mode: mode} })
	if len(state.layers) == 0 {
		state.sequence++
		state.layers = append(state.layers, swapLayer{id: state.sequence, value: o.Value, content: o.Content, initial: true})
	} else if state.layers[len(state.layers)-1].value != o.Value || state.mode != mode {
		for i := range state.layers {
			if state.layers[i].leaving.IsZero() {
				state.layers[i].leaving = ctx.Now()
			}
		}
		state.sequence++
		state.layers = append(state.layers, swapLayer{id: state.sequence, value: o.Value, content: o.Content})
	} else {
		state.layers[len(state.layers)-1].content = o.Content
	}
	state.mode = mode
	if ctx.Preferences().ReduceMotion {
		state.layers = state.layers[len(state.layers)-1:]
		state.layers[0].initial = true
	}
	height := float32(16)
	if !icon {
		height = font * 1.5
		var width float32
		if cascade {
			for _, r := range o.Content.Text {
				w, _ := ctx.MeasureText(100000, n.Span{Text: string(r), Size: font, Font: t.UIFont, Weight: weight})
				if r == ' ' {
					a, _ := ctx.MeasureText(100000, n.Span{Text: "a a", Size: font, Font: t.UIFont, Weight: weight})
					b, _ := ctx.MeasureText(100000, n.Span{Text: "a", Size: font, Font: t.UIFont, Weight: weight})
					w = a - 2*b
				}
				width += w
			}
		} else {
			width, _ = ctx.MeasureText(100000, n.Span{Text: o.Content.Text, Size: font, Font: t.UIFont, Weight: weight})
		}
		if o.Content.Render == nil {
			root.Width(width).Height(height)
		}
		if o.Stateful && o.Content.Render == nil {
			started := n.Local(root, "width-initial", func() bool { return false })
			if !*started {
				root.Jump("width", width)
				*started = true
			}
			root.Width(root.AnimateTo("width", width, swapSpring())).Clip()
		}
	}
	root.Children(func() {
		if o.Content.Render != nil {
			n.Box(ctx.Key("measurement")).Opacity(0).IgnoreInput(true).AccessHidden(true).Children(func() { o.Content.Render(ctx) })
		}
		live := state.layers[:0]
		for _, layer := range state.layers {
			leaving := !layer.leaving.IsZero()
			exit := 140 * time.Millisecond
			if mode == SwapBlur {
				exit = 200 * time.Millisecond
			}
			if mode == SwapFade {
				exit = t.Tokens.Duration("motion-base")
			}
			if cascade {
				exit = 160*time.Millisecond + time.Duration(max(0, len([]rune(layer.content.Text))-1))*12500*time.Microsecond
			}
			if leaving && ctx.Now().Sub(layer.leaving) >= exit {
				continue
			}
			live = append(live, layer)
			part := n.Row(ctx.Key(layer.id)).Absolute().Left(0).Top(0).AlignItems(n.Center).IgnoreInput(true).AccessHidden(true)
			if !icon {
				part.MaxWidthPercent(100)
			} else {
				part.Size(16, 16).Center()
			}
			if cascade {
				part.Children(func() {
					for i, r := range []rune(layer.content.Text) {
						glyph := n.Text(ctx.Key(i), string(r)).SingleLine().PreserveSpaces()
						if r == ' ' {
							a, _ := ctx.MeasureText(100000, n.Span{Text: "a a", Size: font, Font: t.UIFont, Weight: weight})
							b, _ := ctx.MeasureText(100000, n.Span{Text: "a", Size: font, Font: t.UIFont, Weight: weight})
							glyph.Width(a - 2*b)
						}
						t.swapPose(ctx, glyph, layer, mode, false, height, time.Duration(i)*25*time.Millisecond, o.Stateful)
					}
				})
			} else {
				t.swapPose(ctx, part, layer, mode, icon, height, 0, o.Stateful)
				part.Children(func() { t.swapContent(ctx, layer.content, icon) })
			}
			if leaving {
				ctx.AnimationFrame()
			}
		}
		state.layers = live
	})
	return root
}

func (t *Theme) swapContent(ctx *n.Context, content SwapContent, icon bool) {
	if content.Render != nil {
		content.Render(ctx)
		return
	}
	if icon {
		if content.Icon != "" {
			n.Icon(ctx, icons.Get(content.Icon, false)).Size(16, 16)
		}
		return
	}
	n.Text(ctx, content.Text).SingleLine()
}

func (t *Theme) swapPose(ctx *n.Context, e n.Element, layer swapLayer, mode ActionSwapAnimation, icon bool, height float32, delay time.Duration, stateful bool) {
	if ctx.Preferences().ReduceMotion {
		return
	}
	leaving := !layer.leaving.IsZero()
	initial := n.Local(e, "initial", func() bool { return false })
	if mode == SwapFade {
		if !*initial {
			if !layer.initial {
				e.Jump("opacity", 0)
			}
			*initial = true
		}
		target := float32(1)
		if leaving {
			target = 0
		}
		e.Opacity(e.AnimateTo("opacity", target, t.Tokens.Animation("motion-base", "easing-standard")))
		return
	}
	enter := swapSpring()
	exit := n.Animation{Duration: 140 * time.Millisecond, Ease: n.CubicBezier(.16, 1, .3, 1)}
	scaleFrom, offset, blur := float32(.94), height*.9, float32(3)
	if icon {
		scaleFrom, offset = .25, 12
	}
	if mode == SwapBlur {
		blur = 8
		enter = n.Animation{Duration: 200 * time.Millisecond, Ease: n.CubicBezier(.42, 0, .58, 1)}
		exit = enter
		offset = 0
	}
	if mode == SwapCascade && !icon {
		offset = height * 1.05
		exit.Duration = 160 * time.Millisecond
		exit.Delay = delay / 2
		enter.Delay = delay
	}
	if stateful {
		blur = 6
	}
	if !*initial {
		if !layer.initial {
			e.Jump("opacity", 0)
			e.Jump("blur", blur)
			if mode == SwapBlur {
				e.Jump("scale", scaleFrom)
			} else {
				e.Jump("y", offset)
			}
		}
		*initial = true
	}
	alpha, b, y, scale := float32(1), float32(0), float32(0), float32(1)
	anim := enter
	if leaving {
		alpha, b, anim = 0, blur, exit
		if mode == SwapBlur {
			scale = scaleFrom
		} else {
			y = -offset
		}
	}
	e.Opacity(e.AnimateTo("opacity", alpha, anim)).Blur(e.AnimateTo("blur", b, anim))
	if mode == SwapBlur {
		s := e.AnimateTo("scale", scale, anim)
		e.Scale(s, s)
	} else {
		e.Translate(0, e.AnimateTo("y", y, anim))
	}
}
