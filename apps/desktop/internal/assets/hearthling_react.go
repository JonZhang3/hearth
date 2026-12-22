package assets

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

// HearthlingAct is a short reaction played over the idle loop. A later one
// here is not cut off by an earlier one.
type HearthlingAct uint8

const (
	HearthlingNone HearthlingAct = iota
	hearthlingLand
	HearthlingLaugh
	HearthlingStartle
	HearthlingSend
	HearthlingDizzy
	HearthlingFail
	HearthlingCheer
)

var hearthlingActTime = [...]time.Duration{
	hearthlingLand:    320 * time.Millisecond,
	HearthlingLaugh:   800 * time.Millisecond,
	HearthlingStartle: 600 * time.Millisecond,
	HearthlingSend:    540 * time.Millisecond,
	HearthlingDizzy:   1900 * time.Millisecond,
	HearthlingFail:    2600 * time.Millisecond,
	HearthlingCheer:   900 * time.Millisecond,
}

const (
	// hearthlingSleepAfter is how long nothing happens before it falls asleep.
	hearthlingSleepAfter = 3 * time.Minute
	// Its eyes return to the front this long after typing or a pointer move.
	hearthlingWatchTime = 1800 * time.Millisecond
	hearthlingPointTime = 2500 * time.Millisecond
	// hearthlingNear is how close the pointer draws its eyes, in DIPs.
	hearthlingNear = 170
	// hearthlingSleepFrame paces its slow breathing.
	hearthlingSleepFrame = 100 * time.Millisecond
)

// React plays act, unless a more important one is still playing.
func (s *HearthlingState) React(now time.Time, act HearthlingAct) {
	from, acting := s.reaction(now)
	if acting && act < s.act {
		return
	}
	s.act, s.acted, s.actFrom, s.active = act, now, from, now
}

// Pet answers a click: it laughs, and gets dizzy from too many in a row.
func (s *HearthlingState) Pet(now time.Time) {
	if now.Sub(s.petted) > 700*time.Millisecond {
		s.pets = 0
	}
	s.pets, s.petted = s.pets+1, now
	if s.pets >= 4 {
		s.pets = 0
		s.React(now, HearthlingDizzy)
		return
	}
	s.React(now, HearthlingLaugh)
}

// Watch turns its eyes to what is typed at the point, in window DIPs.
func (s *HearthlingState) Watch(now time.Time, at ui.Point) {
	s.wake(now)
	s.watch, s.watched = at, now
}

// Hold lifts it off the ground while it is dragged at velocity, in DIPs per
// second, and lets it land once it is released.
func (s *HearthlingState) Hold(now time.Time, held bool, velocity float32) {
	if s.held && !held {
		s.React(now, hearthlingLand)
	}
	if held {
		s.active = now
	}
	s.held, s.velocity = held, velocity
}

// Stand tells it which side has room for the laptop it works on: -1 is the
// left, 1 the right.
func (s *HearthlingState) Stand(side float32) { s.side = side }

// Continue returns a state for another place that shows the same companion. It
// goes on from here, but a drag stays with the place it began in.
func (s *HearthlingState) Continue() HearthlingState {
	next := *s
	next.held, next.velocity = false, 0
	return next
}

func (s *HearthlingState) wake(now time.Time) {
	if s.sleep > .5 {
		s.React(now, HearthlingStartle)
	}
	s.active = now
}

// HearthlingHit reports whether a point of its box is on the body.
func HearthlingHit(x, y float32, r ui.Rect) bool {
	unit := r.H / 208
	dx, dy := (x-r.X-r.W/2)/(58*unit), (y-r.Y-112*unit)/(82*unit)
	return dx*dx+dy*dy <= 1
}

// approach moves v toward target, covering most of the way in tau seconds.
func approach(v *float32, target, dt, tau float32) {
	*v += (target - *v) * (1 - float32(math.Exp(float64(-dt/tau))))
}

