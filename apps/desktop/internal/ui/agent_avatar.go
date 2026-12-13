package ui

import (
	"math"
	"strconv"
	"unicode/utf16"

	n "github.com/egoist/mygo/ui"
)

// The beam geometry below follows boring-avatars 2.0.4 (MIT, boringdesigners),
// which the original desktop used, so each Agent keeps its earlier identity.
const beamSize = 36

var agentAvatarColors = [2][5]string{
	{"#e0d4c4", "#d6c7b5", "#c98563", "#7d8d79", "#4d625e"},
	// Dark shades stay well above dark surfaces so no avatar sinks into its card.
	{"#6e6356", "#8c7d6b", "#c98563", "#8a9c86", "#c8b9a6"},
}

// agentAvatarEdge outlines each avatar so it reads against any surface.
func (t *Theme) agentAvatarEdge() n.Color {
	if t.Tokens.Dark {
		return t.Tokens.Color("foreground").Alpha(.12)
	}
	return t.Tokens.Color("foreground").Alpha(.08)
}

type beamFace struct {
	wrapper, face, background         string
	wrapperX, wrapperY, wrapperRotate float64
	wrapperScale                      float64
	mouthOpen, circle                 bool
	eyeSpread, mouthSpread            float64
	faceRotate, faceX, faceY          float64
}

// beamHash matches JavaScript's 32-bit string hash over UTF-16 code units.
func beamHash(name string) int64 {
	var h int32
	for _, unit := range utf16.Encode([]rune(name)) {
		h = (h << 5) - h + int32(unit)
	}
	return int64(math.Abs(float64(h)))
}

func beamDigit(n int64, place int) int64 {
	return n / int64(math.Pow10(place)) % 10
}

func beamUnit(n, r int64, place int) float64 {
	v := n % r
	if place > 0 && beamDigit(n, place)%2 == 0 {
		v = -v
	}
	return float64(v)
}

func beamContrast(hex string) string {
	r, _ := strconv.ParseUint(hex[1:3], 16, 8)
	g, _ := strconv.ParseUint(hex[3:5], 16, 8)
	b, _ := strconv.ParseUint(hex[5:7], 16, 8)
	if float64(r*299+g*587+b*114)/1000 >= 128 {
		return "#000000"
	}
	return "#FFFFFF"
}

func newBeamFace(name string, colors [5]string) beamFace {
	h := beamHash(name)
	wrapper := colors[h%5]
	x := beamUnit(h, 10, 1)
	if x < 5 {
		x += beamSize / 9
	}
	y := beamUnit(h, 10, 2)
	if y < 5 {
		y += beamSize / 9
	}
	f := beamFace{
		wrapper: wrapper, face: beamContrast(wrapper), background: colors[(h+13)%5],
		wrapperX: x, wrapperY: y, wrapperRotate: beamUnit(h, 360, 0),
		wrapperScale: 1 + beamUnit(h, beamSize/12, 0)/10,
		mouthOpen:    beamDigit(h, 2)%2 == 0, circle: beamDigit(h, 1)%2 == 0,
		eyeSpread: beamUnit(h, 5, 0), mouthSpread: beamUnit(h, 3, 0), faceRotate: beamUnit(h, 10, 3),
	}
	f.faceX, f.faceY = beamUnit(h, 8, 1), beamUnit(h, 7, 2)
	if x > beamSize/6 {
		f.faceX = x / 2
	}
	if y > beamSize/6 {
		f.faceY = y / 2
	}
	return f
}

// beamAffine maps beam units to DIPs: SVG's translate(tx ty) rotate(deg cx cy) scale(s).
type beamAffine struct{ a, b, c, d, e, f float64 }

func beamTransform(tx, ty, deg, cx, cy, s float64) beamAffine {
	sin, cos := math.Sincos(deg * math.Pi / 180)
	return beamAffine{
		a: cos * s, b: sin * s, c: -sin * s, d: cos * s,
		e: tx + cx - cos*cx + sin*cy, f: ty + cy - sin*cx - cos*cy,
	}
}

