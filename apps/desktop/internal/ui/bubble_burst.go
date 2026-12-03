package ui

import (
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"math"
	"time"
)

type bubbleBurstAttempt struct{ fired bool }

// BubbleBurstState owns one decorative burst; the action is dispatched once
// after the original 320ms effect, immediately under reduced motion.
type BubbleBurstState struct {
	started time.Time
	active  bool
	attempt *bubbleBurstAttempt
}

func (s *BubbleBurstState) Reset()       { *s = BubbleBurstState{} }
func (s *BubbleBurstState) Active() bool { return s.active }

// BubbleBurst preserves the original rings, particles, timing and action boundary.
func (t *Theme) BubbleBurst(ctx *n.Context, s *BubbleBurstState, color n.Color, disabled bool, action func(), content func(burst func(), bursting bool)) {
	frame := n.Box(ctx).Key(s)
	frame.Children(func() {
		control := n.Box(ctx)
		if s.active && !ctx.Preferences().ReduceMotion {
			progress := min(1, float32(ctx.Now().Sub(s.started))/float32(180*time.Millisecond))
			eased := float32(n.CubicBezier(.16, 1, .3, 1)(progress))
			control.Scale(1-.38*eased, 1-.38*eased).Opacity(burstInterpolate(eased, []float32{0, .5, 1}, []float32{1, .9, 0}))
		}
		control.Children(func() {
			content(func() {
				if disabled || s.active {
					return
				}
				s.active = true
				s.attempt = &bubbleBurstAttempt{}
				attempt := s.attempt
				if !ctx.Preferences().ReduceMotion {
					// Keep the originating action alive across a tab switch, as the source promise does.
					time.AfterFunc(320*time.Millisecond, func() {
						mygo.RunOnMain(func() {
							if !attempt.fired {
								attempt.fired = true
								action()
							}
						})
					})
				}
				s.started = ctx.Now()
				ctx.AnimationFrame()
			}, s.active)
		})
		if !s.active {
			return
		}
		if ctx.Preferences().ReduceMotion {
			if !s.attempt.fired {
				s.attempt.fired = true
				action()
			}
			return
		}
		elapsed := float32(ctx.Now().Sub(s.started)) / float32(time.Second)
		ring := func(size, delay, duration float32, scale, opacity []float32, border float32) {
			p := max(0, min(1, (elapsed-delay)/duration))
			e := float32(n.CubicBezier(.16, 1, .3, 1)(p))
			n.Box(ctx).Absolute().Left(14-size/2).Top(14-size/2).Size(size, size).Radius(size/2).Border(border, color).Scale(burstInterpolate(e, []float32{0, .5, 1}, scale), burstInterpolate(e, []float32{0, .5, 1}, scale)).Opacity(burstInterpolate(e, []float32{0, .5, 1}, opacity)).IgnoreInput(true).AccessHidden(true)
		}
		ring(28, 0, .28, []float32{.45, 1.3, 1.75}, []float32{.8, .45, 0}, 1.5)
		ring(36, .02, .3, []float32{.35, 1.15, 1.55}, []float32{.55, .28, 0}, 1)
		particles := []struct{ angle, distance, size, delay float32 }{{0, 26, 4, 0}, {36, 21, 3, .02}, {72, 27, 3.5, .01}, {108, 22, 2.5, .04}, {144, 25, 4, .01}, {180, 23, 3, .03}, {216, 28, 3.5, 0}, {252, 21, 2.5, .04}, {288, 26, 4, .02}, {324, 23, 3, .03}}
		for _, particle := range particles {
			p := max(0, min(1, (elapsed-particle.delay)/(.32-particle.delay)))
			e := float32(n.CubicBezier(.16, 1, .3, 1)(p))
			angle := float64(particle.angle) * math.Pi / 180
			opacity := burstInterpolate(e, []float32{0, .18, .65, 1}, []float32{0, .95, .8, 0})
			scale := burstInterpolate(e, []float32{0, .18, .65, 1}, []float32{.35, 1.15, .9, .15})
			n.Box(ctx).Absolute().Left(14-particle.size/2).Top(14-particle.size/2).Size(particle.size, particle.size).Radius(particle.size/2).Background(color).Translate(float32(math.Cos(angle))*particle.distance*e, float32(math.Sin(angle))*particle.distance*e).Scale(scale, scale).Opacity(opacity).IgnoreInput(true).AccessHidden(true)
		}
		if elapsed < .32 {
			ctx.AnimationFrame()
		} else if !s.attempt.fired {
			s.attempt.fired = true
			action()
		}
	})
}
func burstInterpolate(progress float32, at, values []float32) float32 {
	for i := 1; i < len(at); i++ {
		if progress <= at[i] {
			k := (progress - at[i-1]) / (at[i] - at[i-1])
			return values[i-1] + k*(values[i]-values[i-1])
		}
	}
	return values[len(values)-1]
}
