package assets

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// HearthlingFigure is one frame of the companion for a scene that directs it,
// such as the opening animation. HearthlingState directs itself instead.
type HearthlingFigure struct {
	Foot   ui.Point // Where the feet meet the ground.
	Height float32  // Of the 192 × 208 design frame, as in HearthlingView.
	Angle  float32  // Clockwise around the feet, in degrees.
	Clock  float32  // Seconds of the quiet idle motion, which repeats after 10.
	Calm   float32  // How far the belly's breathing is held back, from 0 to 1.
	Rest   float32  // How far all of the idle motion has stopped, from 0 to 1.

	Stretch, Arms, Flame float32
	Look, GazeY          float32
	Smile, Blink         float32

	// Wave raises the left arm, from 0 to 1, and Swing turns it around the
	// shoulder by degrees. The body keeps its shape.
	Wave, Swing float32
	// Warm blends from the interface's colors to those of firelight.
	Warm float32
}

// Paint draws the figure.
func (f HearthlingFigure) Paint(p *ui.Painter) {
	phase := float64(f.Clock) * 2 * math.Pi / 10
	wave := func(cycles float64) float32 { return (1 - f.Rest) * float32(math.Sin(cycles*phase)) }
	breath := wave(3) + .12*wave(6)
	arm := 8 * (1 - f.Rest) * float32(math.Sin(3*phase-.5))
	pose := hearthlingPose{
		turn: 1, open: 1, lift: 11 * breath, spread: 5 * breath * (1 - f.Calm),
		flame:   ui.Point{X: 22*wave(4) + 9*wave(7) + 3*wave(10), Y: 8*wave(5) + 5*wave(8)},
		tip:     ui.Point{X: 15*wave(5) + 8*wave(9), Y: 10*wave(4) - 10*wave(6)},
		leftArm: arm, rightArm: arm, look: f.Look,
		wave: f.Wave, swing: f.Swing, warm: f.Warm,
	}
	motion := hearthlingMotion{
		rise: 1, stretch: f.Stretch, flame: f.Flame, arms: f.Arms,
		smile: f.Smile, blink: f.Blink, gaze: ui.Point{Y: f.GazeY},
	}
	pose.add(motion)
	unit := f.Height / 208
	bounds := ui.Rect{X: f.Foot.X - 96*unit, Y: f.Foot.Y - 188*unit, W: 192 * unit, H: 208 * unit}
	p.Transform(ui.Rotation(f.Angle), f.Foot.X, f.Foot.Y, func() {
		var path ui.Path
		pose.paint(p, &path, bounds, motion, hearthlingDesk{})
	})
}

// limb draws the raised arm from inside the shoulder to its rounded paw. It
// turns at the shoulder, so a wave never widens the body, whose bounds place
// the gradient that both share.
func (s hearthlingPose) limb(p *ui.Painter, path *ui.Path, body ui.Rect, gradient ui.LinearGradient, face func(x, y float32) ui.Point) {
	const shoulderX, shoulderY = 172, 672
	sin, cos := math.Sincos(float64(139+85*s.wave+s.swing) * math.Pi / 180)
	dx, dy, length := float32(cos), float32(sin), 108+84*s.wave
	// along runs from the shoulder to the paw and across turns clockwise from it.
	at := func(along, across float32) ui.Point {
		return face(shoulderX+dx*along-dy*across, shoulderY+dy*along+dx*across)
	}
	curve := func(a, b, c ui.Point) { path.CubeTo(a.X, a.Y, b.X, b.Y, c.X, c.Y) }
	path.Reset()
	start := at(-30, -52)
	path.MoveTo(start.X, start.Y)
	curve(at(30, -54), at(length*.55, -34), at(length-34, -32))
	curve(at(length+8, -31), at(length+10, 30), at(length-32, 33))
	curve(at(length*.55, 38), at(30, 56), at(-30, 52))
	// Wide enough for a paw beside the body.
	body.X, body.W = body.X-body.W, 3*body.W
	p.ClipPath(path.Close(), func() { p.FillGradient(body, gradient, 0) })
}

// hearthlingWarmed blends the body's gradient toward a more saturated one,
// which sits in the firelight of a painted scene.
func hearthlingWarmed(warm float32) ui.LinearGradient {
	stops := make([]ui.GradientStop, len(hearthlingFirelight))
	for i, to := range hearthlingFirelight {
		from := hearthlingGradient.Stops[i]
		stops[i] = ui.GradientStop{Color: from.Color.Mix(to.Color, warm), At: from.At + (to.At-from.At)*warm}
	}
	return ui.LinearGradient{Angle: hearthlingGradient.Angle, Stops: stops}
}

var hearthlingFirelight = []ui.GradientStop{
	{Color: ui.Hex("#ffcf2e"), At: 0},
	{Color: ui.Hex("#ffaa1e"), At: .15},
	{Color: ui.Hex("#ff7a22"), At: .305},
	{Color: ui.Hex("#f9502a"), At: .42},
	{Color: ui.Hex("#e93a24"), At: .52},
	{Color: ui.Hex("#d42c20"), At: .64},
	{Color: ui.Hex("#bf241d"), At: .78},
	{Color: ui.Hex("#a51d1a"), At: 1},
}
