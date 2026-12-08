package main

import (
	"image"
	"image/color"
	"math"
	"strings"

	n "github.com/egoist/mygo/ui"
)

type simulatorBezel struct {
	edge, end, corner float32 // Fractions of the portrait screen width.
	buttons           []simulatorFrameButton
	home              bool
	duo               bool
}

type simulatorFrameButton struct {
	edge          simulatorFrameEdge
	start, length float32 // Fractions along the edge of the device body.
	action        string
}

type simulatorFrameEdge uint8

const (
	simulatorLeftEdge simulatorFrameEdge = iota
	simulatorRightEdge
	simulatorTopEdge
)

var (
	simulatorPhoneButtons = []simulatorFrameButton{
		{start: .15, length: .035},
		{start: .22, length: .064, action: "volumeUp"},
		{start: .30, length: .064, action: "volumeDown"},
		{edge: simulatorRightEdge, start: .27, length: .10, action: "lock"},
		{edge: simulatorRightEdge, start: .60, length: .068},
	}
	simulatorBasicPhoneButtons = simulatorPhoneButtons[:4]
	simulatorTabletButtons     = []simulatorFrameButton{
		{edge: simulatorRightEdge, start: .085, length: .030, action: "volumeUp"},
		{edge: simulatorRightEdge, start: .12, length: .030, action: "volumeDown"},
		{edge: simulatorTopEdge, start: .83, length: .10, action: "lock"},
	}
	simulatorMiniTabletButtons = []simulatorFrameButton{
		{edge: simulatorTopEdge, start: .07, length: .055, action: "volumeDown"},
		{edge: simulatorTopEdge, start: .14, length: .055, action: "volumeUp"},
		{edge: simulatorTopEdge, start: .83, length: .10, action: "lock"},
	}
	simulatorHomeButtons = []simulatorFrameButton{
		{start: .17, length: .06, action: "volumeUp"},
		{start: .25, length: .06, action: "volumeDown"},
		{edge: simulatorRightEdge, start: .19, length: .09, action: "lock"},
	}
)

func simulatorBezelForType(typeID string) simulatorBezel {
	model := strings.TrimPrefix(typeID, "com.apple.CoreSimulator.SimDeviceType.")
	switch {
	case model == "iPhone-Duo":
		return simulatorBezel{edge: .043, corner: .127, buttons: simulatorBasicPhoneButtons, duo: true}
	case strings.HasPrefix(model, "iPhone-17e"), strings.HasPrefix(model, "iPhone-16e"):
		return simulatorBezel{edge: .052, corner: .121, buttons: simulatorBasicPhoneButtons}
	case strings.HasPrefix(model, "iPhone-17"), strings.HasPrefix(model, "iPhone-18-Pro"), model == "iPhone-Air":
		return simulatorBezel{edge: .035, corner: .154, buttons: simulatorPhoneButtons}
	case strings.HasPrefix(model, "iPhone-SE"), strings.HasPrefix(model, "iPhone-8"), strings.HasPrefix(model, "iPhone-7"):
		return simulatorBezel{edge: .052, end: .24, buttons: simulatorHomeButtons, home: true}
	case strings.HasPrefix(model, "iPad-mini-6"), strings.HasPrefix(model, "iPad-mini-A"):
		return simulatorBezel{edge: .048, corner: .030, buttons: simulatorMiniTabletButtons}
	case strings.HasPrefix(model, "iPad"):
		return simulatorBezel{edge: .048, corner: .030, buttons: simulatorTabletButtons}
	default:
		return simulatorBezel{edge: .043, corner: .138, buttons: simulatorBasicPhoneButtons}
	}
}

type simulatorScreenMask struct {
	coverage *image.Alpha
	corners  *n.Bitmap
	radii    [4]float32 // Screen corner radii as fractions of its short side.
}

var simulatorBezelBlack = n.RGB(18, 19, 22)

func newSimulatorScreenMask(coverage *image.Alpha) *simulatorScreenMask {
	if coverage == nil {
		return nil
	}
	bounds := coverage.Bounds()
	if bounds.Empty() || coverage.AlphaAt(bounds.Dx()/2, bounds.Dy()/2).A < 128 {
		return nil
	}
	corners := image.NewNRGBA(bounds)
	for i, alpha := range coverage.Pix {
		corners.SetNRGBA(i%bounds.Dx(), i/bounds.Dx(), color.NRGBA{
			R: simulatorBezelBlack.R, G: simulatorBezelBlack.G, B: simulatorBezelBlack.B, A: 255 - alpha,
		})
	}
	return &simulatorScreenMask{coverage: coverage, corners: n.NewBitmap(corners)}
}

// The same screen rectangle drives painting and guest input. Insets are rotated
// in display space, while the original mask and bezel are drawn in panel space.
type simulatorFrameLayout struct {
	screen, panel n.Rect
	short         float32
	turns         int
	// extra turns the whole device beyond the display, around the screen center.
	extra    int
	duoInner bool
	hinge    float64
}

