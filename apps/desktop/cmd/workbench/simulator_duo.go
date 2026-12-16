package main

import (
	"image"
	"math"
	"strconv"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	mygo "github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

const simulatorDuoHandoffWindow = 5 * time.Second

func (s *simulatorTabView) displayedHinge() float64 {
	if s.hingeDraft != nil {
		return *s.hingeDraft
	}
	if !s.hingeRequested.IsZero() || s.hingeRest != nil {
		return s.hingeTarget
	}
	return s.hingeAngle
}

func (d *desktop) setSimulatorHinge(state *simulatorTabView, angle float64) {
	conn := state.connection
	dragged := state.hingeDraft != nil
	if conn == nil || !state.inputReady || !state.bezel.duo ||
		!dragged && angle == state.displayedHinge() && !state.duoDisplay.geometry.Transitioning && !state.simulatorDisplayWaiting() {
		return
	}
	state.hingeDraft = nil
	d.releaseSimulatorTouch(state)
	now := time.Now()
	state.hingeTarget, state.hingeRequested = angle, now
	state.hingeRest = nil
	state.hingePreviewUntil = now.Add(simulatorDuoHandoffWindow)
	state.duoDisplay.hingeRetried = false
	if state.shownFrame != nil && !state.simulatorDuoTargetAllows(state.shownFrame) {
		state.duoDisplay.waitUntil = now.Add(simulatorDuoHandoffWindow)
		state.duoDisplay.askedForKeyframe = false
	}
	if state.hingeSettle != nil {
		state.hingeSettle.Stop()
	}
	sent := false
	state.hingeSettle = time.AfterFunc(3*time.Second, func() {
		mygo.RunOnMain(func() {
			if state.connection == conn && state.hingeRequested.Equal(now) {
				// The guest's sensed angle can settle short of an intermediate
				// target. Keep the requested pose until the hinge moves again.
				if sent && angle > 0 && angle < 180 && math.Abs(state.hingeAngle-angle) <= 10 {
					rest := state.hingeAngle
					state.hingeRest = &rest
				}
				state.hingeRequested = time.Time{}
				d.window.Invalidate()
			}
		})
	})
	command := simulatorHingeCommand(conn, angle)
	command.report = true
	command.callback = func(c.SimulatorResult) {
		sent = true
	}
	conn.queueHinge(command)
	d.window.Invalidate()
}

func (d *desktop) previewSimulatorHinge(state *simulatorTabView, angle float64) {
	conn := state.connection
	if conn == nil || !state.inputReady {
		return
	}
	if state.hingeDraft == nil {
		d.releaseSimulatorTouch(state)
		state.hingeRequested, state.hingeRest = time.Time{}, nil
	}
	state.hingeDraft = &angle
	state.hingePreviewUntil = time.Now().Add(simulatorDuoHandoffWindow)
	conn.queueHinge(simulatorHingeCommand(conn, angle))
}

func simulatorHingeCommand(conn *simulatorConnection, angle float64) simulatorCommand {
	return simulatorCommand{
		method: "simulator.input",
		input: c.SimulatorInput{
			Device: conn.device, Owner: conn.owner, Action: "hinge",
			Value: strconv.FormatFloat(angle, 'f', 1, 64),
		},
	}
}

// The UI is the sole producer. A final write replaces any unsent drag sample
// and always runs after the write already in flight.
func (conn *simulatorConnection) queueHinge(command simulatorCommand) {
	conn.clearHinge()
	conn.hinge <- command
}

func (conn *simulatorConnection) clearHinge() {
	select {
	case <-conn.hinge:
	default:
	}
}

const simulatorDuoHalfOpen = 130

// The hinge drawer extends under the presets with a linear angle track.
// It reports whether the track has the focus, also from a click, as the arrow
// keys then adjust the angle while the pointer is over the device.
func (d *desktop) simulatorHingeSlider(ctx *n.Context, state *simulatorTabView, visible bool, reveal float32, held *bool) (active bool) {
	t := d.theme
	tokens := t.Tokens
	percent := math.Round(state.displayedHinge() / 1.8)
	drawer := n.Column(ctx).FillWidth().Height(simulatorHingeSliderHeight).Shrink(0).Center().Padding(0, 0, 2, 0)
	if !visible {
		drawer.IgnoreInput(true).AccessHidden(true)
	} else if state.inputReady {
		drawer.Cursor(n.CursorGrabbing)
	}
	surface, edge := tokens.Color("popover"), tokens.Color("edge-strong")
	drawer.Draw(func(p *n.Painter, r n.Rect) {
		if reveal <= 0 {
			return
		}
		// The drawer grows down from the toolbar, flaring into its edge.
		const flare, radius = 6, 10
		h := r.H * reveal
		x0, x1, y0, y1 := r.X, r.X+r.W, r.Y, r.Y+h
		corner := min(radius, h)
		flareY := min(flare, h)
		outline := func(path *n.Path) *n.Path {
			path.MoveTo(x0-flare, y0).QuadTo(x0, y0, x0, y0+flareY).
				LineTo(x0, y1-corner).QuadTo(x0, y1, x0+corner, y1).
				LineTo(x1-corner, y1).QuadTo(x1, y1, x1, y1-corner).
				LineTo(x1, y0+flareY).QuadTo(x1, y0, x1+flare, y0)
			return path
		}
		// Cover the toolbar's lower edge where the drawer joins it.
		fill := outline(&n.Path{}).LineTo(x1+flare, y0-1.5).LineTo(x0-flare, y0-1.5).Close()
		p.FillPath(fill, surface)
		p.StrokePath(outline(&n.Path{}), 1, edge)
	})
	drawer.Children(func() {
		values := []float64{percent}
		label := d.tr.SimulatorHingeAngle()
		disabled := !visible || !state.inputReady
		parts := n.MultiSliderBase(ctx, &values, n.MultiSliderOptions{
			Max: 100, Label: label, ThumbLabels: []string{label}, Controlled: true, Disabled: disabled,
			OnValueChange: func(values []float64) {
				d.previewSimulatorHinge(state, values[0]*1.8)
				ctx.Invalidate()
			},
			OnValueCommit: func(values []float64) {
				d.setSimulatorHinge(state, values[0]*1.8)
				ctx.Invalidate()
			},
		})
		// The thumb center travels 8 points in from each side of the track. Its
		// width puts the endpoints under the first and last preset.
		root := parts.Root.Width(80).Height(simulatorHingeTrackHeight).PaddingX(0).Opacity(reveal)
		if disabled {
			root.DimDisabled(false)
		}
		// A tick every 15 degrees, with a marker for the half-open preset.
		value := float32(percent / 100)
		strong, faint := tokens.Color("foreground").Alpha(.55), tokens.Color("foreground").Alpha(.2)
		root.Draw(func(p *n.Painter, r n.Rect) {
			const ticks = 12
			base := r.Y + r.H - 4
			mark := func(f, h float32) {
				color := faint
				if f <= value+.001 {
					color = strong
				}
				x := r.X + 8 + (r.W-16)*f
				p.Fill(n.Rect{X: x - .5, Y: base - h, W: 1, H: h}, color, .5)
			}
			for i := range ticks + 1 {
				height := float32(3)
				if i%3 == 0 {
					height = 6
				}
				mark(float32(i)/ticks, height)
			}
			mark(float32(simulatorDuoHalfOpen)/180, 8)
		})
		valueLabel := strconv.Itoa(int(percent)) + "%"
		thumb := parts.Thumbs[0].Top(-2).Height(simulatorHingeTrackHeight + 4).FocusRing(false).Description(valueLabel)
		if !disabled {
			root.Cursor(n.CursorGrabbing)
			thumb.Cursor(n.CursorGrabbing)
		}
		active = root.FocusWithin()
		focused := thumb.FocusVisible()
		pointer := tokens.Color("foreground")
		thumb.Draw(func(p *n.Painter, r n.Rect) {
			x := r.X + r.W/2
			if focused {
				p.Fill(n.Rect{X: x - 4, Y: r.Y + 2, W: 8, H: r.H - 4}, tokens.Color("ring").Alpha(.35), 4)
			}
			p.Fill(n.Rect{X: x - 1, Y: r.Y + 5, W: 2, H: r.H - 10}, pointer, 1)
			p.Fill(n.Rect{X: x - 3, Y: r.Y + 4, W: 6, H: 3}, pointer, 1.5)
		})
		// Captured presses remain active outside the track and thumb bounds.
		rootButton, rootPressed := root.PressedButton()
		thumbButton, thumbPressed := thumb.PressedButton()
		captured := rootPressed && rootButton == 0 || thumbPressed && thumbButton == 0
		if *held != captured {
			if !captured && state.hingeDraft != nil {
				if disabled || root.PressCanceled() || thumb.PressCanceled() {
					if conn := state.connection; conn != nil {
						conn.clearHinge()
					}
					state.hingeDraft = nil
				} else {
					// The slider skips its commit callback on a return to the
					// starting value, but that value still needs a final write.
					d.setSimulatorHinge(state, *state.hingeDraft)
				}
			}
			*held = captured
			ctx.Invalidate()
		}
		if !disabled {
			n.Overlay(ctx, func() {
				n.Text(ctx, valueLabel).AttachTo(drawer, n.AnchorRight, n.AnchorLeft).Margin(0, 0, 0, 6).
					Padding(2, 6).Radius(u.RadiusSM).Background(surface).Border(1, edge).
					FontSize(t.CaptionFontSize()).FontFeatures("tnum").Opacity(reveal).IgnoreInput(true).AccessHidden(true)
			})
		}
	})
	return active
}

// simulatorHingeButtons reports whether a preset has the focus from the keyboard.
func (d *desktop) simulatorHingeButtons(ctx *n.Context, state *simulatorTabView) (focused bool) {
	t, tr := d.theme, d.tr
	angle := state.displayedHinge()
	for _, preset := range [...]struct {
		angle       float64
		label, icon string
	}{
		{0, tr.SimulatorHingeClosed(), "DuoClosedIcon"},
		{simulatorDuoHalfOpen, tr.SimulatorHingeHalfOpen(), "DuoHalfOpenIcon"},
		{180, tr.SimulatorHingeOpen(), "DuoOpenIcon"},
	} {
		key := ctx.Key(preset.icon)
		button := t.Button(key, u.ButtonOptions{
			Variant: u.ButtonToggle, Size: "icon-sm", Label: preset.label, Disabled: !state.inputReady,
			Selected: math.Abs(angle-preset.angle) < 1.8,
			Children: func() { n.Icon(key, icons.Get(preset.icon, false)).Size(16, 16) },
		}).FocusRingOffset(-2)
		focused = focused || button.FocusVisible()
		if t.Tooltip(key, button, preset.label).Clicked() {
			d.setSimulatorHinge(state, preset.angle)
		}
	}
	return focused
}

// The two Duo panels are close in aspect ratio (1398:2034 and 2007:2853).
// VideoToolbox may pad a dimension by a pixel, so classify by the midpoint.
func simulatorDuoInner(width, height float32) bool {
	return width > 0 && height > 0 && min(width, height)/max(width, height) > .6955
}

var simulatorDuoInnerButtons = []simulatorFrameButton{
	{edge: simulatorTopEdge, start: .72, length: .064, action: "volumeDown"},
	{edge: simulatorTopEdge, start: .80, length: .064, action: "volumeUp"},
	{edge: simulatorRightEdge, start: .27, length: .16, action: "lock"},
	{edge: simulatorRightEdge, start: .65, length: .14},
}

func (b simulatorBezel) frameButtons(l simulatorFrameLayout) []simulatorFrameButton {
	if l.duoInner {
		return simulatorDuoInnerButtons
	}
	return b.buttons
}

const simulatorDuoOpeningAngle = 35

// The cover's shallow surround is measured from its own screen width. The
// hinge housing and the depth of the folded stack are separate surfaces.
const (
	simulatorDuoCoverEdge   = .020
	simulatorDuoHingeWidth  = .017
	simulatorDuoButtonDepth = .008
)

type simulatorDuoPlane struct {
	turn, distance float32
}

// Both leaves share the same left hinge when closed. The cover is the back
// of the moving leaf. No display report is needed to advance either plane.
func (l simulatorFrameLayout) duoPlanes() (left, right simulatorDuoPlane) {
	const initialTilt = 24
	distance := l.panel.H * 5
	hinge := max(0, min(180, l.hinge))
	tilt := float32(min(1, hinge/simulatorDuoOpeningAngle))
	open := float32(max(0, hinge-simulatorDuoOpeningAngle) * simulatorDuoHalfOpen /
		(simulatorDuoHalfOpen - simulatorDuoOpeningAngle))
	if hinge >= simulatorDuoHalfOpen {
		open = float32(hinge)
	}
	t := min(1, open/simulatorDuoHalfOpen)
	rightTurn := -initialTilt*tilt*(1-t) - (180-open)/2*t
	leftTurn := rightTurn + 180 - open
	if !l.duoInner {
		// In screen coordinates the back of the cover runs to the right.
		leftTurn -= 180
	}
	return simulatorDuoPlane{leftTurn, distance}, simulatorDuoPlane{rightTurn, distance}
}

const (
	simulatorDuoCoverWidth  = 1398
	simulatorDuoCoverHeight = 2034
	simulatorDuoInnerWidth  = 2853
	simulatorDuoInnerHeight = 2007
)

func simulatorDuoScreenSize(inner bool, turns int) (width, height float32) {
	width, height = simulatorDuoCoverWidth, simulatorDuoCoverHeight
	if inner {
		width, height = simulatorDuoInnerWidth, simulatorDuoInnerHeight
	}
	if turns%2 != 0 {
		width, height = height, width
	}
	return
}

func (b simulatorBezel) duoMotionLayout(area n.Rect, width, height float32, turns, extra int, hinge float64) simulatorFrameLayout {
	if simulatorDuoInner(width, height) {
		turns = (turns - 1) & 3
	}
	layout := b.duoLayout(area, turns, extra, simulatorDuoHalfOpen)
	layout.hinge = hinge
	return layout
}

// The flat dimensions and the pivot placement depend on hinge angle and
// viewport only. Fit can therefore continue moving while video is in flight.
func (b simulatorBezel) duoLayout(area n.Rect, turns, extra int, hinge float64) simulatorFrameLayout {
	cw, ch := simulatorDuoScreenSize(false, turns)
	iw, ih := simulatorDuoScreenSize(true, turns)
	cover := b.layout(area, cw, ch, turns, extra)
	inner := b.layout(area, iw, ih, (turns+1)&3, extra)
	t := float32(max(0, min(1, (hinge-simulatorDuoOpeningAngle)/(simulatorDuoHalfOpen-simulatorDuoOpeningAngle))))
	t *= t * (3 - 2*t)
	mix := func(from, to float32) float32 { return from + (to-from)*t }
	// Center the folded silhouette, then move the shared pivot to the center
	// of the pane as the left leaf moves to the opposite side.
	offsetX, offsetY := simulatorRotatePoint(-cover.panel.W/2, 0, turns)
	cx := cover.screen.X + cover.screen.W/2 + offsetX*(1-t)
	cy := cover.screen.Y + cover.screen.H/2 + offsetY*(1-t)
	w, h := mix(cover.panel.W*2, inner.panel.W), mix(cover.panel.H, inner.panel.H)
	inner.panel = n.Rect{X: cx - w/2, Y: cy - h/2, W: w, H: h}
	inner.screen = simulatorRotateRect(inner.panel, cx, cy, turns)
	inner.short, inner.hinge = min(w, h), hinge
	// Both silhouettes are centered in the pane, while the panel is centered
	// on the hinge. The device turns about its silhouette.
	inner.centerX, inner.centerY = cover.screen.X+cover.screen.W/2, cover.screen.Y+cover.screen.H/2
	return inner
}

func (l simulatorFrameLayout) duoTouchLayout() simulatorFrameLayout {
	left, _ := l.duoPlanes()
	if left.turn <= 90 {
		return l
	}
	cx, cy := l.panel.X+l.panel.W/2, l.panel.Y+l.panel.H/2
	dx, dy := simulatorRotatePoint(l.panel.W/4, 0, l.turns)
	w, h := l.panel.W/2, l.panel.H
	l.panel = n.Rect{X: cx + dx - w/2, Y: cy + dy - h/2, W: w, H: h}
	l.screen = simulatorRotateRect(l.panel, cx+dx, cy+dy, l.turns)
	l.duoInner, l.short = false, min(w, h)
	return l
}

func (p simulatorDuoPlane) transform() n.Transform {
	return n.RotationY(p.turn).Then(n.Perspective(p.distance))
}

func (p simulatorDuoPlane) point(x, y float32, inverse bool) (float32, float32) {
	s, c := math.Sincos(float64(p.turn) * math.Pi / 180)
	cosine, depth := float32(c), x*float32(s)/p.distance
	if inverse {
		divisor := cosine - depth
		return x / divisor, y * cosine / divisor
	}
	divisor := 1 + depth
	return x * cosine / divisor, y / divisor
}

func (l simulatorFrameLayout) duoAxis() float32 {
	if l.duoInner {
		return l.panel.X + l.panel.W/2
	}
	return l.panel.X
}

func (l simulatorFrameLayout) duoPoint(x, y float32, inverse bool) (float32, float32) {
	left, right := l.duoPlanes()
	if l.duoInner && x >= 0 {
		return right.point(x, y, inverse)
	}
	return left.point(x, y, inverse)
}

func simulatorRotatePoint(x, y float32, turns int) (float32, float32) {
	switch turns & 3 {
	case 1:
		return -y, x
	case 2:
		return -x, -y
	case 3:
		return y, -x
	default:
		return x, y
	}
}

func (l simulatorFrameLayout) screenInput(x, y float32) (float32, float32) {
	if l.extra != 0 {
		cx, cy := l.turnCenter()
		x, y = simulatorRotatePoint(x-cx, y-cy, -l.extra)
		x, y = x+cx, y+cy
	}
	x -= l.screen.X
	y -= l.screen.Y
	if !l.duo {
		return x, y
	}
	x, y = simulatorRotatePoint(x-l.screen.W/2, y-l.screen.H/2, -l.turns)
	pivot := l.duoAxis() - (l.panel.X + l.panel.W/2)
	x, y = l.duoPoint(x-pivot, y, true)
	x += pivot
	x, y = simulatorRotatePoint(x, y, l.turns)
	return x + l.screen.W/2, y + l.screen.H/2
}

func (l simulatorFrameLayout) duoButtonBounds(rect n.Rect) n.Rect {
	cx, cy := l.panel.X+l.panel.W/2, l.panel.Y+l.panel.H/2
	left, top := float32(math.Inf(1)), float32(math.Inf(1))
	right, bottom := -left, -top
	for _, x := range [...]float32{rect.X, rect.X + rect.W} {
		for _, y := range [...]float32{rect.Y, rect.Y + rect.H} {
			pivot := l.duoAxis()
			u, v := l.duoPoint(x-pivot, y-cy, false)
			u += pivot - cx
			u, v = simulatorRotatePoint(u, v, l.turns)
			left, top = min(left, u), min(top, v)
			right, bottom = max(right, u), max(bottom, v)
		}
	}
	return n.Rect{X: cx + left, Y: cy + top, W: right - left, H: bottom - top}
}

// duoSideShift is how far, in a turned panel's own plane, the side the
// projection turns toward the viewer shows past its front.
func (l simulatorFrameLayout) duoSideShift() float32 {
	_, right := l.duoPlanes()
	return l.short * .035 * min(2.6, float32(math.Tan(math.Abs(float64(right.turn))*math.Pi/180)))
}

// simulatorDuoSideButton sets a button on the side edge into the panel side
// a turn shows, as Xcode draws it, instead of past it.
func simulatorDuoSideButton(bounds, body n.Rect, button simulatorFrameButton, shift float32) n.Rect {
	if button.edge != simulatorRightEdge || shift <= 0 {
		return bounds
	}
	return n.Rect{X: body.X + body.W + shift*.3, Y: bounds.Y, W: shift * .4, H: bounds.H}
}

// paintDuoSide draws a panel's side behind its front, in the panel's plane.
func paintDuoSide(p *n.Painter, body n.Rect, radii [4]float32, shift float32) {
	side := body
	side.X += shift
	p.FillPath(simulatorRoundedPath(side, radii), simulatorBezelRim)
}

// Each bitmap owns the decoder planes until that same screen gets a new frame.
type simulatorDuoPicture struct {
	bitmap *n.Bitmap
	frame  *simulatorFrame
}

func (s *simulatorTabView) updateDuoPicture(frame *simulatorFrame) {
	size := frame.size()
	if frame.source.SurfaceWidth > 0 && frame.source.SurfaceHeight > 0 {
		size = image.Pt(frame.source.SurfaceWidth, frame.source.SurfaceHeight)
	}
	picture := &s.duoCoverPicture
	if simulatorDuoInner(float32(size.X), float32(size.Y)) {
		picture = &s.duoInnerPicture
	}
	if picture.bitmap == nil {
		picture.bitmap = n.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1)))
	}
	picture.bitmap.UpdateYUV(frame.video)
	if picture.frame != frame {
		picture.frame.recycle()
	}
	picture.frame = frame
}

