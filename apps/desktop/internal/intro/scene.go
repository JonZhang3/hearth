// Package intro draws the opening of Hearth's first launch: in a dark room on
// the desktop, Hearthling lights the hearth, waves, and hops into the window
// that opens from the firelight.
package intro

import (
	_ "embed"
	"math"
	"math/rand/v2"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

var (
	//go:embed room-lit.png
	roomLit []byte
	//go:embed room-dark.png
	roomDark []byte
)

const (
	// Swell is when the firelight has grown enough to hide what happens behind it.
	Swell = pushAt + .22
	// Covered is when the opening covers the window, which can show behind it.
	Covered = pushAt + .72
	// Faded is when the light has gone, and the end where Hearthling left with it.
	Faded = Covered + .3

	// The scene's size beside the pixels of its painting, on a display with
	// enough room for it.
	sceneScale = .92
	// The painting was cut to what it shows. These are the cut plates' size.
	roomWidth, roomHeight = 936, 640
)

// roomOrigin is the plates' top left corner in the painting, whose middle is
// roomMiddle.
var roomOrigin, roomMiddle = ui.Point{X: 300, Y: 190}, ui.Point{X: 768, Y: 512}

// Scene holds the decoded painting and what the opening leads to.
type Scene struct {
	lit, dark *ui.Bitmap
	sparks    [60]spark
	embers    [13]spark

	// Window is where the app's window is, in the opening's own, and Surface
	// its background. Without a size, the light only fades away.
	Window  ui.Rect
	Surface ui.Color
	Radius  float32
	// Landing is where Hearthling's feet and height end, in the opening's
	// window. Without a height, it leaves with the light.
	Landing ui.Point
	Height  float32

	puffs     []ui.Rect
	puffsData []float32
}

// spark has a random share of each of the ways a spark can differ.
type spark struct{ delay, life, across, up, phase float32 }

// NewScene decodes the painting.
func NewScene() (*Scene, error) {
	s := &Scene{}
	var err error
	if s.lit, err = ui.DecodeBitmap(roomLit); err != nil {
		return nil, err
	}
	if s.dark, err = ui.DecodeBitmap(roomDark); err != nil {
		return nil, err
	}
	// Every opening throws the same sparks.
	random := rand.New(rand.NewPCG(5, 11))
	for _, list := range [][]spark{s.sparks[:], s.embers[:]} {
		for i := range list {
			list[i] = spark{random.Float32(), random.Float32(), random.Float32() - .5, random.Float32(), random.Float32()}
		}
	}
	return s, nil
}

// view returns the scale and the offset that put the painting in the middle.
func view(r ui.Rect) (scale, x, y float32) {
	scale = min(sceneScale, r.W/(roomWidth+60), r.H/(roomHeight+60))
	return scale, r.X + r.W/2 - roomMiddle.X*scale, r.Y + r.H/2 - roomMiddle.Y*scale
}

// Bounds is the part of r that the room takes, for clicks.
func Bounds(r ui.Rect) ui.Rect {
	scale, x, y := view(r)
	const edge = 40 // Too faint to look like part of the picture.
	return ui.Rect{X: x + (roomOrigin.X+edge)*scale, Y: y + (roomOrigin.Y+edge)*scale, W: (roomWidth - 2*edge) * scale, H: (roomHeight - 2*edge) * scale}
}

// Still draws the lit room with Hearthling in its seat, for people who prefer
// no motion and for displays drawn without a GPU.
func (s *Scene) Still(p *ui.Painter, r ui.Rect) {
	scale, x, y := view(r)
	p.Transform(ui.Scaling(scale, scale).Then(ui.Translation(x, y)), 0, 0, func() {
		room := ui.Rect{X: roomOrigin.X, Y: roomOrigin.Y, W: roomWidth, H: roomHeight}
		p.ImageRegion(s.lit, ui.Rect{W: roomWidth, H: roomHeight}, room, ui.ImageOptions{})
		assets.HearthlingFigure{Foot: seat, Height: seatSize, Warm: 1}.Paint(p)
	})
}

// Paint draws the opening t seconds after its start.
func (s *Scene) Paint(p *ui.Painter, r ui.Rect, t float32) {
	scale, x, y := view(r)
	// The light goes out behind the window that opens.
	fade := 1 - ease(t, Swell, pushAt+.6)
	landing, height := ui.Point{X: (s.Landing.X - x) / scale, Y: (s.Landing.Y - y) / scale}, s.Height/scale
	if s.Height == 0 {
		landing, height = seat, seatSize
	}
	figure, place := actor(t, landing, height)
	painting := ui.Scaling(scale, scale).Then(ui.Translation(x, y))
	if fade > 0 {
		p.Transform(painting, 0, 0, func() { s.paintRoom(p, t, fade, figure, place) })
	}
	over := place == actorOver
	if over && s.Height == 0 && s.Window.W > 0 {
		// It stays on its seat until the light has grown over it.
		over = false
		if t < Covered {
			p.Transform(painting, 0, 0, func() { figure.Paint(p) })
		}
	}
	if t > pushAt {
		s.paintOpening(p, r, ui.Point{X: x + pit.X*scale, Y: y + (pit.Y-30)*scale}, t)
	}
	if over && (s.Height > 0 || t < Swell) {
		p.Transform(painting, 0, 0, func() { figure.Paint(p) })
	}
}

// glow is a round light on the painting.
type glow struct {
	at               ui.Point
	radius, strength float32
	color            ui.Color
}

var firelight, candlelight = ui.RGB(255, 150, 60), ui.RGB(255, 214, 140)

func (s *Scene) paintRoom(p *ui.Painter, t, fade float32, figure assets.HearthlingFigure, place actorPlace) {
	night := ease(t, .05, .45) * (1 - ease(t, fireAt+.25, fireAt+.75))
	lit := float32(0)
	if t > fireAt {
		lit = 1 - float32(math.Exp(float64(-3.4*(t-fireAt))))
	}
	flicker := 1 + .015*sin(t*11) + .01*sin(t*17)
	burning := min(1, lit*3)

	var glows [6]glow
	if t < fireAt {
		// Hearthling's own flame, which lingers for a moment after the dive.
		flame := glow{at: ui.Point{X: pit.X, Y: mix(520, 560, ease(t, diveAt, fireAt))}, radius: 330, color: firelight}
		if place != actorHidden {
			flame.at.Y = min(520, figure.Foot.Y-figure.Height*.7)
		}
		flame.strength = .5 * ease(t, peekAt, peekAt+.3) * (1 - .55*ease(t, diveAt-.04, diveAt+.14))
		glows[0] = flame
	}
	glows[1] = glow{ui.Point{X: pit.X, Y: pit.Y - 10}, 150, .8 * beat(t, diveAt-.02, diveAt+.05, fireAt+.1, fireAt+.4), firelight}
	if t < diveAt {
		glows[1].strength = max(glows[1].strength, .3*ease(t, peekAt, peekAt+.3))
	}
	glows[2] = glow{ui.Point{X: pit.X, Y: pit.Y - 40}, 420, .10 * flicker * burning, firelight}
	glows[3] = glow{ui.Point{X: pit.X, Y: pit.Y - 50}, 200, .34 * burning, firelight}
	// The free cushion beside Hearthling, while it waves.
	glows[4] = glow{ui.Point{X: 750, Y: 680}, 200, .30 * beat(t, inviteAt+.15, inviteAt+.5, pushAt, pushAt+.4), candlelight}
	if place == actorFront {
		glows[5] = glow{ui.Point{X: figure.Foot.X, Y: figure.Foot.Y - figure.Height*.6}, 230, .12, firelight}
	}
	places, colors := make([]float32, 0, 24), make([]float32, 0, 24)
	for _, g := range glows {
		places = append(places, g.at.X, g.at.Y, g.radius, g.strength)
		colors = append(colors, float32(g.color.R)/255, float32(g.color.G)/255, float32(g.color.B)/255, 1)
	}
	// room draws what area shows of the painting, or all of it.
	room := func(area *ui.Path) {
		origin := ui.Point{}
		if area != nil {
			bounds := area.Bounds()
			origin = ui.Point{X: bounds.X - roomOrigin.X, Y: bounds.Y - roomOrigin.Y}
		}
		for i := range glows {
			places[4*i], places[4*i+1] = glows[i].at.X-roomOrigin.X, glows[i].at.Y-roomOrigin.Y
		}
		options := shader.Options{
			Images: [4]*ui.Bitmap{s.lit, s.dark},
			Uniforms: map[string]any{
				"Origin": []float32{origin.X, origin.Y}, "Fade": fade,
				"Night": night, "NightRadius": mix(380, 1150, ease(t, .05, .9)),
				"NightCenter": []float32{pit.X - 20 - roomOrigin.X, pit.Y - 60 - roomOrigin.Y},
				"LitRadius":   1 + 1310*lit, "LitCenter": []float32{pit.X - roomOrigin.X, pit.Y - 20 - roomOrigin.Y},
				"Glows": places, "GlowColors": colors,
			},
		}
		if area == nil {
			roomShader.Draw(p, ui.Rect{X: roomOrigin.X, Y: roomOrigin.Y, W: roomWidth, H: roomHeight}, options)
		} else {
			roomShader.FillPath(p, area, options)
		}
	}

	room(nil)
	if place == actorBehind {
		p.Clip(ui.Rect{X: 0, Y: -200, W: 1536, H: 800}, 0, func() { figure.Paint(p) })
		room(pitOutline)
	}
	if t > fireAt {
		up := spring(t-fireAt, 2, 4.6) * flicker
		fireShader.Draw(p, ui.Rect{X: pit.X - 150, Y: pit.Y - 250, W: 300, H: 280}, shader.Options{
			Uniforms: map[string]any{"Foot": []float32{152, 254}, "Time": t, "Up": up, "Fade": fade},
		})
		// The logs and the front stones hide the fire's foot.
		p.ClipPath(pitOutline, func() {
			room(logsOutline)
			room(stonesOutline)
		})
		s.steam(ui.Point{X: 914, Y: 532}, t, 95, fade*ease(t, fireAt+.7, fireAt+1.3))
		s.steam(ui.Point{X: 585, Y: 632}, t+.7, 44, .7*fade*ease(t, fireAt+.7, fireAt+1.3))
		s.steam(ui.Point{X: 925, Y: 632}, t+.2, 44, .7*fade*ease(t, fireAt+.7, fireAt+1.3))
		s.throwSparks(t, fade)
	}
	if place == actorFront {
		shade := .38 * clamp((t-landAt)*12)
		s.puff(ui.Point{X: figure.Foot.X, Y: seat.Y}, 64, 10, ui.RGB(90, 30, 8), shade, .7, 0)
	}
	if len(s.puffs) > 0 {
		puffShader.DrawInstances(p, shader.Instances{Rects: s.puffs, Data: s.puffsData, Stride: puffStride}, shader.Options{})
		s.puffs, s.puffsData = s.puffs[:0], s.puffsData[:0]
	}
	if place == actorFront {
		figure.Paint(p)
	}
}

// puff queues one soft spot; see puffStride.
func (s *Scene) puff(at ui.Point, rx, ry float32, c ui.Color, strength, solid, light float32) {
	if strength <= 0 {
		return
	}
	s.puffs = append(s.puffs, ui.Rect{X: at.X - rx, Y: at.Y - ry, W: 2 * rx, H: 2 * ry})
	s.puffsData = append(s.puffsData, float32(c.R)/255, float32(c.G)/255, float32(c.B)/255, strength, solid, light)
}

// steam rises from a cup or the kettle.
func (s *Scene) steam(from ui.Point, t, height, strength float32) {
	const count = 34
	for i := range count {
		k := float32(i) / count
		at := ui.Point{X: from.X + height*.11*k*sin(k*7-t*2.3) + height*.10*k, Y: from.Y - height*k}
		r := 3 + height*.085*k
		s.puff(at, r, r, ui.RGB(255, 240, 222), strength*.17*sin(math.Pi*min(1, k*1.05))*(.75+.25*sin(k*9-t*4)), 0, 0)
	}
}

// throwSparks throws a burst as the fire catches, then lets a few embers rise.
func (s *Scene) throwSparks(t, fade float32) {
	for i, v := range s.sparks {
		age, life := t-(fireAt+.03+v.delay*.14), .7+v.life
		if age < 0 || age > life {
			continue
		}
		drag := (1 - float32(math.Exp(float64(-2.4*age)))) / 2.4
		at := ui.Point{
			X: pit.X + v.across*560*drag + 8*sin(age*9+float32(i)),
			Y: pit.Y - 30 - (200+v.up*560)*drag + 55*age*age,
		}
		left := 1 - age/life
		r, color := 1.8+1.6*left, ui.RGB(255, 180, 67)
		if i%3 == 0 {
			color = ui.RGB(255, 224, 138)
		}
		s.puff(at, r*3.6, r*3.6, ui.RGB(255, 150, 50), .7*left*fade, 0, .7)
		s.puff(at, r, r, color, left*fade, .7, .3)
	}
	if t < fireAt+.7 {
		return
	}
	for i, v := range s.embers {
		_, k := math.Modf(float64(t*(.3+v.life*.2) + v.phase))
		k32 := float32(k)
		at := ui.Point{X: pit.X + v.across*130 + 14*sin(k32*7+float32(i)), Y: pit.Y - 40 - k32*220}
		s.puff(at, 2.4, 2.4, ui.RGB(255, 194, 90), .9*sin(math.Pi*k32)*fade, .7, .3)
	}
}

// paintOpening swells the firelight and opens the window's surface from it.
func (s *Scene) paintOpening(p *ui.Painter, r ui.Rect, fire ui.Point, t float32) {
	if swell := beat(t, pushAt, pushAt+.26, pushAt+.34, pushAt+.72); swell > 0 {
		const reach = 620
		p.FillRadialGradient(ui.Rect{X: fire.X - reach, Y: fire.Y - reach, W: 2 * reach, H: 2 * reach}, ui.RadialGradient{
			Radius: reach,
			Stops: []ui.GradientStop{
				{Color: ui.RGBA(255, 224, 150, .95*swell), At: 0},
				{Color: ui.RGBA(255, 176, 84, .7*swell), At: .3},
				{Color: ui.RGBA(255, 130, 46, .26*swell), At: .65},
				{Color: ui.RGBA(255, 120, 40, 0), At: 1},
			},
		}, 0)
	}
	fade := 1 - ease(t, Covered+.04, Faded)
	if s.Window.W <= 0 || fade <= 0 {
		return
	}
	// The soft edge starts at 0.6 of the radius, so the far corner is covered
	// when the opening is over.
	far := float32(0)
	for _, corner := range []ui.Point{{X: s.Window.X, Y: s.Window.Y}, {X: s.Window.X + s.Window.W, Y: s.Window.Y + s.Window.H},
		{X: s.Window.X + s.Window.W, Y: s.Window.Y}, {X: s.Window.X, Y: s.Window.Y + s.Window.H}} {
		far = max(far, float32(math.Hypot(float64(corner.X-fire.X), float64(corner.Y-fire.Y))))
	}
	u := clamp((t - pushAt - .08) / (Covered - pushAt - .1))
	openingShader.Draw(p, s.Window, shader.Options{Radius: s.Radius, Uniforms: map[string]any{
		"Center": []float32{fire.X - s.Window.X, fire.Y - s.Window.Y}, "Surface": s.Surface,
		"Radius": 1 + far/.6*u*u*(1.7-.7*u), "Rim": 1 - ease(t, pushAt+.5, pushAt+.95), "Fade": fade,
	}})
}

// polygon closes a path through x and y pairs of the painting's pixels.
func polygon(points ...float32) *ui.Path {
	path := &ui.Path{}
	path.MoveTo(points[0], points[1])
	for i := 2; i < len(points); i += 2 {
		path.LineTo(points[i], points[i+1])
	}
	return path.Close()
}

// The outlines of what stands in front of Hearthling and the fire.
var (
	pitOutline = polygon(696, 602, 702, 580, 722, 566, 742, 570, 746, 560, 790, 562, 806, 574, 866, 553,
		874, 564, 892, 567, 918, 582, 922, 606, 902, 626, 850, 634, 780, 632, 728, 622)
	logsOutline   = polygon(744, 566, 760, 559, 802, 571, 850, 553, 868, 555, 874, 568, 846, 584, 838, 594, 756, 594)
	stonesOutline = polygon(690, 592, 930, 592, 930, 642, 690, 642)
)
