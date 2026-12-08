package main

import (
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
	if !s.hingeRequested.IsZero() {
		return s.hingeTarget
	}
	return s.hingeAngle
}

func (d *desktop) setSimulatorHinge(state *simulatorTabView, angle float64) {
	conn := state.connection
	if conn == nil || !state.inputReady || !state.bezel.duo || angle == state.displayedHinge() {
		return
	}
	d.releaseSimulatorTouch(state)
	now := time.Now()
	state.hingeTarget, state.hingeRequested = angle, now
	state.hingePreviewUntil = now.Add(simulatorDuoHandoffWindow)
	if state.hingeSettle != nil {
		state.hingeSettle.Stop()
	}
	state.hingeSettle = time.AfterFunc(3*time.Second, func() {
		mygo.RunOnMain(func() {
			if state.connection == conn && state.hingeRequested == now {
				// Motion samples may stop just before the guest reaches its intermediate target.
				if math.Abs(state.hingeAngle-angle) <= 6 {
					state.hingeAngle = angle
				}
				state.hingeRequested = time.Time{}
				d.window.Invalidate()
			}
		})
	})
	command := simulatorCommand{
		method: "simulator.input",
		input: c.SimulatorInput{
			Device: conn.device, Owner: conn.owner, Action: "hinge",
			Value: strconv.FormatFloat(angle, 'f', 1, 64),
		},
		report: true,
	}
	// A slider can outpace HID writes. Keep only the latest unsent angle.
	select {
	case <-conn.hinge:
	default:
	}
	conn.hinge <- command
	d.window.Invalidate()
}

func (d *desktop) simulatorHingeSlider(ctx *n.Context, state *simulatorTabView, visible bool, opacity float32) {
	t := d.theme
	percent := math.Round(state.displayedHinge() / 1.8)
	row := n.Row(ctx).AlignSelf(n.Center).AlignItems(n.Center).Gap(6).Padding(2, 8).Height(simulatorHingeSliderHeight).Shrink(0).Opacity(opacity)
	if !visible {
		row.IgnoreInput(true).AccessHidden(true)
	}
	row.Children(func() {
		values := []float64{percent}
		label := d.tr.SimulatorHingeAngle()
		t.Slider(ctx, &values, u.SliderOptions{
			Label: label, ThumbLabels: []string{label}, Controlled: true, Disabled: !visible || !state.inputReady,
			OnValueChange: func(values []float64) {
				state.hingeDirectUntil = time.Now().Add(120 * time.Millisecond)
				d.setSimulatorHinge(state, values[0]*1.8)
			},
		}).Width(68)
		n.Text(ctx, strconv.Itoa(int(percent))+"%").Width(32).TextAlign(n.End).
			FontSize(t.SmallFontSize()).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
	})
}

func (d *desktop) simulatorHingeButtons(ctx *n.Context, state *simulatorTabView) {
	t, tr := d.theme, d.tr
	angle := state.displayedHinge()
	for _, preset := range [...]struct {
		angle       float64
		label, icon string
	}{
		{0, tr.SimulatorHingeClosed(), "DuoClosedIcon"},
		{90, tr.SimulatorHingeHalfOpen(), "DuoHalfOpenIcon"},
		{180, tr.SimulatorHingeOpen(), "DuoOpenIcon"},
	} {
		key := ctx.Key(preset.icon)
		button := t.Button(key, u.ButtonOptions{
			Variant: u.ButtonToggle, Size: "icon-sm", Label: preset.label, Disabled: !state.inputReady,
			Selected: math.Abs(angle-preset.angle) < 1.8,
			Children: func() { n.Icon(key, icons.Get(preset.icon, false)).Size(16, 16) },
		}).FocusRingOffset(-2)
		if t.Tooltip(key, button, preset.label).Clicked() {
			state.hingeDirectUntil = time.Time{}
			d.setSimulatorHinge(state, preset.angle)
		}
	}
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

// Panel projection and its inverse share the same hinge origin and perspective.
func (l simulatorFrameLayout) duoProjection() (angle, distance, cosine, sine float32) {
	angle = float32((180 - max(l.hinge, 35)) / 2)
	s, c := math.Sincos(float64(angle) * math.Pi / 180)
	return angle, l.panel.W * 3.8, float32(c), float32(s)
}

func (l simulatorFrameLayout) duoPoint(x, y float32, inverse bool) (float32, float32) {
	_, distance, cosine, sine := l.duoProjection()
	if inverse {
		u := x / (cosine + float32(math.Abs(float64(x)))*sine/distance)
		return u, y * (1 - float32(math.Abs(float64(u)))*sine/distance)
	}
	divisor := 1 - float32(math.Abs(float64(x)))*sine/distance
	return x * cosine / divisor, y / divisor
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
		cx, cy := l.screen.X+l.screen.W/2, l.screen.Y+l.screen.H/2
		x, y = simulatorRotatePoint(x-cx, y-cy, -l.extra)
		x, y = x+cx, y+cy
	}
	x -= l.screen.X
	y -= l.screen.Y
	if !l.duoInner {
		return x, y
	}
	x, y = simulatorRotatePoint(x-l.screen.W/2, y-l.screen.H/2, -l.turns)
	x, y = l.duoPoint(x, y, true)
	x, y = simulatorRotatePoint(x, y, l.turns)
	return x + l.screen.W/2, y + l.screen.H/2
}