func (b simulatorBezel) frameSize(width, height float32, turns int) (float32, float32) {
	short := min(width, height)
	side, end := (b.edge+.009)*short, (max(b.edge, b.end)+.009)*short
	if b.duo && simulatorDuoInner(width, height) {
		turns = (turns - 1) & 3
		end += short * .15 // Reserve room for the projected outer edge at any angle.
	}
	if turns%2 != 0 {
		side, end = end, side
	}
	return width + 2*side, height + 2*end
}

func (b simulatorBezel) layout(area n.Rect, width, height float32, turns, extra int) simulatorFrameLayout {
	if extra%2 != 0 {
		area = n.Rect{X: area.X + (area.W-area.H)/2, Y: area.Y + (area.H-area.W)/2, W: area.H, H: area.W}
	}
	frameWidth, frameHeight := b.frameSize(width, height, turns)
	if width <= 0 || height <= 0 || area.W <= 0 || area.H <= 0 {
		return simulatorFrameLayout{}
	}
	scale := min(area.W/frameWidth, area.H/frameHeight)
	w, h := width*scale, height*scale
	cx, cy := area.X+area.W/2, area.Y+area.H/2
	pw, ph := w, h
	duoInner := b.duo && simulatorDuoInner(width, height)
	if duoInner {
		// The inner panel opens sideways in the device's upright pose.
		turns = (turns - 1) & 3
	}
	if turns%2 != 0 {
		pw, ph = h, w
	}
	return simulatorFrameLayout{
		screen: n.Rect{X: cx - w/2, Y: cy - h/2, W: w, H: h},
		panel:  n.Rect{X: cx - pw/2, Y: cy - ph/2, W: pw, H: ph},
		short:  min(w, h), turns: turns, extra: extra & 3, duoInner: duoInner,
	}
}

func (l simulatorFrameLayout) visible(x, y float32, b simulatorBezel, mask *simulatorScreenMask) bool {
	if x < 0 || y < 0 || x >= l.screen.W || y >= l.screen.H {
		return false
	}
	if mask != nil {
		u, v := x/l.screen.W, y/l.screen.H
		switch l.turns {
		case 1:
			u, v = v, 1-u
		case 2:
			u, v = 1-u, 1-v
		case 3:
			u, v = 1-v, u
		}
		bounds := mask.coverage.Bounds()
		return mask.coverage.AlphaAt(min(int(u*float32(bounds.Dx())), bounds.Dx()-1), min(int(v*float32(bounds.Dy())), bounds.Dy()-1)).A >= 128
	}
	r := b.corner * l.short
	dx := max(0, r-min(x, l.screen.W-x))
	dy := max(0, r-min(y, l.screen.H-y))
	return dx*dx+dy*dy <= r*r
}

func (l simulatorFrameLayout) inPanel(p *n.Painter, draw func()) {
	if l.turns == 0 {
		draw()
		return
	}
	p.Transform(n.Rotation(float32(l.turns*90)), l.panel.X+l.panel.W/2, l.panel.Y+l.panel.H/2, draw)
}

func (b simulatorBezel) body(l simulatorFrameLayout) n.Rect {
	side, end := b.edge*l.short, max(b.edge, b.end)*l.short
	return n.Rect{X: l.panel.X - side, Y: l.panel.Y - end, W: l.panel.W + 2*side, H: l.panel.H + 2*end}
}

func (button simulatorFrameButton) bounds(body n.Rect, outward, inward float32) n.Rect {
	if button.edge == simulatorTopEdge {
		return n.Rect{X: body.X + button.start*body.W, Y: body.Y - outward, W: button.length * body.W, H: outward + inward}
	}
	x := body.X - outward
	if button.edge == simulatorRightEdge {
		x = body.X + body.W - inward
	}
	return n.Rect{X: x, Y: body.Y + button.start*body.H, W: outward + inward, H: button.length * body.H}
}

// buttonHit extends the exposed nub into the bezel without covering the screen.
func (b simulatorBezel) buttonHit(l simulatorFrameLayout, button simulatorFrameButton) n.Rect {
	inward := b.edge * l.short
	if button.edge == simulatorTopEdge {
		inward = max(b.edge, b.end) * l.short
	}
	r := button.bounds(b.body(l), l.short*.008, inward)
	if l.duoInner {
		return l.duoButtonBounds(r)
	}
	r = simulatorRotateRect(r, l.panel.X+l.panel.W/2, l.panel.Y+l.panel.H/2, l.turns)
	return simulatorRotateRect(r, l.screen.X+l.screen.W/2, l.screen.Y+l.screen.H/2, l.extra)
}

// simulatorRotateRect turns r clockwise by quarter turns around (cx, cy).
func simulatorRotateRect(r n.Rect, cx, cy float32, turns int) n.Rect {
	switch turns & 3 {
	case 1:
		return n.Rect{X: cx + cy - r.Y - r.H, Y: cy - cx + r.X, W: r.H, H: r.W}
	case 2:
		return n.Rect{X: 2*cx - r.X - r.W, Y: 2*cy - r.Y - r.H, W: r.W, H: r.H}
	case 3:
		return n.Rect{X: cx - cy + r.Y, Y: cy + cx - r.X - r.W, W: r.H, H: r.W}
	default:
		return r
	}
}

