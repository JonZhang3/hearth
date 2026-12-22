package assets

import "github.com/egoist/mygo/ui"

type hearthlingDesk struct {
	out, raise, strike, tap float32
}

// A stroke starts with the near paw drawn back. The weight lands as the
// paws switch, then the whole figure rebounds with both paws on the keys.
func (s *HearthlingState) desk(typing float32) hearthlingDesk {
	d := hearthlingDesk{out: smoothstep(s.deskOut, 0, 1)}
	if d.out == 0 || typing == 0 {
		return d
	}
	t := s.keystrokes
	switch {
	case t < 1.6:
		t *= 3 / float32(1.6)
	case t >= 1.9 && t < 4.1:
		t = (t - 1.9) * 4 / 2.2
	default:
		return d
	}
	t -= float32(int(t))
	d.raise = beat(t, 0, .16, .26, .49) * typing
	d.strike = beat(t, .26, .49, .56, .84) * typing
	d.tap = beat(t, .71, .84, .89, 1) * typing
	return d
}

func hearthlingMix(a, b ui.Point, t float32) ui.Point {
	return ui.Point{X: a.X + (b.X-a.X)*t, Y: a.Y + (b.Y-a.Y)*t}
}

// The laptop opens to the right, 309 by 208 against the 587-unit seated pose.
// Only the entrance moves the keyboard.
func (d hearthlingDesk) paint(p *ui.Painter, path *ui.Path, at func(float32, float32) ui.Point) {
	place := func(x, y float32) ui.Point { return at(130+(x-130)*d.out, y*d.out) }
	move := func(x, y float32) { q := place(x, y); path.Reset().MoveTo(q.X, q.Y) }
	line := func(x, y float32) { q := place(x, y); path.LineTo(q.X, q.Y) }
	round := func(x, y, u, v float32) { a, b := place(x, y), place(u, v); path.QuadTo(a.X, a.Y, b.X, b.Y) }
	// The front lip, with the deck on it.
	move(-1, -26)
	line(-1, -15)
	round(0, -2, 17, -2)
	line(172, 0)
	line(205, -30)
	line(180, -60)
	p.FillPathGradient(path.Close(), hearthlingBase)
	move(8, -35)
	round(-7, -22, 14, -21)
	line(170, -20)
	round(178, -20, 182, -30)
	line(200, -79)
	line(86, -79)
	round(79, -79, 72, -75)
	p.FillPath(path.Close(), ui.Hex("#dfe8f7"))
	// Rows recede to the right. Batch all keys of one color; each shows its
	// darker front below.
	for _, front := range []float32{2.6, 0} {
		path.Reset()
		for _, y := range []float32{-65, -54.5, -44, -33} {
			for col := range 4 {
				x := 28 + 1.65*(-33-y) + 35*float32(col)
				a := place(x-front, y+front)
				path.MoveTo(a.X, a.Y)
				line(x+29+front/2, y+front)
				line(x+42+front, y-7.5)
				line(x+13-front/2, y-7.5)
				path.Close()
			}
		}
		color := ui.Hex("#6f89bd")
		if front == 0 {
			color = ui.Hex("#f4f8ff")
		}
		p.FillPath(path, color)
	}
	// From the screen outward: its frame, the lit bezel, the edge, the back.
	move(169, -31)
	line(213, -150)
	round(216, -158, 224, -163)
	line(284, -199)
	line(290, -190)
	line(190, -30)
	p.FillPath(path.Close(), ui.Hex("#94b2e0"))
	move(174, -31)
	line(219, -150)
	round(222, -157, 229, -161)
	line(290, -203)
	round(300, -211, 307, -203)
	line(245, -150)
	line(190, -20)
	p.FillPath(path.Close(), ui.Hex("#e9f3ff"))
	move(170, -20)
	round(179, -21, 183, -31)
	line(231, -146)
	round(234, -154, 243, -159)
	line(300, -199)
	line(250, -140)
	line(200, -8)
	line(172, 0)
	p.FillPath(path.Close(), ui.Hex("#8ba1cf"))
	move(172, 0)
	round(187, -4, 191, -17)
	line(240, -145)
	round(243, -155, 252, -161)
	line(305, -203)
	round(311, -204, 308, -194)
	line(259, -62)
	round(254, -48, 243, -40)
	line(205, -12)
	round(188, 0, 172, 0)
	p.FillPathGradient(path.Close(), hearthlingLid)
}

var hearthlingBase = ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
	{Color: ui.Hex("#8299cb"), At: .5}, {Color: ui.Hex("#5a6b99"), At: 1},
}}
var hearthlingLid = ui.LinearGradient{Angle: 160, Stops: []ui.GradientStop{
	{Color: ui.Hex("#6a80b3"), At: 0}, {Color: ui.Hex("#43557f"), At: 1},
}}