func (l simulatorFrameLayout) duoButtonBounds(rect n.Rect) n.Rect {
	cx, cy := l.panel.X+l.panel.W/2, l.panel.Y+l.panel.H/2
	left, top := float32(math.Inf(1)), float32(math.Inf(1))
	right, bottom := -left, -top
	for _, x := range [...]float32{rect.X, rect.X + rect.W} {
		for _, y := range [...]float32{rect.Y, rect.Y + rect.H} {
			u, v := l.duoPoint(x-cx, y-cy, false)
			u, v = simulatorRotatePoint(u, v, l.turns)
			left, top = min(left, u), min(top, v)
			right, bottom = max(right, u), max(bottom, v)
		}
	}
	return n.Rect{X: cx + left, Y: cy + top, W: right - left, H: bottom - top}
}

func (b simulatorBezel) paintDuoInner(p *n.Painter, l simulatorFrameLayout, bitmap *n.Bitmap, mask *simulatorScreenMask, pressed string) {
	panel, body := l.panel, b.body(l)
	cx, cy := panel.X+panel.W/2, panel.Y+panel.H/2
	angle, distance, _, _ := l.duoProjection()
	edge := b.edge * l.short
	rim := n.RGB(83, 86, 94)
	screenRadii := [4]float32{l.short * .065, l.short * .065, l.short * .065, l.short * .065}
	if mask != nil && mask.radii != [4]float32{} {
		for i, radius := range mask.radii {
			screenRadii[i] = radius * l.short
		}
	}
	// Overlap only at the hinge to cover antialiasing between the two projected halves.
	const overlap = 1.5
	rimWidth := max(1, l.short*.0035)
	l.inPanel(p, func() {
		drawHalf := func(right, screen bool) {
			half, outer := panel, body
			half.W, outer.W = half.W/2+overlap, outer.W/2+overlap
			outerRadii, innerRadii := [4]float32{}, [4]float32{}
			rotation := angle
			outside := float32(1)
			if right {
				half.X, outer.X = cx-overlap, cx-overlap
				rotation, outside = -angle, 0
				innerRadii[1], innerRadii[2] = screenRadii[1], screenRadii[2]
				outerRadii[1], outerRadii[2] = screenRadii[1]+edge, screenRadii[2]+edge
			} else {
				innerRadii[0], innerRadii[3] = screenRadii[0], screenRadii[3]
				outerRadii[0], outerRadii[3] = screenRadii[0]+edge, screenRadii[3]+edge
			}
			p.Transform(n.RotationY(rotation).Then(n.Perspective(distance)), cx, cy, func() {
				if screen {
					p.ClipPath(simulatorRoundedPath(half, innerRadii), func() {
						p.Transform(n.Rotation(float32(-l.turns*90)), cx, cy, func() {
							p.Image(bitmap, l.screen, n.Contain)
						})
						if mask != nil {
							p.ImageRegion(mask.corners, n.Rect{}, panel, n.ImageOptions{})
						}
					})
					return
				}
				if right {
					protrusion := l.short * .009
					for _, button := range simulatorDuoInnerButtons {
						depth, fill := protrusion, rim
						if pressed != "" && pressed == button.action {
							depth, fill = protrusion*.45, n.RGB(118, 121, 130)
						}
						p.Fill(button.bounds(body, depth, protrusion), fill, protrusion)
					}
				}
				p.FillPath(simulatorRoundedPath(outer, outerRadii), rim)
				outer.X += outside * rimWidth
				outer.Y += rimWidth
				outer.W -= rimWidth
				outer.H -= 2 * rimWidth
				for i, radius := range outerRadii {
					outerRadii[i] = max(0, radius-rimWidth)
				}
				p.FillPath(simulatorRoundedPath(outer, outerRadii), simulatorBezelBlack)
			})
		}
		drawHalf(false, false)
		drawHalf(true, false)
		drawHalf(false, true)
		drawHalf(true, true)
	})
}
