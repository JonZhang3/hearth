package main

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"reflect"
	"testing"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	mygo "github.com/egoist/mygo"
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

func TestSimulatorDuoFirstFrameDoesNotRestartTheFold(t *testing.T) {
	bezel := simulatorBezelForType("com.apple.CoreSimulator.SimDeviceType.iPhone-Duo")
	area := n.Rect{X: 30, Y: 20, W: 700, H: 800}
	now, duration := time.Now(), 200*time.Millisecond
	ease := func(x float32) float32 { return x }
	var motion simulatorPreviewMotion
	closed := bezel.duoMotionLayout(area, 1398, 2034, 0, 0, 0)
	motion.retarget(now, closed, area, 0, false, duration, ease)
	halfOnCover := bezel.duoMotionLayout(area, 1398, 2034, 0, 0, simulatorDuoHalfOpen)
	motion.retarget(now, halfOnCover, area, 0, false, duration, ease)
	halfOnInner := bezel.duoMotionLayout(area, 2854, 2008, 1, 0, simulatorDuoHalfOpen)
	arrived := now.Add(140 * time.Millisecond)
	before := motion.pose(arrived, ease)
	after := motion.retarget(arrived, halfOnInner, area, 0, false, duration, ease)
	if before != after || motion.began != now {
		t.Fatal("the first inner picture restarted the half-open sweep")
	}
	if got := motion.pose(now.Add(duration), ease).hinge; got != simulatorDuoHalfOpen {
		t.Fatalf("the first frame delayed the half-open endpoint: got %.1f°", got)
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

func TestSimulatorDuoKeepsOutgoingScreenUntilIncomingPicture(t *testing.T) {
	now := time.Now()
	for _, transition := range []struct {
		from, to image.Point
	}{
		{image.Pt(16, 24), image.Pt(23, 16)},
		{image.Pt(23, 16), image.Pt(16, 24)},
	} {
		frame := func(size image.Point, luma byte) *simulatorFrame {
			return &simulatorFrame{video: &n.YUVImage{
				Width: size.X, Height: size.Y, Strides: [3]int{size.X},
				Planes: [3][]byte{bytes.Repeat([]byte{luma}, size.X*size.Y)},
			}}
		}
		state := simulatorTabView{bezel: simulatorBezel{duo: true}, hingePreviewUntil: now.Add(time.Second)}
		if state.previewFrame(frame(transition.from, 125), transition.from, now) == nil {
			t.Fatal("outgoing picture was dropped")
		}
		if state.previewFrame(frame(transition.to, 0), transition.to, now) != nil {
			t.Fatal("the incoming black frame replaced the outgoing picture")
		}
		incoming := frame(transition.to, 125)
		if state.previewFrame(incoming, transition.to, now) != incoming {
			t.Fatal("the first valid incoming picture was dropped")
		}
	}
}

func TestSimulatorDuoDragReplacesPendingMovesWithTheReleasedAngle(t *testing.T) {
	d := &desktop{theme: u.NewTheme(false, nil), window: new(mygo.Window)}
	state := simulatorTabView{
		inputReady: true, bezel: simulatorBezel{duo: true},
		connection: &simulatorConnection{hinge: make(chan simulatorCommand, 1)},
	}
	t.Cleanup(func() {
		if state.hingeSettle != nil {
			state.hingeSettle.Stop()
		}
	})
	held := false
	view := n.NewTester(func(ctx *n.Context) {
		n.Column(ctx).Width(100).Children(func() {
			d.simulatorHingeSlider(ctx, &state, true, 1, &held)
		})
	}, 200, 100)
	// The centered 80-point track starts at x=10. Move across the handoff
	// angle while holding the pointer, then release at 80%.
	view.Press(18, 10)
	view.Move(50, 10)
	atHalf := state.displayedHinge()
	select {
	case command := <-state.connection.hinge:
		if command.input.Value != "90.0" || command.report {
			t.Fatalf("held drag sent %+v, want a 90° intermediate write", command)
		}
	default:
		t.Fatal("the device received no angle while the pointer was held")
	}
	view.Move(74, 10)
	if got := state.displayedHinge(); got != 144 || atHalf != 90 {
		t.Fatalf("the pose did not follow the drag: midpoint %v°, end %v°", atHalf, got)
	}
	view.Release(74, 10)
	select {
	case command := <-state.connection.hinge:
		if command.input.Value != "144.0" || !command.report {
			t.Fatalf("release sent %s°, want 144°", command.input.Value)
		}
	default:
		t.Fatal("release did not submit the final angle")
	}
	if state.hingeDraft != nil || state.displayedHinge() != 144 {
		t.Fatal("the preview did not keep the committed pose while waiting for the guest")
	}

	view.Press(74, 10)
	view.Move(45, 10)
	state.hingeAngle = 100 // Last measurement delivered during the drag.
	view.CancelPress()
	if state.hingeDraft != nil || state.displayedHinge() != 100 || len(state.connection.hinge) != 0 {
		t.Fatal("cancel did not stop sending and reconcile to the device")
	}
}

func TestSimulatorDuoOnlyPresentsTheCurrentDisplayMount(t *testing.T) {
	now := time.Now()
	size := image.Pt(16, 24)
	frame := func(id string, mount uint64, luma byte) *simulatorFrame {
		return &simulatorFrame{
			source: simulatorVideoSource{DisplayID: id, Mount: mount},
			video: &n.YUVImage{Width: size.X, Height: size.Y, Strides: [3]int{size.X},
				Planes: [3][]byte{bytes.Repeat([]byte{luma}, size.X*size.Y)}},
		}
	}
	cover := frame("cover", 1, 125)
	state := simulatorTabView{
		bezel: simulatorBezel{duo: true}, shownFrame: cover, paintedLit: true,
		hingePreviewUntil: now.Add(time.Second),
		duoDisplay:        simulatorDuoDisplay{geometry: c.SimulatorResult{DisplayID: "cover", Width: 16, Height: 24}},
	}
	dimmed := frame("cover", 1, 64)
	if got := state.previewFrame(dimmed, size, now); got != dimmed {
		t.Fatal("the outgoing display's visible transition frame was suppressed")
	}
	inner := frame("inner", 2, 0)
	if state.previewFrame(inner, size, now) != nil {
		t.Fatal("video arriving before the display report replaced the cover")
	}
	state.duoDisplay.geometry.DisplayID = "inner"
	state.duoDisplay.geometry.Transitioning = true
	if state.previewFrame(nil, size, now) != nil || !state.simulatorDisplayWaiting() {
		t.Fatal("the unconfirmed incoming dark frame replaced the cover")
	}
	state.duoDisplay.geometry.Transitioning = false
	if state.previewFrame(nil, size, now) != inner {
		t.Fatal("a settled display's intentionally dark first picture stayed hidden")
	}
	state.shownFrame = inner
	state.duoDisplay.geometry.DisplayID = "cover"
	if state.previewFrame(frame("cover", 1, 125), size, now) != nil {
		t.Fatal("an older mount reached the screen after reversing the fold")
	}
	back := frame("cover", 3, 125)
	if state.previewFrame(back, size, now) != back {
		t.Fatal("the current cover frame stayed hidden after reversing the fold")
	}
}

func TestSimulatorDuoReversalRetainsCoverUntilCloseSettles(t *testing.T) {
	now := time.Now()
	outgoing := &simulatorFrame{
		source: simulatorVideoSource{DisplayID: "inner", Mount: 2},
		video:  &n.YUVImage{Width: 2854, Height: 2008},
	}
	state := simulatorTabView{
		bezel: simulatorBezel{duo: true}, hingeRequested: now, hingeTarget: 0,
		width: 1398, height: 2034, scale: 2,
		duoDisplay: simulatorDuoDisplay{geometry: c.SimulatorResult{DisplayID: "inner", Width: 2853, Height: 2007}},
	}
	if state.canPresentSimulatorSource(outgoing) {
		t.Fatal("the outgoing sweep could replace the cover after a final close")
	}
	cover := &simulatorFrame{
		source: simulatorVideoSource{DisplayID: "cover", Mount: 3},
		video:  &n.YUVImage{Width: 1398, Height: 2034},
	}
	turns := 0
	geometry := c.SimulatorResult{DisplayID: "cover", Width: 1398, Height: 2034, Scale: 2, QuarterTurns: &turns, Transitioning: true}
	d := &desktop{}
	d.updateSimulatorGeometry(&state, &geometry)
	if state.duoDisplay.waitUntil.IsZero() || !state.canPresentSimulatorSource(cover) || !state.geometryPending {
		t.Fatal("the reversal must allow the incoming cover while keeping touch blocked until settle")
	}
}

func TestSimulatorDuoDualFeedKeepsTheCurrentSwitchFrame(t *testing.T) {
	var queue simulatorFrames
	t.Cleanup(queue.clear)
	picture := func(feed string, timestamp uint64, luma byte) *simulatorFrame {
		return &simulatorFrame{
			source: simulatorVideoSource{Feed: feed, DisplayID: feed, Timestamp: timestamp},
			video: &n.YUVImage{Width: 16, Height: 16, Strides: [3]int{16},
				Planes: [3][]byte{bytes.Repeat([]byte{luma}, 256)}},
		}
	}
	outgoing := picture("cover", 20, 100)
	stale := picture("inner", 10, 100)
	queue.offer(stale)
	dimmed := picture("cover", 31, 64)
	queue.offer(dimmed)
	display := c.SimulatorResult{DisplayID: "inner", Transitioning: true, DisplayObservedAt: 30}
	if got, _ := queue.takeDuo(display, outgoing, 30, true); got != dimmed {
		t.Fatal("the previous inner session hid a visible outgoing transition frame")
	}
	queue.offer(picture("inner", 32, 0))
	if got, _ := queue.takeDuo(display, dimmed, 30, true); got != nil {
		t.Fatal("the not-yet-lit inner display flashed black")
	}
	lit := picture("inner", 35, 125)
	queue.offer(lit)
	if got, _ := queue.takeDuo(display, dimmed, 30, true); got != lit {
		t.Fatal("the first live inner picture waited for input to settle")
	}
	display = c.SimulatorResult{DisplayID: "cover", DisplayObservedAt: 40}
	queue.offer(picture("cover", 39, 125))
	if got, _ := queue.takeDuo(display, lit, 40, true); got != nil {
		t.Fatal("the first fold's cover frame came back after reversing")
	}
	dark := picture("cover", 41, 0)
	queue.offer(dark)
	if got, _ := queue.takeDuo(display, lit, 40, true); got != dark {
		t.Fatal("the settled cover's intentional dark picture stayed hidden")
	}
}

func TestSimulatorDuoKeepsEachScreenPictureAcrossDisplayChanges(t *testing.T) {
	var state simulatorTabView
	frame := func(w, h int, inner bool) *simulatorFrame {
		source := simulatorVideoSource{SurfaceWidth: 1398, SurfaceHeight: 2034}
		if inner {
			source.SurfaceWidth, source.SurfaceHeight = 2007, 2853
		}
		return &simulatorFrame{source: source, video: &n.YUVImage{
			Width: w, Height: h, Strides: [3]int{w, w},
			Planes: [3][]byte{make([]byte, w*h), make([]byte, w*h/2)},
		}}
	}
	cover := frame(16, 24, false)
	state.updateDuoPicture(cover)
	if state.duoInnerPicture.bitmap != nil {
		t.Fatal("cover video was used for an inner screen that had no picture")
	}
	inner := frame(24, 16, true)
	state.updateDuoPicture(inner)
	coverBitmap := state.duoCoverPicture.bitmap
	if cover.recycled || state.duoCoverPicture.frame != cover || coverBitmap == state.duoInnerPicture.bitmap {
		t.Fatal("incoming inner video replaced or released the cover picture")
	}
	state.updateDuoPicture(frame(16, 24, false))
	if !cover.recycled || inner.recycled || state.duoInnerPicture.frame != inner || state.duoCoverPicture.bitmap != coverBitmap {
		t.Fatal("reopening the cover failed to update its bitmap independently")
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
