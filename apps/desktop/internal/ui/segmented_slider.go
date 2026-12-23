package ui

import (
	"math"
	"time"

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

// segmentedSliderTick keys a tick's fade on one side of the thumb.
type segmentedSliderTick struct {
	value  string
	filled bool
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
	if locked {
		slider.Cursor(n.CursorNotAllowed)
	} else {
		DragCursor(slider)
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
	// The fill, thumb, and label share one critically damped spring so they
	// glide together and settle without overshooting the rounded caps.
	glide := n.Animation{Spring: n.SpringOptions{Stiffness: 380, Damping: 36, Mass: .8}}
	ratio := slider.AnimateTo("fill", fraction, glide)
	// Interior steps center the thumb on the fill edge. At either endpoint the
	// thumb centers on the rounded cap, overhanging the track by one point.
	centerOffset := float32(0)
	if empty {
		centerOffset = capRadius
	} else if fraction >= 1 {
		centerOffset = -capRadius
	}
	center := width*ratio + slider.AnimateTo("cap-offset", centerOffset, glide)

	// The thumb's brain fills to the selected effort: each step above Off adds
	// an equal share, so the top step is a full brain.
	offset := 0
	if domain == 0 {
		offset = 1
	}
	level := float32(index+1-offset) / float32(max(1, len(steps)-offset))
	if auto {
		level = 0
	}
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
	left := slider.AnimateTo("label-left", labelLeft, glide)
	right := slider.AnimateTo("label-right", labelRight, glide)
	foreground := t.Tokens.Color("foreground")
	white := n.RGB(255, 255, 255)
	reduce := ctx.Preferences().ReduceMotion
	tonePosition := float32(index) / float32(max(1, len(steps)-1))
	if len(steps) == 1 {
		tonePosition = 1
	}
	// Walk the tone along the effort palette instead of cross-fading two
	// end colors, so a multi-step jump passes through the hues between them.
	// Color change is not motion, so it still blends under reduced motion.
	tone := slider.AnimateTo("tone", tonePosition, n.Animation{
		Duration: 360 * time.Millisecond, Ease: n.CubicBezier(.2, 0, 0, 1), NonMotion: true,
	})
	from, to := effortTone(tone)

	// An underdamped spring lets the surface slosh past the new level and
	// settle, like liquid poured in or drained.
	pour := slider.AnimateTo("brain-level", level, n.Animation{Spring: n.SpringOptions{Stiffness: 300, Damping: 13, Mass: .6}})
	bolt := slider.AnimateTo("bolt", boolFloat(boost && !auto), n.Animation{Spring: n.SpringOptions{Stiffness: 520, Damping: 19, Mass: .6}})
	brainShown := max(0, min(1, slider.AnimateTo("brain", boolFloat(!auto), tween)))
	knobLeft := center - thumbRadius
	slider.Children(func() {
		track := n.Box(ctx).Absolute().Left(0).Right(0).Top(0).Height(trackHeight).Radius(capRadius).
			Background(t.Tokens.Color("state-hover")).IgnoreInput(true).AccessHidden(true)
		// Keep the rounded caps in the GPU clip stack when the fill clips its
		// animated highlights to a narrower rectangle.
		track.ClipInset(0, 0, 0, 0, capRadius).
			MaskLinearGradient(n.LinearGradient{From: white, To: white})
		track.Children(func() {
			// Ticks keep clear of the label on whichever side of the thumb it sits.
			// The filled ones live inside the fill, which reveals them as it grows.
			labelEnd := labelLeft + textInset + measure + 6
			drawTicks := func(filled bool, color n.Color) {
				for i := 0; i < len(steps)-1; i++ {
					tick := width * float32((float64(i)-domain)/(float64(last)-domain))
					if tick <= 0 {
						continue
					}
					visible := i > index
					if filled {
						visible = i < index
					}
					if filled != labelOutside {
						visible = visible && tick >= labelEnd
					}
					n.Box(ctx).Absolute().Left(tick).Top(7).Width(1).Height(10).
						Background(color).Opacity(slider.AnimateTo(segmentedSliderTick{steps[i].Value, filled}, boolFloat(visible), tween))
				}
			}
			drawTicks(false, foreground.Alpha(.25))
			fill := n.Box(ctx).Absolute().Left(0).Top(0).Bottom(0).WidthPercent(100 * ratio).Clip().
				LinearGradient(n.LinearGradient{Angle: 100, Stops: []n.GradientStop{{Color: from, At: 0}, {Color: to, At: 1}}})
			if auto {
				fill.Opacity(.6)
			}
			elapsed := now.Sub(state.started).Seconds()
			fill.Children(func() {
				fillWidth := width * ratio
				drawTicks(true, white.Alpha(.45))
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
							{Color: n.Transparent, At: .38}, {Color: white.Alpha(.3), At: .5}, {Color: n.Transparent, At: .62},
						}})
					if !reduce {
						lines := []struct{ top, seconds, delay float64 }{{.28, 1.05, -.2}, {.52, .85, -.55}, {.72, 1.25, -.9}, {.40, 1.4, -.35}}
						for _, line := range lines {
							p := float32(math.Mod((elapsed-line.delay)/line.seconds, 1))
							x := float32(n.CubicBezier(.2, 0, 0, 1)(p))
							w := fillWidth * .32
							n.Box(ctx).Absolute().Left(w * (-1 + 4.6*x)).Top(trackHeight * float32(line.top)).Width(w).Height(1).
								Opacity(min(1, p/.2, (1-p)/.2)).LinearGradient(n.LinearGradient{Angle: 90, Stops: []n.GradientStop{
								{Color: n.Transparent, At: 0}, {Color: white.Alpha(.5), At: 1},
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
		// A tone-colored ripple marks each committed step.
		if age := now.Sub(state.stepAt); !reduce && !auto && !state.stepAt.IsZero() && age < 480*time.Millisecond {
			p := float32(n.CubicBezier(0, 0, .2, 1)(float32(age) / float32(480*time.Millisecond)))
			ripple := to
			if empty {
				ripple = t.Tokens.Color("faint-foreground")
			}
			n.Box(ctx).Absolute().Left(knobLeft).Top(0).Size(thumbSize, thumbSize).Radius(thumbRadius).
				Background(ripple.Alpha(.32*(1-p))).Scale(1+.75*p, 1+.75*p).IgnoreInput(true).AccessHidden(true)
			ctx.AnimationFrame()
		}
		knob := n.Box(ctx).Absolute().Left(knobLeft).Top(0).Size(thumbSize, thumbSize).Radius(thumbRadius).
			Background(white).IgnoreInput(true).AccessHidden(true)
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
		if !auto {
			// A hairline in the effort tone ties the white thumb to the fill.
			knob.Border(1, slider.AnimateColor("knob-edge", to.Alpha(.22), tween))
		}
		knob.Children(func() {
			const size = float32(17)
			// Absolute children sit inside the thumb's border, so center the
			// brain in the area the border leaves.
			edge := float32(1)
			if auto {
				edge = 2
			}
			inset := (thumbSize-size)/2 - edge
			// In Fast mode the seam between the hemispheres becomes a bolt: it
			// pops in on a spring and flickers briefly every few seconds.
			charge := max(0, min(1, bolt))
			flicker := float32(0)
			if boost && !auto && !reduce {
				if p := math.Mod(now.Sub(state.started).Seconds()/4, 1); p < .14 {
					flicker = float32(math.Sin(p / .14 * math.Pi))
				}
				ctx.AnimationFrame()
			}
			seam := func(straight, struck n.Color) {
				if charge < 1 {
					n.Icon(ctx, brainSeam).Absolute().Left(0).Top(0).Size(size, size).TextColor(straight).Opacity(1 - charge)
				}
				if bolt > .001 {
					grow := max(0, bolt) * (1 + .1*flicker)
					n.Icon(ctx, brainBolt).Absolute().Left(0).Top(0).Size(size, size).
						TextColor(struck.Mix(white, .35*flicker)).Opacity(charge).Scale(grow, grow).Rotate(-20 * (1 - bolt))
				}
			}
			ink, deep := to, from
			if empty {
				ink = t.Tokens.Color("faint-foreground")
				deep = ink
			}
			if brainShown > .001 {
				brain := n.Box(ctx).Absolute().Left(inset).Top(inset).Size(size, size).Opacity(brainShown)
				brain.Children(func() {
					// The vessel: a faint tint inside the outline.
					n.Icon(ctx, brainSolid).Absolute().Left(0).Top(0).Size(size, size).TextColor(ink.Alpha(.1))
					n.Icon(ctx, brainFolds).Absolute().Left(0).Top(0).Size(size, size).TextColor(ink.Alpha(.6))
					seam(ink.Alpha(.6), t.Tokens.Color("fast"))
					surface := max(0, min(1, pour)) * size
					// The poured part, clipped from the bottom up to the surface:
					// deep tone below, lit toward the surface, folds in white.
					n.Box(ctx).Absolute().Left(0).Right(0).Bottom(0).Height(surface).Clip().Children(func() {
						n.Box(ctx).Absolute().Left(0).Bottom(0).Size(size, size).Children(func() {
							n.Icon(ctx, brainSolid).Absolute().Left(0).Top(0).Size(size, size).TextColor(deep.Mix(ink, .35))
						})
						// White over the white thumb vanishes, so this light
						// only shows on the liquid.
						n.Box(ctx).Absolute().Left(0).Right(0).Top(0).Height(min(size, max(4, surface))).
							LinearGradient(n.LinearGradient{Angle: 180, Stops: []n.GradientStop{
								{Color: white.Alpha(.38), At: 0}, {Color: white.Alpha(0), At: 1},
							}})
						n.Box(ctx).Absolute().Left(0).Bottom(0).Size(size, size).Children(func() {
							n.Icon(ctx, brainFolds).Absolute().Left(0).Top(0).Size(size, size).TextColor(white.Alpha(.85))
							seam(white.Alpha(.85), white)
						})
						if reduce {
							return
						}
						// Bubbles rise through the liquid as it is poured in.
						if age := now.Sub(state.stepAt); state.direction > 0 && !state.stepAt.IsZero() && age < 1100*time.Millisecond {
							bubbles := []struct{ x, d, delay float32 }{{.36, 1.6, 0}, {.6, 1.2, .12}, {.48, 1.4, .26}, {.68, 1, .38}}
							for _, b := range bubbles {
								p := (float32(age.Seconds())/1.1 - b.delay) / .62
								if p <= 0 || p >= 1 {
									continue
								}
								rise := float32(n.CubicBezier(.3, 0, .6, 1)(p))
								sway := float32(math.Sin(float64(p)*math.Pi*2)) * .6
								n.Box(ctx).Absolute().Left(size*b.x+sway-b.d/2).Bottom(1+rise*(surface-3)).Size(b.d, b.d).Radius(b.d / 2).
									Background(white.Alpha(.75 * min(1, (1-p)/.3)))
							}
							ctx.AnimationFrame()
						}
						// A glint crosses a full brain now and then at the top step.
						if peak {
							p := float32(math.Mod(now.Sub(state.started).Seconds()/3.2, 1)) / .45
							if p < 1 {
								x := float32(n.CubicBezier(.4, 0, .2, 1)(p))
								n.Box(ctx).Absolute().Left((-1.2 + 2.4*x) * size).Top(0).Width(size).Height(size).
									LinearGradient(n.LinearGradient{Angle: 115, Stops: []n.GradientStop{
										{Color: n.Transparent, At: .38}, {Color: white.Alpha(.6), At: .5}, {Color: n.Transparent, At: .62},
									}})
							}
							ctx.AnimationFrame()
						}
					})
					// The outline stays crisp above the liquid.
					n.Icon(ctx, brainOutline).Absolute().Left(0).Top(0).Size(size, size).TextColor(ink)
					// A soft meniscus rides the surface while it settles.
					if age := now.Sub(state.stepAt); !reduce && !state.stepAt.IsZero() && surface > 1 && surface < size-1 && age < 650*time.Millisecond {
						p := float32(age) / float32(650*time.Millisecond)
						n.Box(ctx).Absolute().Left(2).Right(2).Bottom(surface - .5).Height(1).Radius(.5).
							LinearGradient(n.LinearGradient{Angle: 90, Stops: []n.GradientStop{
								{Color: white.Alpha(0), At: 0}, {Color: white.Alpha(.9 * (1 - p)), At: .5}, {Color: white.Alpha(0), At: 1},
							}})
						ctx.AnimationFrame()
					}
				})
			}
		})
	})
	if state.dirty && !slider.Pressed() {
		state.dirty = false
		state.selected = steps[index].Value
		return state.selected, state.selected != value
	}
	return value, false
}

// brainShape is the closed outline of Hugeicons AiBrain03Icon, so the brain
// can be both stroked and filled; brainFoldPaths are its folds, apart from
// the seam between the hemispheres that Fast mode turns into a bolt.
const brainShape = `M4 16.5C4 18.157 5.343 19.5 7 19.5C7 20.881 8.119 22 9.5 22C10.881 22 12 20.881 12 19.5C12 20.881 13.119 22 14.5 22C15.881 22 17 20.881 17 19.5C18.657 19.5 20 18.157 20 16.5C20 15.931 19.842 15.399 19.567 14.946C20.953 14.681 22 13.463 22 12C22 10.537 20.953 9.318 19.567 9.053C19.842 8.6 20 8.068 20 7.5C20 5.843 18.657 4.5 17 4.5C17 3.119 15.881 2 14.5 2C13.119 2 12 3.119 12 4.5C12 3.119 10.881 2 9.5 2C8.119 2 7 3.119 7 4.5C5.343 4.5 4 5.843 4 7.5C4 8.069 4.158 8.6 4.433 9.053C3.047 9.318 2 10.537 2 12C2 13.463 3.047 14.681 4.433 14.946C4.158 15.399 4 15.931 4 16.5Z`

const brainFoldPaths = `M7.5 9.5C8.88 9.5 9.5 10.4 9.5 11.5M16.5 14.5C15.12 14.5 14.5 13.6 14.5 12.5M7 14.5H9M15 9.5H17`

var (
	brainOutline = n.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none"><path d="` + brainShape + `" stroke="currentColor" stroke-width="1.75" stroke-linejoin="round"/></svg>`))
	brainSolid   = n.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="` + brainShape + `" fill="currentColor"/></svg>`))
	brainSeam    = n.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none"><path d="M12 4.5V19.5" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"/></svg>`))
	brainBolt    = n.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none"><path d="M13.9 3.6L8.1 12.9H11.7L10.1 20.4L15.9 11.1H12.3L13.9 3.6Z" fill="currentColor" stroke="currentColor" stroke-width="1" stroke-linejoin="round"/></svg>`))
	brainFolds   = n.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none"><path d="` + brainFoldPaths + `" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"/></svg>`))
)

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
