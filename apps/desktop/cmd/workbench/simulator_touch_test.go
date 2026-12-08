package main

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"math"
	"reflect"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

func TestSimulatorRefreshStopsRoutingInputToThePreviousDevice(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	state := simulatorTabView{
		selected: "previous", connection: &simulatorConnection{device: "previous", ctx: ctx, cancel: cancel}, inputReady: true,
		devices: []c.SimulatorDevice{{ID: "previous", State: "Shutdown"}, {ID: "replacement", State: "Booted"}},
	}
	state.reconcileSelection()
	if state.selected != "replacement" || ctx.Err() == nil || state.inputReady || state.connection != nil {
		t.Fatal("the replacement must be selected without keeping the old device available for input")
	}
}

func TestSimulatorTabReleasePreservesOtherChatAndReopenedView(t *testing.T) {
	var d desktop
	first := &c.SimulatorTab{WorktreeTabBase: c.WorktreeTabBase{ID: "first"}}
	second := &c.SimulatorTab{WorktreeTabBase: c.WorktreeTabBase{ID: "second"}}
	released := d.simulatorView(first)
	other := d.simulatorView(second)
	released.selected, other.selected = "shared-device", "shared-device"
	released.masks = []*simulatorScreenMask{{}}
	other.masks = []*simulatorScreenMask{{}}
	d.releaseSimulatorView(first.ID, released)
	if len(released.masks) != 0 || len(other.masks) != 1 {
		t.Fatal("releasing a simulator view did not release only its own screen masks")
	}
	if d.simulators[first.ID] != nil || d.simulators[second.ID] != other || other.closed || other.selected != "shared-device" {
		t.Fatal("releasing one tab affected another chat's simulator view")
	}
	reopened := d.simulatorView(first)
	if reopened == released || reopened.recordingOwner == released.recordingOwner {
		t.Fatal("a reopened tab reused the previous recording owner")
	}
	d.releaseSimulatorView(first.ID, released)
	if d.simulators[first.ID] != reopened {
		t.Fatal("late cleanup released the reopened tab")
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

func TestSimulatorPresentationKeepsBothPicturesAcrossOneMissedRefresh(t *testing.T) {
	var queue simulatorFrames
	first := &simulatorFrame{video: &n.YUVImage{Width: 1, Height: 2}}
	last := &simulatorFrame{video: &n.YUVImage{Width: 1, Height: 2}}
	queue.offer(first)
	queue.offer(last)
	if frame, more := queue.take(first.size()); frame != first || !more {
		t.Fatal("the first picture was skipped even though both pictures could still be presented")
	}
	if frame, more := queue.take(last.size()); frame != last || more {
		t.Fatal("the last picture would not become visible after the source went idle")
	}
}

func TestSimulatorDuoScreenHandoffKeepsTheVisibleHeightContinuous(t *testing.T) {
	bezel := simulatorBezelForType("com.apple.CoreSimulator.SimDeviceType.iPhone-Duo")
	area := n.Rect{X: 30, Y: 20, W: 700, H: 800}
	outer := bezel.layout(area, 1398, 2034, 0, 0)
	inner := bezel.layout(area, 2853, 2007, 1, 0)
	inner.hinge = 90
	now, duration := time.Now(), 200*time.Millisecond
	ease := func(x float32) float32 { return x }
	for _, poses := range [][2]simulatorFrameLayout{{outer, inner}, {inner, outer}} {
		var motion simulatorPreviewMotion
		before := motion.retarget(now, poses[0], area, 0, false, duration, ease)
		handoff := motion.retarget(now, poses[1], area, 0, false, duration, ease)
		if math.Abs(float64(before.duoEdgeHeight()-handoff.duoEdgeHeight())) > .01 {
			t.Fatalf("display handoff changed visible height from %.2f to %.2f", before.duoEdgeHeight(), handoff.duoEdgeHeight())
		}
		if settled := motion.pose(now.Add(duration), ease); settled.simulatorFrameLayout != poses[1] {
			t.Fatalf("display handoff settled at %+v, want %+v", settled.simulatorFrameLayout, poses[1])
		}
	}
}

func TestSimulatorDuoKeepsTheLastLitFrameOnlyDuringDisplayHandoff(t *testing.T) {
	now := time.Now()
	size := image.Pt(16, 16)
	black := &simulatorFrame{video: &n.YUVImage{Width: size.X, Height: size.Y, Strides: [3]int{16}, Planes: [3][]byte{make([]byte, 256)}}}
	lit := &simulatorFrame{video: &n.YUVImage{Width: size.X, Height: size.Y, Strides: [3]int{16}, Planes: [3][]byte{bytes.Repeat([]byte{125}, 256)}}}
	state := simulatorTabView{bezel: simulatorBezel{duo: true}, hingePreviewUntil: now.Add(time.Second)}
	if got := state.previewFrame(lit, size, now); got != lit {
		t.Fatal("preview dropped a lit frame")
	}
	if got := state.previewFrame(black, size, now); got != nil {
		t.Fatal("preview replaced the outgoing picture with a black frame")
	}
	if got := state.previewFrame(nil, size, now.Add(time.Second)); got != black {
		t.Fatal("preview suppressed an actual dark screen after the handoff window")
	}
}