// Paint the rear leaf first. Until the moving leaf turns through edge-on,
// its outer face covers the corresponding part of the rear leaf.
func (b simulatorBezel) paintDuo(p *n.Painter, l simulatorFrameLayout, cover, inner *n.Bitmap, coverMask, innerMask *simulatorScreenMask, pressed string) {
	panel, body := l.panel, b.body(l)
	cx, cy := panel.X+panel.W/2, panel.Y+panel.H/2
	leftPlane, rightPlane := l.duoPlanes()
	coverFacing := leftPlane.turn > 90
	edge := b.edge * l.short
	screenRadii := [4]float32{l.short * .065, l.short * .065, l.short * .065, l.short * .065}
	if innerMask != nil && innerMask.radii != [4]float32{} {
		for i, radius := range innerMask.radii {
			screenRadii[i] = radius * l.short
		}
	}
	// Overlap only at the hinge to cover antialiasing between the two projected halves.
	const overlap = 1.5
	rimWidth := max(1, l.short*.0035)
	coverShort := min(panel.W/2, panel.H)
	coverEdge := coverShort * simulatorDuoCoverEdge
	coverCorners := [4]float32{.017, b.corner, b.corner, .017}
	if coverMask != nil && coverMask.radii != [4]float32{} {
		coverCorners = coverMask.radii
	}
	l.inPanel(p, func() {
		if coverFacing {
			// The housing hugs the shared pivot and recedes as the leaves
			// separate. Keep it independent of the perimeter of each leaf.
			remaining := float32(min(1, (leftPlane.turn-90)/55))
			w := coverShort * simulatorDuoHingeWidth * remaining
			housing := n.Rect{X: cx - coverEdge - w*.7, Y: panel.Y - coverEdge + w, W: 1.7 * w, H: panel.H + 2*coverEdge - 2*w}
			p.Transform(rightPlane.transform(), cx, cy, func() {
				p.Fill(housing, n.RGB(60, 62, 67), w*.48)
			})
		}
		drawHalf := func(right, screen bool) {
			half, outer := panel, body
			half.W, outer.W = half.W/2+overlap, outer.W/2+overlap
			outerRadii, innerRadii := [4]float32{}, [4]float32{}
			plane := leftPlane
			insetLeft, insetRight := rimWidth, float32(0)
			back := !right && coverFacing
			if right {
				half.X, outer.X = cx-overlap, cx-overlap
				plane, insetLeft, insetRight = rightPlane, 0, rimWidth
				innerRadii[1], innerRadii[2] = screenRadii[1], screenRadii[2]
				outerRadii[1], outerRadii[2] = screenRadii[1]+edge, screenRadii[2]+edge
				// Tuck the folded leaf behind the cover's rim. Join back to
				// its square inner hinge edge as the right side opens.
				t := float32(max(0, min(1, (l.hinge-simulatorDuoOpeningAngle)/50)))
				if t < 1 {
					mix := func(closed, open float32) float32 { return closed + (open-closed)*t }
					border := max(0, coverEdge-rimWidth)
					outer.X = mix(half.X-border, outer.X)
					outer.Y = mix(half.Y-border, outer.Y)
					outer.W = mix(half.W+2*border-coverShort*.01, outer.W)
					outer.H = mix(half.H+2*border, outer.H)
					for i, radius := range coverCorners {
						innerRadii[i] = mix(radius*coverShort, innerRadii[i])
						outerRadii[i] = mix(radius*coverShort+border, outerRadii[i])
					}
				}
			} else if back {
				half.W = panel.W / 2
				// The cover is a complete display. Its hinge edge becomes the
				// left edge after projection mirrors this leaf.
				for i, index := range [...]int{1, 0, 3, 2} {
					innerRadii[i] = coverCorners[index] * coverShort
					outerRadii[i] = innerRadii[i] + coverEdge
					if index == 0 || index == 3 {
						outerRadii[i] = innerRadii[i] + rimWidth
					}
				}
				outer = n.Rect{X: half.X - coverEdge, Y: half.Y - coverEdge, W: half.W + 2*coverEdge, H: half.H + 2*coverEdge}
				insetRight = rimWidth
			} else {
				innerRadii[0], innerRadii[3] = screenRadii[0], screenRadii[3]
				outerRadii[0], outerRadii[3] = screenRadii[0]+edge, screenRadii[3]+edge
			}
			p.Transform(plane.transform(), cx, cy, func() {
				if screen {
					// The pictures round their own corners: a clip to the
					// outline is a mask made again at each size and turn, every
					// frame of a turn or resize.
					if back {
						if cover == nil {
							p.FillRadii(half, innerRadii, n.RGB(0, 0, 0))
							return
						}
						mid := half.X + half.W/2
						p.Transform(n.Scaling(-1, 1), mid, cy, func() {
							mirrored := [4]float32{innerRadii[1], innerRadii[0], innerRadii[3], innerRadii[2]}
							dest := simulatorRotateRect(half, mid, cy, l.turns)
							p.Transform(n.Rotation(float32(-l.turns*90)), mid, cy, func() {
								p.ImageRegion(cover, n.Rect{}, dest, n.ImageOptions{Radii: simulatorTurnRadii(mirrored, l.turns)})
							})
							if coverMask != nil {
								p.ImageRegion(coverMask.corners, n.Rect{}, half, n.ImageOptions{Radii: mirrored})
							}
						})
						return
					}
					if inner == nil {
						p.FillRadii(half, innerRadii, n.RGB(0, 0, 0))
						return
					}
					// Each leaf draws its own part of the display and its corners.
					p.Transform(n.Rotation(float32(-l.turns*90)), cx, cy, func() {
						simulatorImagePart(p, inner, l.screen, simulatorRotateRect(half, cx, cy, l.turns), simulatorTurnRadii(innerRadii, l.turns))
					})
					if innerMask != nil {
						simulatorImagePart(p, innerMask.corners, panel, half, innerRadii)
					}
					return
				}
				shift := l.duoSideShift()
				if coverFacing {
					shift *= .45
				}
				if !right {
					shift = -shift
				}
				paintDuoSide(p, outer, outerRadii, shift)
				paintButtons := func(buttonBody n.Rect, buttons []simulatorFrameButton, protrusion, shift float32) {
					fill := n.RGB(118, 121, 130)
					for _, button := range buttons {
						depth, fill := protrusion, fill
						if pressed != "" && pressed == button.action {
							depth, fill = protrusion*.45, n.RGB(150, 153, 161)
						}
						bounds := simulatorDuoSideButton(button.bounds(buttonBody, depth, protrusion), buttonBody, button, shift)
						p.Fill(bounds, fill, min(protrusion, bounds.W/2))
					}
				}
				switch {
				case back:
					// Draw on the visible cover edge, mirrored with the cover
					// image. The rear leaf's buttons can be occluded when shut.
					mid := half.X + half.W/2
					p.Transform(n.Scaling(-1, 1), mid, cy, func() {
						paintButtons(outer, b.buttons, coverShort*simulatorDuoButtonDepth, 0)
					})
				case right && !coverFacing:
					paintButtons(body, simulatorDuoInnerButtons, l.short*.009, shift)
				}
				p.FillPath(simulatorRoundedPath(outer, outerRadii), simulatorBezelRim)
				outer.X += insetLeft
				outer.Y += rimWidth
				outer.W -= insetLeft + insetRight
				outer.H -= 2 * rimWidth
				for i, radius := range outerRadii {
					outerRadii[i] = max(0, radius-rimWidth)
				}
				p.FillPath(simulatorRoundedPath(outer, outerRadii), simulatorBezelBlack)
			})
		}
		drawHalf(true, false)
		if coverFacing {
			drawHalf(true, true)
		}
		drawHalf(false, false)
		if !coverFacing {
			// Both inner screens must cover the overlapping casing. Putting
			// either casing over the other screen leaves a dark hinge line.
			drawHalf(true, true)
		}
		drawHalf(false, true)
	})
}
