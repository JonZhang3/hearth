package assets

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// Blend corresponding points, so each contact pose can be held or reversed
// without switching silhouettes.
func (k *hearthlingKey) blend(other *hearthlingKey, t float32) {
	if t <= 0 {
		return
	}
	if t >= 1 {
		*k = *other
		return
	}
	mix := func(v *float32, to float32) { *v += (to - *v) * t }
	shape := func(s, to *hearthlingShape) {
		for i := range s {
			mix(&s[i][0], to[i][0])
			mix(&s[i][1], to[i][1])
		}
	}
	for i := range k.outline {
		for j, v := range other.outline[i] {
			mix(&k.outline[i][j], v)
		}
	}
	for i := range 2 {
		for j, v := range other.eyes[i] {
			mix(&k.eyes[i][j], v)
		}
		for j, v := range other.paws[i] {
			mix(&k.paws[i][j], v)
		}
		shape(&k.arms[i], &other.arms[i])
	}
	shape(&k.back, &other.back)
	mix(&k.foot, other.foot)
}

func (s hearthlingPose) posture(d hearthlingDesk) (k hearthlingKey, weight float32) {
	// Both paws reach the edge before the head dips between them.
	weight = s.bowed + (1-s.bowed)*d.out
	if weight == 0 {
		return
	}
	if s.bowed > 0 {
		k = hearthlingBrace
		k.blend(&hearthlingPeer, s.peek)
	}
	if d.out > 0 {
		work := hearthlingRebound
		if motion := d.raise + d.strike; motion > 0 {
			stroke := hearthlingRaise
			stroke.blend(&hearthlingStrike, d.strike/motion)
			work.blend(&stroke, motion)
		}
		// What only the rim needs fades by its size, not by moving away.
		work.paws, work.back = k.paws, k.back
		k.foot = work.foot
		k.blend(&work, d.out/weight)
	}
	// Let the crest breathe without moving the supporting paws.
	for i := 1; i <= 9; i++ {
		offset := s.flame
		if i >= 7 {
			offset = s.tip
		}
		for j := 0; j < 6; j += 2 {
			v := &k.outline[i]
			height := smoothstep(-v[j+1], 300, 575)
			v[j] += .28 * height * offset.X
			v[j+1] += height * (.36*offset.Y - .4*s.lift)
		}
	}
	return
}

// hearthlingPair brings two points of opposite sides to mirror each other about
// x as front goes to 1.
func hearthlingPair(a, b *ui.Point, x, front float32) {
	t := front / 2
	*a, *b = ui.Point{X: a.X + (2*x-b.X-a.X)*t, Y: a.Y + (b.Y-a.Y)*t},
		ui.Point{X: b.X + (2*x-a.X-b.X)*t, Y: b.Y + (a.Y-b.Y)*t}
}

// hearthlingFront turns the outline to the front. The round body evens out its
// sides, and the flat flame turns on its axis until only its edge shows.
func hearthlingFront(o *[22][3]ui.Point, x, front float32) {
	if front == 0 {
		return
	}
	// Reversed, the points of the body run from one temple to the other.
	hearthlingPair(&o[0][2], &o[9][2], x, front)
	hearthlingPair(&o[1][0], &o[9][1], x, front)
	at := func(i int) *ui.Point { return &o[(10+i/3)%22][i%3] }
	const points = 13*3 - 1 // From the right temple to the left one.
	for i := range points / 2 {
		hearthlingPair(at(i), at(points-1-i), x, front)
	}
	// Its two shoulders end up at one height.
	for _, pair := range [][2]*ui.Point{{&o[1][1], &o[9][0]}, {&o[1][2], &o[8][2]}} {
		a, b := pair[0], pair[1]
		a.Y, b.Y = a.Y+(b.Y-a.Y)*front/2, b.Y+(a.Y-b.Y)*front/2
	}
	// Never quite edge-on, the flame does not thin out to a needle.
	edge := min(front, .88)
	for i := 1; i <= 9; i++ {
		for j := range 3 {
			if i == 1 && j == 0 || i == 9 && j > 0 {
				continue
			}
			o[i][j].X += (x - o[i][j].X) * edge
		}
	}
}

