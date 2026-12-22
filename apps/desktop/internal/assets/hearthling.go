package assets

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

// hearthlingSettle is how long the idle loop takes to start from or return
// to the resting pose.
const hearthlingSettle = 400 * time.Millisecond

// HearthlingFeet is where the feet meet the ground, as a share of the height.
const HearthlingFeet = float32(188) / 208

// HearthlingState is the companion's life while its element comes and goes: the
// idle loop's place, what it does now, and what it follows with its eyes.
type HearthlingState struct {
	changed time.Time
	from    float32
	playing bool

	// clock runs the loops in seconds, faster at work and slower asleep.
	clock             float64
	painted, followed time.Time
	working           bool
	work, sleep       float32
	busy              float32   // How far a reaction has taken over the face.
	active            time.Time // The last thing that keeps it awake.

	pointer, watch   ui.Point
	pointed, watched time.Time
	gaze             ui.Point
	gazing           float32

	act     HearthlingAct
	acted   time.Time
	actFrom hearthlingMotion
	petted  time.Time
	pets    int

	held                 bool
	velocity, lift, sway float32

	// bow leans the body toward what is typed, and bowing is how far it has
	// left its other business for that.
	bow, bowing       float32
	side              float32
	deskOut, deskSide float32
}

// HearthlingView is what the companion shows in one build.
type HearthlingView struct {
	Height float32
	// Playing runs the loops. When it stops, the companion eases to the resting
	// pose and asks for no more frames.
	Playing bool
	Working bool
	// Presence is nil where it always stands on the ground; otherwise the caller
	// clips what goes below HearthlingFeet.
	Presence *HearthlingPresence
}

// weight is how far the pose is from resting: 0 at rest, 1 in the full loop.
func (s *HearthlingState) weight(now time.Time) float32 {
	target := float32(0)
	if s.playing {
		target = 1
	}
	return s.from + (target-s.from)*smoothstep(float32(now.Sub(s.changed)), 0, float32(hearthlingSettle))
}

// Render draws the companion in its 192 × 208 design frame. Reduced motion
// keeps the resting pose and only changes the face.
func (s *HearthlingState) Render(c *ui.Context, v HearthlingView) ui.Element {
	now, reduced := c.Now(), c.Preferences().ReduceMotion
	if v.Playing != s.playing {
		s.from = s.weight(now)
		if v.Playing && s.from == 0 {
			s.clock = 0
		}
		s.playing, s.changed, s.active = v.Playing, now, now
	}
	if v.Working != s.working {
		s.working, s.active = v.Working, now
	}
	box := ui.Box(c).Size(v.Height*192/208, v.Height).AccessHidden(true)
	path := ui.Local(box, "outline", func() ui.Path { return ui.Path{} })
	return box.Draw(func(p *ui.Painter, bounds ui.Rect) {
		now := p.Now()
		motion, moving := hearthlingMotion{rise: 1}, false
		if v.Presence != nil {
			motion, moving = v.Presence.motion(now)
		}
		if !moving && motion.rise <= 0 {
			return
		}
		react, acting := s.reaction(now)
		pose, typing := idlePose(0), float32(0)
		if reduced {
			s.follow(now, true)
			if acting {
				react = s.still()
				p.After(hearthlingActTime[s.act] - now.Sub(s.acted))
			}
		} else {
			if weight := s.weight(now); s.playing || weight > 0 {
				// Read while painting, the pointer moves its eyes without a build.
				x, y, _ := box.PointerPosition()
				s.advance(now, ui.Point{X: bounds.X + x, Y: bounds.Y + y},
					ui.Point{X: bounds.X + bounds.W/2, Y: bounds.Y + bounds.H*112/208}, acting)
				pose = s.live().settle(weight)
				typing = weight * (1 - s.bowing)
				if s.playing && s.sleep > .99 {
					p.After(hearthlingSleepFrame)
				} else {
					p.AnimationFrameRate(30)
				}
			}
			if following := s.follow(now, false); following || moving || acting {
				p.AnimationFrameRate(60)
			}
			react.rise += .13 * s.lift
			react.arms += 30 * s.lift
			react.lean += s.sway
			react.blink -= .2 * s.lift
		}
		// A reaction stays on the ground until the companion is back on it.
		react.rise *= min(1, max(0, motion.rise))
		sum := motion
		added := react.fields()
		for i, v := range sum.fields() {
			*v += *added[i]
		}
		desk := s.desk(typing)
		// It leans over the keys and looks at the screen, but for a glance away.
		attend := desk.out * (1 - pose.bowed)
		pose.bend += .3 * desk.side * attend
		pose.gaze.X += 30 * desk.side * attend * (1 - s.gazing)
		pose.gaze.Y += 14 * attend * (1 - s.gazing)
		pose.add(sum)
		pose.paint(p, path, bounds, sum, desk)
	})
}

