package intro

import (
	"math"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/egoist/mygo/ui"
)

// Seconds from the start of the opening at which each part begins.
const (
	peekAt   = .3  // Hearthling rises behind the cold pit.
	duckAt   = 1.1 // It gathers itself.
	leapAt   = 1.32
	diveAt   = 1.84 // It is inside the logs.
	fireAt   = 2.02 // The fire catches and lights the room.
	outAt    = 2.2  // It leaves the fire with a somersault.
	landAt   = 2.8
	inviteAt = 3.1  // It waves.
	pushAt   = 4.25 // The firelight swells and opens into the window.
	hopAt    = 4.6  // It hops over to the window.
	doneAt   = 5.4
	// End leaves time for the last landing to settle.
	End = doneAt + .4
)

// Places in the painting, in its pixels.
var (
	seat     = ui.Point{X: 592, Y: 588}
	pit      = ui.Point{X: 812, Y: 585}
	seatSize = float32(232)
)

// actorPlace is what hides Hearthling.
type actorPlace uint8

const (
	actorHidden actorPlace = iota
	actorBehind            // The stones and logs of the pit.
	actorFront
	actorOver // Nothing: it stands above the painting, on its way out.
)

func clamp(v float32) float32     { return min(1, max(0, v)) }
func mix(a, b, t float32) float32 { return a + (b-a)*t }
func sin(v float32) float32       { return float32(math.Sin(float64(v))) }
func ease(t, start, end float32) float32 {
	x := clamp((t - start) / (end - start))
	return x * x * (3 - 2*x)
}

// beat eases in, holds, then eases out.
func beat(t, start, in, out, end float32) float32 { return ease(t, start, in) - ease(t, out, end) }

// spring goes from 0 to 1 and a little past it before it settles.
func spring(t, frequency, damping float32) float32 {
	if t <= 0 {
		return 0
	}
	return 1 - float32(math.Exp(float64(-damping*t))*math.Cos(math.Pi*float64(frequency*t)))
}

// actor poses Hearthling at t. The figure is in the painting's pixels. Landing
// is where the last hop ends, in the same pixels, as its feet and its height.
func actor(t float32, landing ui.Point, height float32) (assets.HearthlingFigure, actorPlace) {
	f := assets.HearthlingFigure{Clock: t + 1.2, Height: seatSize, Warm: 1 - ease(t, pushAt, pushAt+.5)}
	switch {
	case t < diveAt:
		const ground = 600
		f.Foot.X = pit.X
		up := .80*ease(t, peekAt, peekAt+.3) - .24*beat(t, duckAt, duckAt+.17, leapAt-.02, leapAt+.08)
		f.Foot.Y = ground + (1-up)*seatSize*.95
		f.Look = 34*beat(t, .62, .72, .84, .94) - 46*beat(t, .88, .98, 1.06, 1.16)
		f.Blink = beat(t, .6, .64, .655, .7) + beat(t, .86, .89, .9, .95)
		f.GazeY = 22 * beat(t, 1.1, 1.2, 1.4, 1.5)
		f.Stretch = -.12 * beat(t, duckAt, duckAt+.16, leapAt-.02, leapAt+.06)
		if t > leapAt {
			u := (t - leapAt) / (diveAt - leapAt)
			f.Foot.Y = mix(ground+(1-.56)*seatSize*.95, ground+seatSize*1.05, u) - 4*u*(1-u)*300
			f.Stretch = .16*beat(u, 0, .2, .3, .5) + .1*ease(u, .6, 1)
			f.Arms = 120 * beat(u, .05, .3, .75, 1)
			f.Smile = beat(u, .2, .35, .8, 1)
			f.Angle = 8 * sin(u*math.Pi)
			f.Flame = 70*beat(u, .1, .3, .4, .55) - 60*ease(u, .6, 1)
		}
		return f, actorBehind
	case t < outAt:
		return f, actorHidden
	case t < pushAt:
		u, landed := clamp((t-outAt)/(landAt-outAt)), t-landAt
		f.Foot = ui.Point{X: mix(pit.X-8, seat.X, u), Y: mix(pit.Y, seat.Y, u) - 4*u*(1-u)*170}
		f.Height = seatSize * mix(.4, 1, ease(u, 0, .25))
		if landed <= 0 {
			f.Stretch = .12 * beat(u, .02, .2, .3, .6)
			f.Arms = 95 * beat(u, .05, .3, .8, 1)
			f.Angle = -360 * ease(u, .08, .9)
			// The somersault turns around the body, not the feet.
			angle, middle := float64(f.Angle)*math.Pi/180, f.Height*.42
			f.Foot.X -= float32(math.Sin(angle)) * middle
			f.Foot.Y += float32(math.Cos(angle)-1) * middle
			if u < .1 {
				return f, actorBehind
			}
			return f, actorFront
		}
	}
	landed := t - landAt
	f.Stretch = -.17*beat(landed, 0, .07, .09, .24) + .05*beat(landed, .2, .29, .31, .42)
	f.Flame = -30 * beat(landed, 0, .08, .1, .3)
	f.Look = 34 * beat(t, 2.92, 3.02, 3.12, 3.26)
	f.Smile = beat(t, inviteAt+.02, inviteAt+.2, pushAt+.1, pushAt+.3)
	invite := beat(t, inviteAt, inviteAt+.22, pushAt-.02, pushAt+.2)
	// The arm does the waving. The body only sways, without changing its width.
	turn := (t - inviteAt) * 2 * math.Pi
	f.Wave, f.Swing, f.Calm = invite, 17*sin(turn*2.1)*invite, invite
	f.Angle = 3 * sin(turn*1.05) * invite
	f.GazeY = 10 * invite
	if t < pushAt {
		return f, actorFront
	}

	// The last hop, from the seat onto the window's first page.
	u := clamp((t - hopAt) / (doneAt - .1 - hopAt))
	across := 1 - 2*(1-u)*(1-u)
	if u < .5 {
		across = 2 * u * u
	}
	f.Foot = ui.Point{X: mix(seat.X, landing.X, across), Y: mix(seat.Y, landing.Y, u) - 4*u*(1-u)*163}
	f.Height = mix(seatSize, height, ease(u, 0, .9))
	f.Arms = 90 * beat(u, .08, .3, .8, 1)
	f.Angle += 10 * sin(u*math.Pi)
	settled := t - (doneAt - .1)
	// The page's own Hearthling goes on from the resting pose.
	f.Rest = ease(t, doneAt-.1, End-.05)
	f.Stretch = -.14*beat(t, hopAt-.16, hopAt-.04, hopAt-.02, hopAt+.05) + .12*beat(u, .02, .2, .4, .7) -
		.15*beat(settled, 0, .06, .08, .2) + .04*beat(settled, .18, .25, .28, .4)
	return f, actorOver
}