// face evens out the limbs and the slant of the eyes in the same way.
func (k *hearthlingKey) face(front float32) {
	if front == 0 {
		return
	}
	t := front / 2
	pair := func(a, b *float32, sign float32) { *a, *b = *a+(sign**b-*a)*t, *b+(sign**a-*b)*t }
	pair(&k.eyes[0][2], &k.eyes[1][2], -1)
	for j := range k.paws[0] {
		sign := float32(1)
		if j == 0 {
			sign = -1
		}
		pair(&k.paws[0][j], &k.paws[1][j], sign)
	}
	for j := range k.arms[0] {
		pair(&k.arms[0][j][0], &k.arms[1][j][0], -1)
		pair(&k.arms[0][j][1], &k.arms[1][j][1], 1)
	}
}

type hearthlingArt struct {
	p         *ui.Painter
	path      *ui.Path
	at, floor func(float32, float32) ui.Point
	scale     float32
	flip      float32 // -1 when it faces left.
}

// smooth outlines the shape, moved by dx and dy units.
func (a hearthlingArt) smooth(points *[12]ui.Point, dx, dy float32) *ui.Path {
	dx, dy = a.flip*dx*a.scale, dy*a.scale
	n := len(points)
	a.path.Reset().MoveTo(points[0].X+dx, points[0].Y+dy)
	for i := range points {
		before, from, to, after := points[(i+n-1)%n], points[i], points[(i+1)%n], points[(i+2)%n]
		a.path.CubeTo(from.X+(to.X-before.X)/6+dx, from.Y+(to.Y-before.Y)/6+dy,
			to.X-(after.X-from.X)/6+dx, to.Y-(after.Y-from.Y)/6+dy, to.X+dx, to.Y+dy)
	}
	return a.path.Close()
}

func (a hearthlingArt) oval(center ui.Point, rx, ry float32) *ui.Path {
	x, y := center.X, center.Y
	rx *= a.scale
	ry *= a.scale
	path := a.path.Reset().MoveTo(x-rx, y)
	path.CubeTo(x-rx, y-.552*ry, x-.552*rx, y-ry, x, y-ry)
	path.CubeTo(x+.552*rx, y-ry, x+rx, y-.552*ry, x+rx, y)
	path.CubeTo(x+rx, y+.552*ry, x+.552*rx, y+ry, x, y+ry)
	path.CubeTo(x-.552*rx, y+ry, x-rx, y+.552*ry, x-rx, y)
	return path.Close()
}

// ball paints a foot or a paw with light on its upper rim. Show fades it in.
func (a hearthlingArt) ball(center ui.Point, rx, ry, show float32) {
	a.p.FillPath(a.oval(center, rx, ry), hearthlingRim.Alpha(show))
	center.Y += 2 * a.scale
	a.p.FillPathGradient(a.oval(center, max(0, rx-3), max(0, ry-2)), ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
		{Color: ui.Hex("#744040").Alpha(show), At: 0}, {Color: ui.Hex("#5d3233").Alpha(show), At: 1},
	}})
}

// The haunch and feet stay behind the face while it leans over the rim. They
// start where the standing feet are, and go back there while it turns.
func (a hearthlingArt) haunch(k *hearthlingKey, bow, side float32) {
	if bow <= 0 {
		return
	}
	bow *= side
	var points [12]ui.Point
	for i, v := range k.back {
		from := hearthlingStance[i]
		points[i] = a.at(from[0]+(v[0]-from[0])*bow, from[1]+(v[1]-from[1])*bow)
	}
	a.p.FillPathGradient(a.smooth(&points, 0, 0), hearthlingBack)
	from, to := a.at(30-10*bow, -30), a.at(105-19*bow, 0)
	a.p.Fill(ui.Rect{X: min(from.X, to.X), Y: from.Y, W: max(from.X, to.X) - min(from.X, to.X), H: to.Y - from.Y}, hearthlingSole, (22-13*bow)*a.scale)
}