type hearthlingPose struct {
	lift, lean, spread             float32
	flame, tip                     ui.Point
	leftArm, rightArm              float32
	look, tilt, open, smile, blink float32
	gaze                           ui.Point
	bend, bowed                    float32
}

// hearthlingMotion is laid over the pose. Rise is 1 on the ground and 0 when
// hidden below it; stretch is relative to the height, from the feet.
type hearthlingMotion struct {
	rise, stretch, flame, flameX, arms, lean, smile, blink float32
	gaze                                                   ui.Point
}

func (m *hearthlingMotion) fields() [10]*float32 {
	return [...]*float32{&m.rise, &m.stretch, &m.flame, &m.flameX, &m.arms, &m.lean, &m.smile, &m.blink, &m.gaze.X, &m.gaze.Y}
}

// add gives the pose what a motion moves besides the whole body.
func (s *hearthlingPose) add(m hearthlingMotion) {
	s.lean += m.lean
	s.flame.X += m.lean + m.flameX
	s.flame.Y += m.flame
	s.tip.X += .5*m.lean + .6*m.flameX
	s.tip.Y += .6 * m.flame
	s.leftArm += m.arms
	s.rightArm += m.arms
	smile, blink := min(1, max(0, m.smile)), min(1, m.blink)
	s.open *= (1 - .87*blink) * (1 - .78*smile)
	s.smile, s.blink = max(s.smile, smile), max(s.blink, blink)
	s.gaze.X += m.gaze.X
	s.gaze.Y += m.gaze.Y
}

func smoothstep(t, start, end float32) float32 {
	x := min(1, max(0, (t-start)/(end-start)))
	return x * x * (3 - 2*x)
}

// beat eases in, holds, then eases out.
func beat(t, start, in, out, end float32) float32 {
	return smoothstep(t, start, in) - smoothstep(t, out, end)
}

// The eyes lead the turn; the flame follows the body and settles after it.
func idlePose(t float32) hearthlingPose {
	beat := func(start, in, out, end float32) float32 { return beat(t, start, in, out, end) }
	glance := beat(2.52, 2.72, 4.71, 4.98)
	peek := beat(2.68, 3.27, 4.59, 5.23)
	more := beat(3.68, 3.97, 4.54, 4.99)
	dip := beat(2.55, 2.76, 2.77, 3.02) + .65*beat(3.53, 3.66, 3.69, 3.89)
	rebound := beat(5.04, 5.29, 5.31, 5.71)
	nod := beat(5.87, 6.10, 6.13, 6.4)
	pop := beat(6.1, 6.41, 6.44, 6.96)
	smile := beat(6.13, 6.31, 6.73, 6.96)
	blink := beat(1.35, 1.441, 1.49, 1.61) + beat(4.08, 4.165, 4.20, 4.30) +
		beat(4.36, 4.44, 4.47, 4.58) + beat(8.30, 8.385, 8.427, 8.57)
	flick := beat(2.91, 3.31, 3.4, 3.9) - .6*beat(4.84, 5.32, 5.37, 5.93) + beat(6.28, 6.61, 6.67, 7.11)

	phase := float64(t) * 2 * math.Pi / 10
	wave := func(cycles float64) float32 { return float32(math.Sin(cycles * phase)) }
	breath := wave(3) + .12*wave(6)
	arms := 8*float32(math.Sin(3*phase-.5)+math.Sin(.5)) + 22*pop + 5*rebound + 6*more
	lean := 33*peek + 12*more - 10*rebound
	return hearthlingPose{
		lift: 11*breath + 20*peek - 15*dip - 22*nod + 27*pop + 5*more,
		lean: lean, spread: 5*breath + 12*nod - 8*pop,
		flame: ui.Point{
			X: .92*lean + 22*wave(4) + 9*wave(7) + 3*wave(10) + 17*flick,
			Y: 8*wave(5) + 5*wave(8) - 21*flick + 10*peek,
		},
		tip: ui.Point{
			X: .45*lean + 15*wave(5) + 8*wave(9),
			Y: 10*wave(4) - 10*wave(6) - 11*flick + 10*peek,
		},
		leftArm: arms + 8*peek, rightArm: arms + 18*peek,
		look: 31*glance + 6*more, tilt: 8*peek + 3*more,
		open:  (1 - .87*blink) * (1 - .78*smile) * (1 + .09*glance - .1*nod),
		smile: smile, blink: blink,
	}
}

