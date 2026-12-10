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
	// The folded Duo shows the inner panel's outer edge, so the cover shares
	// its buttons.
	simulatorDuoCoverButtons = []simulatorFrameButton{
		{edge: simulatorTopEdge, start: .44, length: .128, action: "volumeDown"},
		{edge: simulatorTopEdge, start: .60, length: .128, action: "volumeUp"},
		{edge: simulatorRightEdge, start: .27, length: .16, action: "lock"},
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
		return simulatorBezel{edge: .032, corner: .127, buttons: simulatorDuoCoverButtons, duo: true}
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

var (
	simulatorBezelBlack = n.RGB(18, 19, 22)
	simulatorBezelRim   = n.RGB(83, 86, 94)
)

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
	extra         int
	duo, duoInner bool
	hinge         float64
	// centerX and centerY are where a Duo turns. See turnCenter.
	centerX, centerY float32
}

// turnCenter is the point the whole device turns about: the center of its
// silhouette. A Duo's panel is centered on its hinge instead, which a folded
// device carries at its edge.
func (l simulatorFrameLayout) turnCenter() (float32, float32) {
	if l.duo {
		return l.centerX, l.centerY
	}
	return l.screen.X + l.screen.W/2, l.screen.Y + l.screen.H/2
}

func (b simulatorBezel) frameSize(width, height float32, turns int) (float32, float32) {
	short := min(width, height)
	side, end := (b.edge+.009)*short, (max(b.edge, b.end)+.009)*short
	if b.duo && simulatorDuoInner(width, height) {
		turns = (turns - 1) & 3
		end += short * .15 // Reserve room for the projected outer edge at any angle.
	} else if b.duo {
		side = (simulatorDuoCoverEdge + simulatorDuoHingeWidth + .009) * short
		end += short * .09 // The cover's right edge approaches the viewer as it tilts.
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
		short:  min(w, h), turns: turns, extra: extra & 3, duo: b.duo, duoInner: duoInner,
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
	if l.duo && !l.duoInner {
		side, end = simulatorDuoCoverEdge*l.short, simulatorDuoCoverEdge*l.short
	}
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
	body := b.body(l)
	inward := l.panel.X - body.X
	if button.edge == simulatorTopEdge {
		inward = l.panel.Y - body.Y
	}
	r := button.bounds(body, l.short*.008, inward)
	if l.duoInner && button.edge == simulatorRightEdge {
		r.W += l.duoSideShift() // The button sits on the side the panel turns toward the viewer.
	}
	if l.duo {
		r = l.duoButtonBounds(r)
	} else {
		r = simulatorRotateRect(r, l.panel.X+l.panel.W/2, l.panel.Y+l.panel.H/2, l.turns)
	}
	cx, cy := l.turnCenter()
	return simulatorRotateRect(r, cx, cy, l.extra)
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

// simulatorRecordingHalo is how far a recording device's light reaches
// past its body.
const simulatorRecordingHalo float32 = 18

// simulatorRecordingSpread grows the halo past the body before it fades.
const simulatorRecordingSpread float32 = 4

// paintRecording marks a recording device in color at strength from 0 to
// 1: under the bezel, a halo around the device's body; over it, a line
// around the screen, on the bezel. The screen itself stays as recorded.
func (b simulatorBezel) paintRecording(p *n.Painter, l simulatorFrameLayout, color n.Color, strength float32, under bool) {
	screen := l.screen
	if l.short <= 0 || strength <= 0 {
		return
	}
	side, end, corner := b.edge*l.short, max(b.edge, b.end)*l.short, b.corner*l.short
	body := b.body(l)
	outerRadius := corner + side
	if b.home {
		outerRadius = side * 2.3
	}
	if l.turns%2 != 0 {
		// The body as it shows turned with the panel, as paint clips it.
		body = n.Rect{X: screen.X - end, Y: screen.Y - side, W: body.H, H: body.W}
	}
	alpha := float32(color.A) / 255
	if under {
		p.Shadow(body, outerRadius, 0, 0, simulatorRecordingHalo, simulatorRecordingSpread, color.Alpha(alpha*.7*strength))
		return
	}
	edge := max(1.5, l.short*.005)
	p.Clip(body, outerRadius, func() {
		// The line runs on the bezel, outside the recorded picture.
		ring := n.Rect{X: screen.X - edge/2, Y: screen.Y - edge/2, W: screen.W + edge, H: screen.H + edge}
		p.Stroke(ring, color.Alpha(alpha*strength), corner+edge/2, edge)
	})
}

// paintDuoRecording lights a halo around a resting foldable's facing
// leaf: the whole open device, or its cover when folded. l is its touch
// layout, whose panel is that leaf. The corners follow the outline
// paintDuo draws from the same screen masks.
func (b simulatorBezel) paintDuoRecording(p *n.Painter, l simulatorFrameLayout, coverMask, innerMask *simulatorScreenMask, color n.Color, strength float32) {
	if l.short <= 0 || strength <= 0 {
		return
	}
	// The left and right corners of the outline: a folded cover keeps its
	// hinge corners tight.
	var left, right float32
	if l.duoInner {
		radii := [4]float32{.065, .065, .065, .065}
		if innerMask != nil && innerMask.radii != [4]float32{} {
			radii = innerMask.radii
		}
		edge := b.edge * l.short
		left, right = radii[0]*l.short+edge, radii[1]*l.short+edge
	} else {
		corners := [4]float32{.017, b.corner, b.corner, .017}
		if coverMask != nil && coverMask.radii != [4]float32{} {
			corners = coverMask.radii
		}
		left = corners[0]*l.short + max(1, l.short*.0035)
		right = corners[1]*l.short + simulatorDuoCoverEdge*l.short
	}
	body := b.body(l)
	shade := color.Alpha(float32(color.A) / 255 * .7 * strength)
	l.inPanel(p, func() {
		if left == right {
			p.Shadow(body, left, 0, 0, simulatorRecordingHalo, simulatorRecordingSpread, shade)
			return
		}
		// Each half carries its own corners. Along the straight top and
		// bottom edges the two shadows agree, so the seam does not show.
		reach := simulatorRecordingHalo + simulatorRecordingSpread
		half := n.Rect{X: body.X - reach, Y: body.Y - reach, W: body.W/2 + reach, H: body.H + 2*reach}
		p.Clip(half, 0, func() {
			p.Shadow(body, left, 0, 0, simulatorRecordingHalo, simulatorRecordingSpread, shade)
		})
		half.X = body.X + body.W/2
		p.Clip(half, 0, func() {
			p.Shadow(body, right, 0, 0, simulatorRecordingHalo, simulatorRecordingSpread, shade)
		})
	})
}

func (b simulatorBezel) paint(p *n.Painter, l simulatorFrameLayout, bitmap *n.Bitmap, mask *simulatorScreenMask, pressed string) {
	screen, panel := l.screen, l.panel
	if l.short <= 0 {
		return
	}
	side, end, corner := b.edge*l.short, max(b.edge, b.end)*l.short, b.corner*l.short
	body := b.body(l)
	outerRadius := corner + side
	if b.home {
		outerRadius = side * 2.3
	}
	stroke := max(.65, l.short*.0035)
	l.inPanel(p, func() {
		protrusion := l.short * .008
		for _, button := range b.buttons {
			depth, color := protrusion, simulatorBezelRim
			if pressed != "" && button.action == pressed {
				depth, color = protrusion*.45, n.RGB(118, 121, 130)
			}
			bounds := button.bounds(body, depth, protrusion)
			p.Fill(bounds, color, min(protrusion, bounds.W/2))
		}
		p.Fill(body, simulatorBezelBlack, outerRadius)
		if b.home {
			r := end * .26
			p.Stroke(n.Rect{X: panel.X + panel.W/2 - r, Y: panel.Y + panel.H + end/2 - r, W: 2 * r, H: 2 * r}, simulatorBezelRim, r, 1)
		}
	})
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
	l.inPanel(p, func() { p.Stroke(body, simulatorBezelRim, outerRadius, stroke) })
}

// simulatorImagePart draws the part of bitmap, shown whole in dest, that
// falls in part, the corners of part rounded by radii. A corner the picture
// does not reach is left square.
func simulatorImagePart(p *n.Painter, bitmap *n.Bitmap, dest, part n.Rect, radii [4]float32) {
	x0, y0 := max(dest.X, part.X), max(dest.Y, part.Y)
	x1, y1 := min(dest.X+dest.W, part.X+part.W), min(dest.Y+dest.H, part.Y+part.H)
	if x1 <= x0 || y1 <= y0 || dest.W <= 0 || dest.H <= 0 {
		return
	}
	w, h := bitmap.Size()
	kx, ky := float32(w)/dest.W, float32(h)/dest.H
	src := n.Rect{X: (x0 - dest.X) * kx, Y: (y0 - dest.Y) * ky, W: (x1 - x0) * kx, H: (y1 - y0) * ky}
	near := func(a, b float32) bool { return a-b < .5 && b-a < .5 }
	left, top, right, bottom := near(x0, part.X), near(y0, part.Y), near(x1, part.X+part.W), near(y1, part.Y+part.H)
	for i, reaches := range [4]bool{left && top, right && top, right && bottom, left && bottom} {
		if !reaches {
			radii[i] = 0
		}
	}
	p.ImageRegion(bitmap, src, n.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, n.ImageOptions{Radii: radii})
}

// simulatorTurnRadii returns the corner radii of a rectangle, top left
// first, as simulatorRotateRect turns it.
func simulatorTurnRadii(radii [4]float32, turns int) [4]float32 {
	var turned [4]float32
	for i, radius := range radii {
		turned[(i+turns)&3] = radius
	}
	return turned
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