// hearthlingStance is the haunch folded into the left foot of the standing body.
var hearthlingStance = hearthlingShape{
	{-30, -200}, {-60, -200}, {-100, -180}, {-105, -160}, {-105, -140}, {-105, -99},
	{-105, -64}, {-105, -39}, {-106, -20}, {-90, -4}, {-55, -2}, {-32, -40},
}

func (a hearthlingArt) limbs(k *hearthlingKey, weight, bow float32, d hearthlingDesk) {
	if d.out > 0 {
		a.ball(a.at(k.foot, -25-15*d.out), 24+19*d.out, 24+17*d.out, smoothstep(d.out, 0, .3))
		d.paint(a.p, a.path, a.floor)
	}
	show := smoothstep(weight, .15, .6)
	for i := range k.arms {
		// Arms and paws come out of the body as the standing arms go in.
		side := float32(i*2 - 1)
		var points [12]ui.Point
		for j, v := range k.arms[i] {
			points[j] = hearthlingMix(a.at(side*110, -140), a.at(v[0], v[1]), weight)
		}
		a.sleeve(&points, i == 0, show)
		if bow > 0 {
			v := k.paws[i]
			a.ball(hearthlingMix(a.at(side*100, -60), a.floor(v[0], v[1]), bow), v[2]*bow, v[3]*bow, show)
		}
	}
	if d.tap > 0 {
		for i, v := range hearthlingTaps {
			b, c, e := a.at(v[0], v[1]), a.at(v[2], v[3]), a.at(v[4], v[5])
			a.path.Reset().MoveTo(b.X, b.Y).QuadTo(c.X, c.Y, e.X, e.Y)
			color := ui.RGB(254, 243, 234)
			if i >= 2 {
				color = ui.Hex("#96625e")
			}
			a.p.StrokePath(a.path, 6*a.scale, color.Alpha(d.tap*d.out))
		}
	}
}

// sleeve paints an arm that grows out of the body: it has the body's color at
// the shoulder. Light falls on the edge away from the body, and the near arm
// shades the chest under it.
func (a hearthlingArt) sleeve(points *[12]ui.Point, near bool, show float32) {
	dx, dy := points[5].X-points[0].X, points[5].Y-points[0].Y
	angle := float32(math.Atan2(float64(dx), float64(-dy)) * 180 / math.Pi)
	fill := func(x, y float32, shoulder, arm, paw ui.Color) {
		a.p.FillPathGradient(a.smooth(points, x, y), ui.LinearGradient{Angle: angle, Stops: []ui.GradientStop{
			{Color: shoulder.Alpha(show), At: .04}, {Color: arm.Alpha(show), At: .4}, {Color: paw.Alpha(show), At: 1},
		}})
	}
	body, light, dark := ui.Hex("#7a4240"), ui.Hex("#7c4442"), ui.Hex("#6a3b3b")
	if near {
		// Clear, as it crosses more of the body's own gradient.
		body = body.Alpha(0)
		shade := ui.Hex("#4a2628").Alpha(.35)
		fill(-3, 6, shade.Alpha(0), shade, shade)
	}
	fill(1.5, -2, body, hearthlingRim, hearthlingRim)
	fill(-1.5, 2, body, light, dark)
}

// The marks beside the paws: outer and inner, on the near and the far side.
var hearthlingTaps = [4][6]float32{
	{-43, -127, -36, -146, -19, -150}, {-30, -116, -24, -135, -8, -140},
	{170, -153, 185, -150, 191, -132}, {160, -141, 175, -138, 181, -121},
}

var hearthlingRim = ui.Hex("#a4625c")
var hearthlingSole = ui.Hex("#613637")
var hearthlingBack = ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
	{Color: ui.Hex("#a44240"), At: 0}, {Color: ui.Hex("#743e3d"), At: .38}, {Color: ui.Hex("#603434"), At: 1},
}}