// advance moves what follows time or the pointer on to now.
func (s *HearthlingState) advance(now time.Time, pointer, eyes ui.Point, acting bool) {
	dt := min(.25, max(0, float32(now.Sub(s.painted).Seconds())))
	s.painted = now
	if pointer != s.pointer {
		if !s.pointed.IsZero() {
			s.wake(now)
		}
		s.pointer, s.pointed = pointer, now
	}
	target := func(on bool) float32 {
		if on {
			return 1
		}
		return 0
	}
	approach(&s.busy, target(acting), dt, .05)
	approach(&s.work, target(s.working), dt, .35)
	if asleep := !s.working && !s.held && now.Sub(s.active) > hearthlingSleepAfter; asleep {
		approach(&s.sleep, 1, dt, .9)
	} else {
		approach(&s.sleep, 0, dt, .08)
	}
	s.clock = math.Mod(s.clock+float64(dt*(1+.8*s.work-.65*s.sleep)), 600)

	look, looking := ui.Point{}, true
	toward := func(at ui.Point) (ui.Point, float32) {
		dx, dy := at.X-eyes.X, at.Y-eyes.Y
		d := float32(math.Hypot(float64(dx), float64(dy)))
		return ui.Point{X: 40 * dx / (d + 30), Y: 30 * dy / (d + 30)}, d
	}
	bow, watching := float32(0), s.sleep < .5 && now.Sub(s.watched) < hearthlingWatchTime
	if watching {
		// Bend over the edge toward the text, which is below it.
		bow = 1.2 * min(1, max(-1, (s.watch.X-eyes.X)/50))
	}
	approach(&s.bow, bow, dt, .13)
	approach(&s.bowing, target(watching), dt, .13)
	near, distance := toward(s.pointer)
	switch {
	case s.sleep > .5:
		looking = false
	case watching:
		look, _ = toward(s.watch)
	case now.Sub(s.pointed) < hearthlingPointTime && distance < hearthlingNear:
		look = near
	case s.working && math.Mod(s.clock, 9) > 5.5:
		// A look at the reply being written.
		look = ui.Point{X: -26, Y: -20}
	default:
		looking = false
	}
	approach(&s.gazing, target(looking), dt, .1)
	approach(&s.gaze.X, look.X, dt, .09)
	approach(&s.gaze.Y, look.Y, dt, .09)
}

// follow advances the lift of a drag and the laptop, which also move while the
// loops rest, and reports whether they still do. Settled takes them to the end.
func (s *HearthlingState) follow(now time.Time, settled bool) bool {
	dt := min(.1, max(0, float32(now.Sub(s.followed).Seconds())))
	s.followed = now
	lift, sway := float32(0), float32(0)
	if s.held {
		lift, sway = 1, min(60, max(-60, s.velocity*.08))
	}
	goal := float32(0)
	if s.working && !s.held {
		goal = 1
	}
	if settled {
		s.deskOut, s.deskSide = goal, s.side
		s.lift, s.sway = 0, 0
		return false
	}
	// The laptop goes away on one side before it comes out on the other.
	if s.deskOut == 0 {
		s.deskSide = s.side
	}
	desk := goal
	if s.deskSide != s.side {
		desk = 0
	}
	approach(&s.deskOut, desk, dt, .11)
	if math.Abs(float64(s.deskOut-desk)) < .01 {
		s.deskOut = desk
	}
	approach(&s.lift, lift, dt, .05)
	approach(&s.sway, sway, dt, .08)
	if !s.held && s.lift < .01 {
		s.lift, s.sway = 0, 0
		return s.deskOut != goal
	}
	return true
}

// live lays work, sleep and the gaze over the idle loop.
func (s *HearthlingState) live() hearthlingPose {
	pose := idlePose(float32(math.Mod(s.clock, 10)))
	wave := func(perSecond float64) float32 { return float32(math.Sin(s.clock * perSecond * 2 * math.Pi)) }
	awake := 1 - s.sleep
	// A reaction has the face to itself.
	pose.open = 1 + (pose.open-1)*(1-s.busy)
	pose.blink *= 1 - s.busy
	pose.smile *= 1 - s.busy
	pose.look *= (1 - s.gazing) * awake
	pose.tilt *= (1 - s.gazing) * awake
	pose.lean = pose.lean*(1-.6*s.gazing)*awake + .5*s.gaze.X
	pose.smile *= awake
	pose.gaze = s.gaze
	// Close to the text, its eyes are wide and its arms hang.
	pose.bend, pose.bowed = s.bow, s.bowing
	pose.gaze.Y += 20 * s.bowing
	pose.lift -= 22 * s.bowing
	pose.open *= 1 + .12*s.bowing
	pose.leftArm -= 10 * s.bowing
	pose.rightArm -= 10 * s.bowing

	pose.flame.X += s.work * (12*wave(1.1) + 6*wave(1.9))
	pose.flame.Y -= s.work * (56 + 16*wave(1.6))
	pose.tip.X += s.work * 8 * wave(1.3)
	pose.tip.Y -= s.work * (30 + 11*wave(1.8))

	pose.flame.X *= 1 - .6*s.sleep
	pose.flame.Y += 75 * s.sleep
	pose.tip.Y += 40 * s.sleep
	pose.lift -= 24 * s.sleep
	pose.spread += 8 * s.sleep
	pose.leftArm -= 12 * s.sleep
	pose.rightArm -= 12 * s.sleep
	pose.open = pose.open*awake + .16*s.sleep
	pose.blink = max(pose.blink, s.sleep)
	return pose
}

