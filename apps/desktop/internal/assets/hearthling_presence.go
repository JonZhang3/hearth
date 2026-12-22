package assets

import "time"

type hearthlingAct uint8

const (
	hearthlingStill hearthlingAct = iota
	hearthlingDuck                // Drops behind the ground line.
	hearthlingRise                // Comes straight back up.
	hearthlingGreet               // Peeks over the ground line, blinks, then hops up.
)

const (
	// The Composer leaves within this time and moves the ground as it goes.
	hearthlingDuckTime = 150 * time.Millisecond
	hearthlingRiseTime = 200 * time.Millisecond
	// The closing menu is mostly gone by then.
	hearthlingRiseWait  = 80 * time.Millisecond
	hearthlingGreetTime = 400 * time.Millisecond
	// The request leaves first, then the Composer comes in under the companion.
	hearthlingGreetWait = 250 * time.Millisecond
)

// HearthlingPresence plays how the companion leaves and comes back. The zero
// value takes its first state without moving.
type HearthlingPresence struct {
	ready, shown, greets bool
	act                  hearthlingAct
	started              time.Time
	from                 hearthlingMotion
}

// Arrive makes a companion not presented yet greet when it is first shown.
func (s *HearthlingPresence) Arrive() {
	if !s.ready {
		s.ready, s.greets = true, true
	}
}

// Present shows or hides the companion. It greets after a request, and only
// rises after anything shorter. A change on the way continues from its place.
func (s *HearthlingPresence) Present(now time.Time, shown, request, reduced bool) {
	if !s.ready || reduced {
		s.ready, s.shown, s.greets, s.act = true, shown, request, hearthlingStill
		return
	}
	if shown == s.shown {
		s.greets = s.greets || request
		return
	}
	s.from, _ = s.motion(now)
	s.shown = shown
	hidden := s.from.rise <= 0
	switch {
	case !shown:
		s.act, s.greets = hearthlingDuck, request || s.greets && hidden
	case hidden && s.greets:
		s.act, s.greets, now = hearthlingGreet, false, now.Add(hearthlingGreetWait)
	case hidden:
		s.act, now = hearthlingRise, now.Add(hearthlingRiseWait)
	default:
		s.act, s.greets = hearthlingRise, false
	}
	s.started = now
}

// motion reports the motion at now, and whether it still moves.
func (s *HearthlingPresence) motion(now time.Time) (hearthlingMotion, bool) {
	rest := hearthlingMotion{}
	if s.shown {
		rest.rise = 1
	}
	elapsed := max(0, now.Sub(s.started))
	t := float32(elapsed.Seconds() * 1000)
	// What a cut-off motion left over eases out while the next one starts.
	m, left := s.from, 1-smoothstep(t, 0, 70)
	for _, v := range m.fields() {
		if v != &m.rise {
			*v *= left
		}
	}
	switch s.act {
	case hearthlingDuck:
		if elapsed >= hearthlingDuckTime {
			return rest, false
		}
		drop := min(1, max(0, (t-40)/110))
		m.rise *= 1 - drop*drop
		m.stretch += .14*smoothstep(t, 60, 130) - .1*beat(t, 0, 40, 45, 85)
		m.flame -= 60 * smoothstep(t, 50, 140)
		m.blink = max(m.blink, .8*smoothstep(t, 0, 40))
	case hearthlingRise:
		if elapsed >= hearthlingRiseTime {
			return rest, false
		}
		x := t/200 - 1
		m.rise += (1 - m.rise) * (1 + 2*x*x*x + x*x)
		m.stretch += .06 * beat(t, 0, 60, 80, 170)
		m.flame += 35 * beat(t, 0, 50, 80, 180)
	case hearthlingGreet:
		if elapsed >= hearthlingGreetTime {
			return rest, false
		}
		// Peek until the eyes clear the line, hop a little too high, land.
		m.rise = .66*smoothstep(t, 0, 80) + .42*smoothstep(t, 140, 270) - .08*smoothstep(t, 270, 335)
		m.stretch += .12*beat(t, 140, 200, 220, 310) - .1*beat(t, 310, 345, 350, 400)
		m.flame += 25*beat(t, 0, 40, 60, 120) + 45*beat(t, 140, 190, 220, 300) - 30*beat(t, 300, 340, 350, 400)
		m.arms += 45 * beat(t, 150, 230, 290, 390)
		m.blink = max(m.blink, beat(t, 75, 105, 112, 145))
	default:
		return rest, false
	}
	return m, true
}
