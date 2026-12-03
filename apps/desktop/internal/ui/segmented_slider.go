package ui

import (
	"math"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	n "github.com/egoist/mygo/ui"
)

// SegmentedSliderStep is a Provider-owned discrete option, never a fabricated level.
type SegmentedSliderStep struct{ Value, Label string }

// SegmentedSliderState separates drag preview from a committed configuration write.
type SegmentedSliderState struct {
	live        float64
	dirty       bool
	selected    string
	initialized bool
	started     time.Time
	stepAt      time.Time
	labelAt     time.Time
	index       int
	label       string
	oldLabel    string
	direction   float32
}

// SegmentedSlider commits once on pointer release and once per keyboard step.
// Its domain preserves the source slider's nonzero first effort and true Off state.
func (t *Theme) SegmentedSlider(ctx *n.Context, state *SegmentedSliderState, steps []SegmentedSliderStep, value, label string, auto, boost bool, emptyValue, autoLabel string) (string, bool) {
	if len(steps) == 0 {
		return value, false
	}
	selected := 0
	for i, step := range steps {
		if step.Value == value {
			selected = i
			break
		}
	}
	if !state.initialized || !state.dirty && state.selected != value {
		state.live = float64(selected)
		state.selected = value
		state.initialized = true
		if state.started.IsZero() {
			state.started = ctx.Now()
		}
	}
	last := max(1, len(steps)-1)
	domain := float64(-1)
	if steps[0].Value == emptyValue {
		domain = 0
	}
	const trackHeight, thumbSize = float32(24), float32(26)
	const capRadius, thumbRadius = trackHeight / 2, thumbSize / 2
	locked := auto || len(steps) < 2
	slider := n.SliderBase(ctx.Key(state), &state.live, domain, float64(last)).Step(1).Label(label).
		FillWidth().Height(trackHeight).Disabled(locked).DimDisabled(false)
	switch {
	case locked:
		slider.Cursor(n.CursorNotAllowed)
	case slider.Pressed():
		slider.Cursor(n.CursorGrabbing)
	default:
		slider.Cursor(n.CursorGrab)
	}
	if slider.Changed() {
		state.live = math.Round(max(0, min(float64(len(steps)-1), state.live)))
		state.dirty = true
	}
	index := max(0, min(len(steps)-1, int(state.live)))
	empty := domain == 0 && index == 0
	peak := !empty && len(steps) >= 3 && index == len(steps)-1
	fillLabel := steps[index].Label
	if auto && autoLabel != "" {
		fillLabel = autoLabel
	}
	slider.Value(fillLabel)

	now := ctx.Now()
	if state.label == "" {
		state.label, state.index, state.direction = fillLabel, index, 1
	}
	if index != state.index {
		state.direction = 1
		if index < state.index {
			state.direction = -1
		}
		state.index, state.stepAt = index, now
	}
	if fillLabel != state.label {
		state.oldLabel, state.label, state.labelAt = state.label, fillLabel, now
	}

	width := slider.LayoutBounds().W
	if width <= 0 {
		ctx.AnimationFrame()
	}
	fraction := float32((state.live - domain) / (float64(last) - domain))
	tween := t.Tokens.Animation("motion-base", "easing-standard")
	ratio := slider.AnimateTo("fill", fraction, tween)
	// Interior steps center the thumb on the fill edge. At either endpoint the
	// thumb centers on the rounded cap, overhanging the track by one point.
	centerOffset := float32(0)
	if empty {
		centerOffset = capRadius
	} else if fraction >= 1 {
		centerOffset = -capRadius
	}
	center := width*ratio + slider.AnimateTo("cap-offset", centerOffset, tween)

	measure, _ := ctx.MeasureText(math.MaxFloat32, n.Span{Text: fillLabel, Font: t.UIFont, Size: t.UIFontSize, Weight: 500})
	targetFill := width * fraction
	labelOutside := empty || targetFill < measure+31
	labelLeft, labelRight := float32(0), targetFill
	textInset := float32(12)
	labelColor := n.RGB(255, 255, 255)
	if labelOutside {
		labelLeft, labelRight = targetFill+thumbRadius+8, width
		if empty {
			labelLeft += capRadius
		}
		textInset = 0
		labelColor = t.Tokens.Color("foreground")
		if empty || auto {
			labelColor = t.Tokens.Color("muted-foreground")
		}
	}
	left := slider.AnimateTo("label-left", labelLeft, tween)
	right := slider.AnimateTo("label-right", labelRight, tween)
	foreground := t.Tokens.Color("foreground")
	white := n.RGB(255, 255, 255)
	reduce := ctx.Preferences().ReduceMotion
	from, to := effortTone(float32(index) / float32(max(1, len(steps)-1)))
	if len(steps) == 1 {
		from, to = effortTone(1)
	}
	slider.Children(func() {
		track := n.Box(ctx).Absolute().Left(0).Right(0).Top(0).Height(trackHeight).Radius(capRadius).
			Background(t.Tokens.Color("state-hover")).IgnoreInput(true).AccessHidden(true)
		// Keep the rounded caps in the GPU clip stack when the fill clips its
		// animated highlights to a narrower rectangle.
		track.ClipInset(0, 0, 0, 0, capRadius).
			MaskLinearGradient(n.LinearGradient{From: white, To: white})
		track.Children(func() {
			for i := 0; i < len(steps)-1; i++ {
				tick := width * float32((float64(i)-domain)/(float64(last)-domain))
				visible := i > index && (!labelOutside || tick >= labelLeft+measure+6)
				n.Box(ctx).Absolute().Left(tick).Top(7).Width(1).Height(10).
					Background(foreground.Alpha(.25)).Opacity(slider.AnimateTo(steps[i], boolFloat(visible), tween))
			}
			fill := n.Box(ctx).Absolute().Left(0).Top(0).Bottom(0).WidthPercent(100 * ratio).Clip().
				LinearGradient(n.LinearGradient{Angle: 100, Stops: []n.GradientStop{{Color: from, At: 0}, {Color: to, At: 1}}})
			if auto {
				fill.Opacity(.6)
			}
			elapsed := now.Sub(state.started).Seconds()
			fill.Children(func() {
				fillWidth := width * ratio
				if peak && !auto {
					p := sliderSweep(elapsed, 4, reduce)
					n.Box(ctx).Absolute().Left(-p * fillWidth).Top(0).Width(2 * fillWidth).Height(trackHeight).
						LinearGradient(n.LinearGradient{Angle: 100, Stops: []n.GradientStop{
							{Color: n.Transparent, At: 0}, {Color: n.Oklch(.72, .2, 350).Alpha(.4), At: .333},
							{Color: n.Oklch(.82, .15, 60).Alpha(.35), At: .667}, {Color: n.Transparent, At: 1},
						}})
				}
				if boost && !empty && !auto {
					p := float32(0)
					if !reduce {
						p = float32(math.Mod(elapsed/1.8, 1))
					}
					n.Box(ctx).Absolute().Left((-1.5 + 2*p) * fillWidth).Top(0).Width(2 * fillWidth).Height(trackHeight).
						LinearGradient(n.LinearGradient{Angle: 105, Stops: []n.GradientStop{
							{Color: n.Transparent, At: .38}, {Color: white.Alpha(.42), At: .5}, {Color: n.Transparent, At: .62},
						}})
					if !reduce {
						lines := []struct{ top, seconds, delay float64 }{{.28, 1.05, -.2}, {.52, .85, -.55}, {.72, 1.25, -.9}, {.40, 1.4, -.35}}
						for _, line := range lines {
							p := float32(math.Mod((elapsed-line.delay)/line.seconds, 1))
							x := float32(n.CubicBezier(.2, 0, 0, 1)(p))
							w := fillWidth * .32
							n.Box(ctx).Absolute().Left(w * (-1 + 4.6*x)).Top(trackHeight * float32(line.top)).Width(w).Height(1).
								Opacity(min(1, p/.2, (1-p)/.2)).LinearGradient(n.LinearGradient{Angle: 90, Stops: []n.GradientStop{
								{Color: n.Transparent, At: 0}, {Color: white.Alpha(.75), At: 1},
							}})
						}
					}
				}
			})
			if auto {
				p := sliderSweep(elapsed, 2.6, reduce)
				n.Box(ctx).Absolute().Left(width * (-.5 + 1.5*p)).Top(0).Width(width / 2).Height(trackHeight).
					LinearGradient(n.LinearGradient{Angle: 90, Stops: []n.GradientStop{
						{Color: n.Transparent, At: 0}, {Color: foreground.Alpha(.12), At: .5}, {Color: n.Transparent, At: 1},
					}})
			}
			if !reduce && (auto || peak || boost && !empty) {
				ctx.AnimationFrame()
			}
			n.Box(ctx).Absolute().Left(left).Top(0).Width(max(0, right-left)).Height(trackHeight).Clip().Children(func() {
				drawLabel := func(text string, y, opacity float32) {
					n.Row(ctx).Absolute().Left(textInset).Right(0).Top(0).Height(trackHeight).AlignItems(n.Center).
						Translate(0, y).Opacity(opacity).Children(func() {
						n.Text(ctx, text).MinWidth(0).SingleLine().FontSize(t.UIFontSize).FontWeight(500).TextColor(labelColor)
					})
				}
				if age := now.Sub(state.labelAt); !reduce && !state.labelAt.IsZero() && age < 220*time.Millisecond {
					p := float32(n.CubicBezier(.2, 0, 0, 1)(float32(age) / float32(220*time.Millisecond)))
					drawLabel(state.oldLabel, -state.direction*10*p, 1-p)
					drawLabel(fillLabel, state.direction*10*(1-p), p)
					ctx.AnimationFrame()
				} else {
					drawLabel(fillLabel, 0, 1)
				}
			})
		})
		n.Box(ctx).Absolute().Left(0).Right(0).Top(0).Height(trackHeight).Radius(capRadius).
			Border(1, t.Tokens.Color("edge")).IgnoreInput(true).AccessHidden(true)
		if boost && !auto {
			p := sliderSweep(now.Sub(state.started).Seconds(), .7, reduce)
			const ringOutset = 2
			n.Box(ctx).Absolute().Left(center-thumbRadius-ringOutset).Top(-ringOutset).
				Size(thumbSize+2*ringOutset, thumbSize+2*ringOutset).Radius(thumbRadius+ringOutset).
				Border(1, t.Tokens.Color("fast").Alpha(.55)).
				IgnoreInput(true).AccessHidden(true).Opacity(.55+.45*p).Scale(1+.18*p, 1+.18*p)
			if !reduce {
				ctx.AnimationFrame()
			}
		}
		knob := n.Box(ctx).Absolute().Left(center-thumbRadius).Top(0).Size(thumbSize, thumbSize).Radius(thumbRadius).
			Background(white).IgnoreInput(true).AccessHidden(true).AlignItems(n.Center).Justify(n.Center)
		knob.FocusRing(slider.FocusVisible()).FocusRingOffset(2).FocusRingColor(t.Tokens.Color("ring").Alpha(.7))
		if auto {
			knob.Background(n.Transparent).Border(2, white.Alpha(.7))
		} else {
			targetScale := float32(1)
			if slider.Pressed() {
				targetScale = 1.1
			}
			t.Tokens.Elevate(knob, "whisper")
			scale := slider.AnimateTo("press-scale", targetScale, t.Tokens.Animation("motion-fast", "easing-standard"))
			var squash float32
			if age := now.Sub(state.stepAt); !reduce && !state.stepAt.IsZero() && age < 320*time.Millisecond {
				p := float32(n.CubicBezier(0, 0, .58, 1)(float32(age) / float32(320*time.Millisecond)))
				squash = 1 - float32(math.Abs(float64(2*p-1)))
				ctx.AnimationFrame()
			}
			knob.Scale(scale*(1+.22*squash), scale*(1-.16*squash))
		}
		bolt := max(0, min(1, slider.AnimateTo("bolt", boolFloat(boost && !auto), tween)))
		if bolt > 0 {
			knob.Children(func() {
				n.Icon(ctx, icons.Filled("ZapIcon")).Size(14, 14).TextColor(t.Tokens.Color("fast")).
					Opacity(bolt).Scale(bolt, bolt).Rotate(-30 * (1 - bolt))
			})
		}
	})
	if state.dirty && !slider.Pressed() {
		state.dirty = false
		state.selected = steps[index].Value
		return state.selected, state.selected != value
	}
	return value, false
}