func (m beamAffine) then(origin n.Point, unit float64) beamAffine {
	return beamAffine{m.a * unit, m.b * unit, m.c * unit, m.d * unit, float64(origin.X) + m.e*unit, float64(origin.Y) + m.f*unit}
}

func (m beamAffine) at(x, y float64) (float32, float32) {
	return float32(m.a*x + m.c*y + m.e), float32(m.b*x + m.d*y + m.f)
}

type beamPath struct {
	m beamAffine
	p *n.Path
}

func (b beamPath) move(x, y float64) { b.p.MoveTo(b.m.at(x, y)) }
func (b beamPath) line(x, y float64) { b.p.LineTo(b.m.at(x, y)) }
func (b beamPath) cube(x1, y1, x2, y2, x, y float64) {
	ax, ay := b.m.at(x1, y1)
	bx, by := b.m.at(x2, y2)
	cx, cy := b.m.at(x, y)
	b.p.CubeTo(ax, ay, bx, by, cx, cy)
}

const beamKappa = 0.5522847498

// roundRect adds a rectangle whose corner radii are clamped as SVG clamps rx and ry.
func (b beamPath) roundRect(x, y, w, h, rx, ry float64) {
	rx, ry = min(rx, w/2), min(ry, h/2)
	kx, ky := rx*beamKappa, ry*beamKappa
	b.move(x+rx, y)
	b.line(x+w-rx, y)
	b.cube(x+w-rx+kx, y, x+w, y+ry-ky, x+w, y+ry)
	b.line(x+w, y+h-ry)
	b.cube(x+w, y+h-ry+ky, x+w-rx+kx, y+h, x+w-rx, y+h)
	b.line(x+rx, y+h)
	b.cube(x+rx-kx, y+h, x, y+h-ry+ky, x, y+h-ry)
	b.line(x, y+ry)
	b.cube(x, y+ry-ky, x+rx-kx, y, x+rx, y)
	b.p.Close()
}

// PaintAgentAvatar draws one Agent's beam avatar, clipped to a circle and
// outlined in edge, into r.
func PaintAgentAvatar(p *n.Painter, r n.Rect, seed string, dark bool, edge n.Color) {
	palette := agentAvatarColors[0]
	if dark {
		palette = agentAvatarColors[1]
	}
	f := newBeamFace(seed, palette)
	unit := float64(min(r.W, r.H)) / beamSize
	origin := n.Point{X: r.X, Y: r.Y}
	identity := beamTransform(0, 0, 0, 0, 0, 1).then(origin, unit)
	clip := &n.Path{}
	clip.Circle(r.X+float32(unit*beamSize/2), r.Y+float32(unit*beamSize/2), float32(unit*beamSize/2))
	p.ClipPath(clip, func() {
		bg := &n.Path{}
		beamPath{identity, bg}.roundRect(0, 0, beamSize, beamSize, 0, 0)
		p.FillPath(bg, n.Hex(f.background))

		radius := float64(beamSize / 6)
		if f.circle {
			radius = beamSize
		}
		wrapper := &n.Path{}
		beamPath{beamTransform(f.wrapperX, f.wrapperY, f.wrapperRotate, beamSize/2, beamSize/2, f.wrapperScale).then(origin, unit), wrapper}.
			roundRect(0, 0, beamSize, beamSize, radius, radius)
		p.FillPath(wrapper, n.Hex(f.wrapper))

		face := beamTransform(f.faceX, f.faceY, f.faceRotate, beamSize/2, beamSize/2, 1).then(origin, unit)
		ink := n.Hex(f.face)
		mouthY := 19 + f.mouthSpread
		mouth := beamPath{face, &n.Path{}}
		if f.mouthOpen {
			mouth.move(15, mouthY)
			mouth.cube(17, mouthY+1, 19, mouthY+1, 21, mouthY)
			p.StrokePath(mouth.p.Cap(n.RoundCap), float32(unit), ink)
		} else {
			// "a1,0.75 0 0,0 10,0" scales up to a half ellipse below the chord.
			const rx, ry = 5, 3.75
			mouth.move(13, mouthY)
			mouth.cube(13, mouthY+ry*beamKappa, 18-rx*beamKappa, mouthY+ry, 18, mouthY+ry)
			mouth.cube(18+rx*beamKappa, mouthY+ry, 23, mouthY+ry*beamKappa, 23, mouthY)
			mouth.p.Close()
			p.FillPath(mouth.p, ink)
		}
		eyes := beamPath{face, &n.Path{}}
		eyes.roundRect(14-f.eyeSpread, 14, 1.5, 2, 1, 1)
		eyes.roundRect(20+f.eyeSpread, 14, 1.5, 2, 1, 1)
		p.FillPath(eyes.p, ink)
	})
	d := float32(unit * beamSize)
	p.Stroke(n.Rect{X: r.X, Y: r.Y, W: d, H: d}, edge, d/2, 1)
}