func (b simulatorBezel) paint(p *n.Painter, l simulatorFrameLayout, bitmap *n.Bitmap, mask *simulatorScreenMask, pressed string) {
	screen, panel := l.screen, l.panel
	if l.short <= 0 {
		return
	}
	if l.duoInner {
		b.paintDuoInner(p, l, bitmap, mask, pressed)
		return
	}
	side, end, corner := b.edge*l.short, max(b.edge, b.end)*l.short, b.corner*l.short
	body := b.body(l)
	outerRadius := corner + side
	if b.home {
		outerRadius = side * 2.3
	}
	rim := n.RGB(83, 86, 94)
	var duoBody *n.Path
	if b.duo && mask != nil && mask.radii != [4]float32{} {
		radii := mask.radii
		for i := range radii {
			radii[i] = radii[i]*l.short + side
		}
		duoBody = simulatorRoundedPath(body, radii)
	}
	l.inPanel(p, func() {
		protrusion := l.short * .008
		for _, button := range b.buttons {
			depth, color := protrusion, rim
			if pressed != "" && button.action == pressed {
				depth, color = protrusion*.45, n.RGB(118, 121, 130)
			}
			p.Fill(button.bounds(body, depth, protrusion), color, protrusion)
		}
		if duoBody != nil {
			p.FillPath(duoBody, simulatorBezelBlack)
		} else {
			p.Fill(body, simulatorBezelBlack, outerRadius)
		}
		if b.home {
			r := end * .26
			p.Stroke(n.Rect{X: panel.X + panel.W/2 - r, Y: panel.Y + panel.H + end/2 - r, W: 2 * r, H: 2 * r}, rim, r, 1)
		}
	})
	stroke := max(.65, l.short*.0035)
	if duoBody != nil {
		l.inPanel(p, func() {
			p.ClipPath(duoBody, func() {
				// The stream is already oriented in display space.
				p.Transform(n.Rotation(float32(-l.turns*90)), panel.X+panel.W/2, panel.Y+panel.H/2, func() {
					p.Image(bitmap, screen, n.Contain)
				})
				p.ImageRegion(mask.corners, n.Rect{}, panel, n.ImageOptions{})
			})
			p.StrokePath(duoBody, stroke, rim)
		})
		return
	}
	if mask == nil {
		p.Clip(screen, corner, func() { p.Image(bitmap, screen, n.Contain) })
	} else {
		visibleBody := body
		if l.turns%2 != 0 {
			visibleBody = n.Rect{X: screen.X - end, Y: screen.Y - side, W: body.H, H: body.W}
		}
		p.Clip(visibleBody, outerRadius, func() {
			p.Image(bitmap, screen, n.Contain)
			l.inPanel(p, func() { p.ImageRegion(mask.corners, n.Rect{}, panel, n.ImageOptions{}) })
		})
	}
	l.inPanel(p, func() { p.Stroke(body, rim, outerRadius, stroke) })
}

func simulatorRoundedPath(rect n.Rect, radii [4]float32) *n.Path {
	x, y, right, bottom := rect.X, rect.Y, rect.X+rect.W, rect.Y+rect.H
	tl, tr, br, bl := radii[0], radii[1], radii[2], radii[3]
	const k = 0.55228475
	return (&n.Path{}).MoveTo(x+tl, y).
		LineTo(right-tr, y).CubeTo(right-tr+k*tr, y, right, y+tr-k*tr, right, y+tr).
		LineTo(right, bottom-br).CubeTo(right, bottom-br+k*br, right-br+k*br, bottom, right-br, bottom).
		LineTo(x+bl, bottom).CubeTo(x+bl-k*bl, bottom, x, bottom-bl+k*bl, x, bottom-bl).
		LineTo(x, y+tl).CubeTo(x, y+tl-k*tl, x+tl-k*tl, y, x+tl, y).Close()
}

func simulatorDisplayTurns(turns, width, height int) int {
	landscape := width > height
	if turns < 0 || turns > 3 || (turns%2 != 0) != landscape {
		if landscape {
			return 1
		}
		return 0
	}
	return turns
}

func (s *simulatorTabView) activeScreenMask() *simulatorScreenMask {
	return s.screenMaskForSize(s.width, s.height)
}

func (s *simulatorTabView) screenMaskForSize(width, height float64) *simulatorScreenMask {
	if width <= 0 || height <= 0 {
		return nil
	}
	frameRatio := min(width, height) / max(width, height)
	var selected *simulatorScreenMask
	best := .02
	for _, mask := range s.masks {
		bounds := mask.coverage.Bounds()
		ratio := float64(bounds.Dx()) / float64(bounds.Dy())
		if distance := math.Abs(frameRatio/ratio - 1); distance < best {
			selected, best = mask, distance
		}
	}
	return selected
}