// settle scales the pose toward rest, where only the eyes' opening is not zero.
func (s hearthlingPose) settle(weight float32) hearthlingPose {
	s.open = 1 + (s.open-1)*weight
	for _, v := range []*float32{
		&s.lift, &s.lean, &s.spread, &s.flame.X, &s.flame.Y, &s.tip.X, &s.tip.Y,
		&s.leftArm, &s.rightArm, &s.look, &s.tilt, &s.smile, &s.blink, &s.gaze.X, &s.gaze.Y, &s.bend, &s.bowed,
	} {
		*v *= weight
	}
	return s
}

func (s hearthlingPose) paint(p *ui.Painter, path *ui.Path, bounds ui.Rect, motion hearthlingMotion, desk hearthlingDesk) {
	// Keep the original artwork's coordinates. Register the foot midpoint
	// (385.5, 963) to (96, 188) regardless of the flame's current extent.
	unit := min(bounds.W/192, bounds.H/208)
	scale := unit * .1875
	ox := bounds.X + bounds.W/2
	oy := bounds.Y + bounds.H/2 + 84*unit + (1-motion.rise)*188*unit
	sx, sy := scale*(1-.5*motion.stretch), scale*(1+motion.stretch)
	at := func(x, y float32) ui.Point {
		x, y = hearthlingBend(x, y, s.bend)
		return ui.Point{X: ox + (x-385.5)*sx, Y: oy + (y-963)*sy}
	}
	// The laptop stays on the ground when the body hops, but hides with it.
	floor := oy + max(0, motion.rise-1)*188*unit
	still := func(x, y float32) ui.Point { return ui.Point{X: ox + (x-385.5)*scale, Y: floor + (y-963)*scale} }
	// The flame keeps rising while the head goes over.
	s.flame.X -= 150 * s.bend
	s.tip.X -= 90 * s.bend
	if desk.out > 0 {
		desk.paint(p, path, still, scale)
	}
	move := func(a ui.Point) { path.MoveTo(a.X, a.Y) }
	curve := func(a, b, c ui.Point) { path.CubeTo(a.X, a.Y, b.X, b.Y, c.X, c.Y) }
	face := func(x, y float32) ui.Point { return at(x+s.lean-(x-385)*.00034*s.lift, y-s.lift) }
	flame := func(x, y, k float32) ui.Point { return at(x+s.lean+k*s.flame.X, y-s.lift+k*s.flame.Y) }
	tip := func(x, y, k float32) ui.Point { return at(x+s.lean+k*s.tip.X, y-s.lift+k*s.tip.Y) }
	belly := func(x, y, k float32) ui.Point {
		out := s.spread
		if x < 385 {
			out = -out
		}
		return at(x+k*(.36*s.lean+out), y-.18*s.lift*k)
	}
	arm := func(x, y, k float32) ui.Point {
		side, lift := float32(1), s.rightArm
		if x < 385 {
			side, lift = -1, s.leftArm
		}
		return at(x+s.lean*(.55-.12*k)+side*(s.spread+.54*lift)*k, y-.55*s.lift-k*lift)
	}

	// One continuous silhouette keeps both flames, arms and feet seamless.
	path.Reset()
	move(face(137, 600))
	curve(face(156, 529), face(181, 495), face(181, 425))
	curve(flame(181, 320, .13), flame(249, 221, .43), flame(350, 183, .57))
	curve(flame(438, 147, .84), flame(518, 168, 1), flame(541, 76, 1))
	curve(flame(581, 151, 1), flame(552, 247, .72), flame(464, 298, .37))
	curve(flame(419, 323, .17), face(389, 344), face(389, 383))
	curve(face(389, 451), face(488, 448), face(489, 388))
	curve(face(489, 364), face(461, 351), face(439, 363))
	curve(tip(458, 317, .21), tip(516, 335, .52), tip(550, 310, .76))
	curve(tip(573, 293, 1), tip(575, 266, 1), tip(562, 243, 1))
	curve(tip(678, 290, 1), face(615, 401), face(615, 480))
	curve(face(615, 519), face(632, 561), face(642, 600))
	curve(face(657, 659), arm(698, 678, 1), arm(698, 721, 1))
	curve(arm(698, 760, 1), arm(669, 772, .76), belly(640, 736, 1))
	curve(belly(652, 815, 1), belly(602, 871, .45), at(534, 909))
	curve(at(539, 946), at(521, 963), at(474, 963))
	curve(at(442, 963), at(428, 957), at(420, 939))
	curve(at(407, 910), at(363, 910), at(350, 939))
	curve(at(343, 957), at(325, 963), at(296, 963))
	curve(at(250, 963), at(232, 947), at(237, 909))
	curve(belly(170, 875, .45), belly(124, 813, 1), belly(135, 736, 1))
	curve(arm(113, 771, .76), arm(77, 761, 1), arm(77, 721, 1))
	curve(arm(77, 678, 1), face(122, 658), face(137, 600))
	p.FillPathGradient(path.Close(), hearthlingGradient)
	if desk.out > 0 {
		desk.paintHands(p, path, still, at, scale)
	}

	path.Reset()
	for _, side := range []float32{-1, 1} {
		cx, cy := 394+74*side+s.lean+s.look+s.gaze.X, 558.5-s.lift-.77*s.look+side*s.tilt+s.gaze.Y
		rx, ry := 24+4*s.smile+.05*s.look, 37.5*s.open
		bend := 12*s.smile - 3*s.blink
		eye := func(x, y float32) ui.Point { return at(cx+x, cy+y+.013*s.tilt*x) }
		move(eye(-rx, bend))
		curve(eye(-rx, bend-.55*ry), eye(-.55*rx, -ry-bend), eye(0, -ry-bend))
		curve(eye(.55*rx, -ry-bend), eye(rx, bend-.55*ry), eye(rx, bend))
		curve(eye(rx, bend+.55*ry), eye(.55*rx, ry-bend), eye(0, ry-bend))
		curve(eye(-.55*rx, ry-bend), eye(-rx, bend+.55*ry), eye(-rx, bend))
		path.Close()
	}
	p.FillPath(path, ui.RGB(254, 243, 234))
}

// The flame's glow runs down into a warm ember body, which stands apart from
// the neutral surfaces of both themes. The feet are a little darker for weight.
var hearthlingGradient = ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
	{Color: ui.Hex("#feb21d"), At: 0},
	{Color: ui.Hex("#fe9727"), At: .15},
	{Color: ui.Hex("#fd6b33"), At: .305},
	{Color: ui.Hex("#f04640"), At: .407},
	{Color: ui.Hex("#c8403f"), At: .5},
	{Color: ui.Hex("#9d4240"), At: .61},
	{Color: ui.Hex("#7e4341"), At: .76},
	{Color: ui.Hex("#6b3a38"), At: 1},
}}