// AgentAvatarSeed keeps an Agent's look stable wherever it appears.
func AgentAvatarSeed(parentThreadID, agentID string) string { return parentThreadID + ":" + agentID }

// AgentStatusColor marks an Agent's state on its avatar.
func (t *Theme) AgentStatusColor(status string) n.Color {
	switch status {
	case "running":
		return t.Tokens.Color("primary")
	case "waiting":
		return t.Tokens.Color("warning")
	case "failed":
		return t.Tokens.Color("destructive")
	case "completed":
		return t.Tokens.Color("success")
	}
	return t.Tokens.Color("muted-foreground").Alpha(.55)
}

// AgentAvatar draws an Agent's avatar with an optional status dot in its corner.
func (t *Theme) AgentAvatar(ctx *n.Context, seed string, size float32, status string) n.Element {
	dark := t.Tokens.Dark
	ring := t.Tokens.Color("background")
	dot := t.AgentStatusColor(status)
	edge := t.agentAvatarEdge()
	return n.Box(ctx).Size(size, size).Shrink(0).AccessHidden(true).Draw(func(p *n.Painter, r n.Rect) {
		PaintAgentAvatar(p, r, seed, dark, edge)
		if status == "" {
			return
		}
		c := n.Point{X: r.X + r.W - 4, Y: r.Y + r.H - 4}
		p.Fill(n.Rect{X: c.X - 6, Y: c.Y - 6, W: 12, H: 12}, ring, 6)
		p.Fill(n.Rect{X: c.X - 4, Y: c.Y - 4, W: 8, H: 8}, dot, 4)
	})
}

// AgentAvatarStack overlaps up to three avatars, each outlined by the background.
func (t *Theme) AgentAvatarStack(ctx *n.Context, seeds []string, size float32) n.Element {
	const overlap, outline = 6, 1.5
	count := min(len(seeds), 3)
	shown := seeds[:count]
	dark := t.Tokens.Dark
	ring := t.Tokens.Color("background")
	edge := t.agentAvatarEdge()
	width := float32(count)*size - float32(max(count-1, 0))*overlap
	return n.Box(ctx).Size(width, size).Shrink(0).AccessHidden(true).Draw(func(p *n.Painter, r n.Rect) {
		for i, seed := range shown {
			x := r.X + float32(i)*(size-overlap)
			// Later avatars sit on top; the ring separates them from the one below.
			if i > 0 {
				p.Fill(n.Rect{X: x - outline, Y: r.Y - outline, W: size + 2*outline, H: size + 2*outline}, ring, size/2+outline)
			}
			PaintAgentAvatar(p, n.Rect{X: x, Y: r.Y, W: size, H: size}, seed, dark, edge)
		}
	})
}