// reaction reports what the current act adds, and whether it still plays. Its
// rise is above the ground.
func (s *HearthlingState) reaction(now time.Time) (hearthlingMotion, bool) {
	elapsed := max(0, now.Sub(s.acted))
	if s.act == HearthlingNone || elapsed >= hearthlingActTime[s.act] {
		return hearthlingMotion{}, false
	}
	t := float32(elapsed.Seconds() * 1000)
	// What a cut-off act left over eases out while this one starts.
	m := s.actFrom
	left := 1 - smoothstep(t, 0, 90)
	for _, v := range m.fields() {
		*v *= left
	}
	circle := func(period float64) (float32, float32) {
		sin, cos := math.Sincos(float64(t) / period * 2 * math.Pi)
		return float32(cos), float32(sin)
	}
	switch s.act {
	case hearthlingLand:
		m.stretch -= .12 * beat(t, 40, 100, 110, 220)
		m.stretch += .04 * beat(t, 190, 240, 250, 320)
		m.flame -= 28 * beat(t, 40, 110, 120, 280)
	case HearthlingLaugh:
		_, shake := circle(200)
		on := beat(t, 0, 90, 560, 800)
		m.smile += on
		m.stretch += .035 * shake * on
		m.rise += .03 * max(0, shake) * on
		m.arms += 22 * on
	case HearthlingStartle:
		m.stretch += .1*beat(t, 0, 70, 120, 300) - .05*beat(t, 280, 360, 370, 480)
		m.rise += .07 * beat(t, 0, 80, 100, 220)
		m.lean += 38 * beat(t, 0, 90, 220, 560)
		m.flame -= 45 * beat(t, 0, 90, 140, 420)
		m.arms += 34 * beat(t, 0, 90, 180, 460)
		m.blink -= .25 * beat(t, 0, 50, 320, 520)
	case HearthlingSend:
		m.stretch += .13*beat(t, 80, 180, 220, 380) - .08*beat(t, 0, 60, 70, 130)
		m.rise += .05 * beat(t, 100, 190, 210, 330)
		m.arms += 70 * beat(t, 80, 190, 280, 500)
		m.flame -= 60 * beat(t, 90, 200, 240, 480)
		up := beat(t, 80, 200, 400, 540)
		m.gaze.X -= 8 * up
		m.gaze.Y -= 26 * up
	case HearthlingDizzy:
		on := beat(t, 0, 160, 1400, 1900)
		x, y := circle(420)
		m.flameX += 46 * x * on
		m.flame += 26 * y * on
		m.gaze.X += 15 * x * on
		m.gaze.Y += 13 * y * on
		sway, _ := circle(840)
		m.lean += 26 * sway * on
		m.blink += .3 * on
	case HearthlingFail:
		on := beat(t, 0, 380, 2000, 2600)
		m.stretch -= .07 * on
		m.flame += 55 * on
		m.arms -= 18 * on
		m.lean -= 12 * on
		m.gaze.Y += 20 * on
		m.blink += .45 * on
	case HearthlingCheer:
		m.stretch += .08*beat(t, 110, 190, 230, 330) - .09*beat(t, 0, 80, 90, 150) - .08*beat(t, 370, 420, 430, 500)
		m.rise += .16*beat(t, 110, 240, 260, 400) + .09*beat(t, 460, 560, 575, 680)
		m.arms += 60 * beat(t, 100, 220, 580, 800)
		m.flame -= 26 * beat(t, 120, 240, 560, 760)
		m.smile += beat(t, 90, 220, 680, 900)
	}
	return m, true
}

// still is the face held for a reaction while motion is reduced.
func (s *HearthlingState) still() hearthlingMotion {
	switch s.act {
	case HearthlingLaugh, HearthlingCheer:
		return hearthlingMotion{smile: 1}
	case HearthlingFail:
		return hearthlingMotion{blink: .45, gaze: ui.Point{Y: 20}}
	}
	return hearthlingMotion{}
}
