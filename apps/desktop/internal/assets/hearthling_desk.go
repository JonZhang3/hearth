package assets

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// hearthlingDesk is the laptop it types on while it works, standing on the
// ground beside it. Side is -1 on the left and 1 on the right; out is 0 while
// the laptop is still behind the ground line and 1 when it stands there.
type hearthlingDesk struct {
	side, out float32
	taps      [2]float32 // How far each hand is lifted off the keys.
	glow      float32
}

// desk reports the laptop now. Its hands type in bursts while typing is 1.
func (s *HearthlingState) desk(typing float32) hearthlingDesk {
	d := hearthlingDesk{side: s.deskSide, out: s.deskOut}
	burst := smoothstep(float32(math.Sin(s.clock*1.3)), -.95, -.75) * typing
	for i := range d.taps {
		d.taps[i] = burst * float32(math.Abs(math.Sin((s.clock*1.7+.5*float64(i))*math.Pi)))
	}
	d.glow = .8 + .2*float32(math.Sin(s.clock*2.1))*typing
	return d
}

// hearthlingBend curves the body from the feet up, so that its head goes over
// by angle, in radians. It takes and returns artwork coordinates.
func hearthlingBend(x, y, angle float32) (float32, float32) {
	if angle > -.001 && angle < .001 {
		return x, y
	}
	const spine = 620
	dx, height := x-385.5, 963-y
	along := min(max(height, 0), spine)
	sin, cos := math.Sincos(float64(angle * along / spine))
	s, c := float32(sin), float32(cos)
	radius := spine / angle
	// Past the spine and below the feet, the body goes on straight.
	rest := height - along
	return 385.5 + radius*(1-c) + rest*s + dx*c, 963 - radius*s - rest*c + dx*s
}

// paint draws the laptop from the side, its lid toward the outside. The point
// function places artwork coordinates that do not bend with the body.
func (d hearthlingDesk) paint(p *ui.Painter, path *ui.Path, at func(x, y float32) ui.Point, scale float32) {
	place := func(x, y float32) ui.Point { return at(385.5+d.side*x, y+(1-d.out)*330) }
	line := func(a, b ui.Point, width float32, color ui.Color) {
		path.Reset()
		path.MoveTo(a.X, a.Y)
		path.LineTo(b.X, b.Y)
		p.StrokePath(path, width*scale, color)
		path.Reset()
		p.FillPath(path.Circle(a.X, a.Y, width*scale/2).Circle(b.X, b.Y, width*scale/2), color)
	}
	hinge, top := place(545, 942), place(628, 690)
	line(place(300, 942), hinge, 34, hearthlingLaptop)
	line(hinge, top, 30, hearthlingLaptop)
	line(place(532, 900), place(598, 700), 13, hearthlingScreen.Alpha(d.glow))
}

// paintHands draws both arms from the body to the keys, in front of it.
func (d hearthlingDesk) paintHands(p *ui.Painter, path *ui.Path, at, body func(x, y float32) ui.Point, scale float32) {
	// The arms come out as the laptop does.
	grown := smoothstep(d.out, .15, .6)
	if grown <= 0 {
		return
	}
	for i, reach := range []float32{455, 372} {
		shoulder := body(385.5+d.side*[]float32{215, 120}[i], []float32{715, 745}[i])
		hand := at(385.5+d.side*reach, 900-72*d.taps[i])
		hand.X = shoulder.X + (hand.X-shoulder.X)*grown
		hand.Y = shoulder.Y + (hand.Y-shoulder.Y)*grown
		path.Reset()
		path.MoveTo(shoulder.X, shoulder.Y)
		path.QuadTo((shoulder.X+hand.X)/2, min(shoulder.Y, hand.Y)+12*scale, hand.X, hand.Y)
		p.StrokePath(path, 62*grown*scale, hearthlingArm)
		path.Reset()
		p.FillPath(path.Circle(hand.X, hand.Y, 36*grown*scale), hearthlingArm)
	}
}

var (
	hearthlingLaptop = ui.Hex("#8f8c94")
	hearthlingScreen = ui.Hex("#fef3ea")
	hearthlingArm    = ui.Hex("#8c4441")
)