// sliderSweep follows a repeating ease-in-out alternate animation.
func sliderSweep(elapsed, seconds float64, reduce bool) float32 {
	if reduce {
		return 0
	}
	phase := math.Mod(elapsed/seconds, 2)
	return float32(n.CubicBezier(.42, 0, .58, 1)(float32(1 - math.Abs(phase-1))))
}

func effortTone(position float32) (n.Color, n.Color) {
	type tone struct{ l, c, h float32 }
	type stop struct {
		at       float32
		from, to tone
	}
	stops := []stop{{0, tone{.64, .12, 215}, tone{.66, .14, 240}}, {.34, tone{.6, .19, 255}, tone{.62, .2, 268}}, {.67, tone{.56, .23, 285}, tone{.6, .24, 315}}, {1, tone{.6, .25, 335}, tone{.7, .19, 395}}}
	mix := func(a, b tone, k float32) n.Color { return n.Oklch(a.l+(b.l-a.l)*k, a.c+(b.c-a.c)*k, a.h+(b.h-a.h)*k) }
	position = max(0, min(1, position))
	for i := 0; i < len(stops)-1; i++ {
		a, b := stops[i], stops[i+1]
		if position <= b.at {
			k := (position - a.at) / (b.at - a.at)
			return mix(a.from, b.from, k), mix(a.to, b.to, k)
		}
	}
	end := stops[len(stops)-1]
	return mix(end.from, end.from, 0), mix(end.to, end.to, 0)
}
