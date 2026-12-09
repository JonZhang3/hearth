package main

import (
	"context"
	"image"
	"image/color"
	"reflect"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

// A device running elsewhere, such as one opened in Simulator.app, must not be
// taken over: when the chosen device stops, the view stops routing input to it
// and waits for the user to connect another.
func TestSimulatorRefreshStopsRoutingInputToThePreviousDeviceWithoutTakingAnother(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	state := simulatorTabView{
		selected: "previous", connection: &simulatorConnection{device: "previous", ctx: ctx, cancel: cancel}, inputReady: true,
		devices: []c.SimulatorDevice{{ID: "previous", State: "Shutdown"}, {ID: "elsewhere", State: "Booted"}},
	}
	if !state.reconcileSelection() || state.selected != "" || ctx.Err() == nil || state.inputReady || state.connection != nil {
		t.Fatal("the stopped device must be forgotten without keeping it available for input")
	}
	if state.reconcileSelection() || state.selected != "" {
		t.Fatal("a device the user did not connect must not be selected")
	}
}

func TestSimulatorFrameRejectsTouchesOutsideVisibleDisplayAfterRotationAndZoom(t *testing.T) {
	coverage := image.NewAlpha(image.Rect(0, 0, 4, 8))
	for y := range 8 {
		for x := range 4 {
			coverage.SetAlpha(x, y, color.Alpha{A: 255})
		}
	}
	coverage.SetAlpha(0, 0, color.Alpha{})
	mask := newSimulatorScreenMask(coverage)
	bezel := simulatorBezelForType("com.apple.CoreSimulator.SimDeviceType.iPhone-17")
	for _, zoom := range []float32{.75, 1, 1.25} {
		for turns, cutout := range [][2]float32{{.1, .1}, {.9, .1}, {.9, .9}, {.1, .9}} {
			width, height := 400*zoom, 800*zoom
			if turns%2 == 1 {
				width, height = height, width
			}
			frameWidth, frameHeight := bezel.frameSize(width, height, turns)
			layout := bezel.layout(n.Rect{X: 25, Y: 45, W: frameWidth, H: frameHeight}, width, height, turns, 0)
			w, h := layout.screen.W, layout.screen.H
			if layout.visible(cutout[0]*w, cutout[1]*h, bezel, mask) || layout.visible(-1, h/2, bezel, mask) {
				t.Fatalf("touch through the bezel at zoom %.2f, rotation %d", zoom, turns)
			}
			if !layout.visible(w/2, h/2, bezel, mask) || !layout.visible((1-cutout[0])*w, (1-cutout[1])*h, bezel, mask) {
				t.Fatalf("visible screen stopped accepting touches at zoom %.2f, rotation %d", zoom, turns)
			}
		}
	}
}

func TestSimulatorHardwareButtonsKeepTheirEdgeAndDoNotInterceptScreenTouches(t *testing.T) {
	for _, model := range []struct {
		name          string
		volume, power simulatorFrameEdge
	}{
		{"iPhone-17", simulatorLeftEdge, simulatorRightEdge},
		{"iPhone-SE-3rd-generation", simulatorLeftEdge, simulatorRightEdge},
		{"iPad-Pro-11-inch-M4", simulatorRightEdge, simulatorTopEdge},
		{"iPad-mini-A17-Pro", simulatorTopEdge, simulatorTopEdge},
	} {
		t.Run(model.name, func(t *testing.T) {
			bezel := simulatorBezelForType(model.name)
			want := map[string]simulatorFrameEdge{"lock": model.power, "volumeUp": model.volume, "volumeDown": model.volume}
			for _, button := range bezel.buttons {
				if button.action == "" {
					continue
				}
				edge, ok := want[button.action]
				if !ok || button.edge != edge {
					t.Fatalf("unexpected action or edge for %+v", button)
				}
				delete(want, button.action)
				for turns := range 4 {
					w, h := float32(300), float32(600)
					if turns%2 != 0 {
						w, h = h, w
					}
					layout := bezel.layout(n.Rect{X: 15, Y: 30, W: 500, H: 700}, w, h, turns, 0)
					hit := bezel.buttonHit(layout, button)
					centerX, centerY := hit.X+hit.W/2, hit.Y+hit.H/2
					edges := [4]bool{
						centerX < layout.screen.X, centerY < layout.screen.Y,
						centerX > layout.screen.X+layout.screen.W, centerY > layout.screen.Y+layout.screen.H,
					}
					// Clockwise rotation advances left, top, right, then bottom.
					portraitEdges := [...]int{simulatorLeftEdge: 0, simulatorRightEdge: 2, simulatorTopEdge: 1}
					if !edges[(portraitEdges[button.edge]+turns)%4] {
						t.Fatalf("%s is on the wrong edge after rotating %d quarter turns: %+v", button.action, turns, hit)
					}
					screen := layout.screen
					overlapW := min(hit.X+hit.W, screen.X+screen.W) - max(hit.X, screen.X)
					overlapH := min(hit.Y+hit.H, screen.Y+screen.H) - max(hit.Y, screen.Y)
					if overlapW > .01 && overlapH > .01 {
						t.Fatalf("%s intercepts screen touches after rotating %d quarter turns", button.action, turns)
					}
				}
			}
			if len(want) != 0 {
				t.Fatalf("missing hardware actions: %v", want)
			}
		})
	}
}

func TestSimulatorDragKeepsContactBoundariesWhenTransportFallsBehind(t *testing.T) {
	queue := simulatorTouches{ready: make(chan struct{}, 1)}
	twoFingers := func(phase string, x float64) c.SimulatorInput {
		return c.SimulatorInput{Gesture: "pinch", Value: phase, Contacts: []c.SimulatorContact{{ID: 0, X: x}, {ID: 1, X: 20 - x}}}
	}
	for _, event := range []c.SimulatorInput{twoFingers("down", 1), twoFingers("move", 2), twoFingers("move", 3)} {
		if !queue.offer(event) {
			t.Fatal("the drag was rejected")
		}
	}
	for _, want := range []c.SimulatorInput{twoFingers("down", 1), twoFingers("move", 3)} {
		event, ok := queue.next()
		if !ok || !reflect.DeepEqual(event, want) {
			t.Fatalf("next touch = %+v, want %+v", event, want)
		}
	}
	oneFinger := func(phase string, x float64) c.SimulatorInput {
		return c.SimulatorInput{Value: phase, Contacts: []c.SimulatorContact{{X: x}}}
	}
	for _, event := range []c.SimulatorInput{oneFinger("move", 4), oneFinger("up", 5), oneFinger("down", 6), {Value: "cancel"}} {
		if !queue.offer(event) {
			t.Fatal("the drag boundary was rejected")
		}
	}
	for _, want := range []c.SimulatorInput{oneFinger("up", 5), oneFinger("down", 6), {Value: "cancel"}} {
		event, ok := queue.next()
		if !ok || !reflect.DeepEqual(event, want) {
			t.Fatalf("next touch = %+v, want %+v", event, want)
		}
	}
	if _, ok := queue.next(); ok {
		t.Fatal("a stale move survived the contact release")
	}
}

// Touches are mapped through the device's turn. A fold must keep the turn the
// device made, and the cover's Home Screen stays upright while the device turns.
// The geometry is the helper's report for an iPhone Duo turned once while open.
func TestSimulatorDuoKeepsTheDeviceTurnAcrossAFold(t *testing.T) {
	report := func(width, height float64, turns, device int) *c.SimulatorResult {
		return &c.SimulatorResult{Width: width, Height: height, Scale: 3, QuarterTurns: &turns, DeviceQuarterTurns: &device}
	}
	state := simulatorTabView{bezel: simulatorBezel{duo: true}, width: 2007, height: 2853, scale: 3}
	d := &desktop{}
	d.updateSimulatorGeometry(&state, report(2007, 2853, 2, 1))
	if state.extraTurns != 0 {
		t.Fatalf("the inner display followed the turn, but the preview adds %d turns", state.extraTurns)
	}
	state.width, state.height = 1398, 2034
	d.updateSimulatorGeometry(&state, report(1398, 2034, 0, 1))
	if state.extraTurns != 1 {
		t.Fatalf("folding a turned device shows it turned %d times, want 1", state.extraTurns)
	}
	d.updateSimulatorGeometry(&state, report(1398, 2034, 0, 2))
	if state.extraTurns != 2 {
		t.Fatalf("turning the folded device shows it turned %d times, want 2", state.extraTurns)
	}
}
