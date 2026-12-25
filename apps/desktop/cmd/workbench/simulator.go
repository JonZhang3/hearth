package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"io"
	"log"
	"math"
	"net"
	"os"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtimeclient"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	mygo "github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// simulatorPreviewFPS is the frame rate the device's screen streams at.
const simulatorPreviewFPS = 60

type simulatorTabView struct {
	worktreeID, threadID, tabID string
	recordingOwner              string
	// selected is the device the user connected. remembered is the one
	// saved with the tab, which returns this view to it.
	selected, remembered string
	rememberFailed       bool
	// mounted is whether the view is presented, and builds counts its panel's
	// builds so only the latest panel's unmount clears it. deviceWatch and
	// watchCancel keep its device list current while it offers devices.
	mounted                          bool
	builds                           uint64
	deviceWatch                      *time.Timer
	watchCancel                      context.CancelFunc
	watchGeneration                  uint64
	devices                          []c.SimulatorDevice
	loading, booting, loaded, closed bool
	shuttingDown                     bool
	helper, inputReady               bool
	error                            string
	environment                      c.SimulatorEnvironment
	connection                       *simulatorConnection
	bitmap                           *n.Bitmap
	duoCoverPicture, duoInnerPicture simulatorDuoPicture
	width, height, scale             float64
	touch                            bool
	touchGesture                     string
	touchPair                        bool
	bezel                            simulatorBezel
	masks                            []*simulatorScreenMask
	screenLayout                     simulatorFrameLayout
	// screenBounds is the screen element's box in the window, last frame.
	screenBounds n.Rect
	// scaleLong is the long side of the video that scale was worked out
	// for: a stream rescaled without geometry keeps the scale it had.
	scaleLong float64
	// screenFocused is whether the screen had the keyboard in the last
	// build. Fitting and zooming build the screen in different containers,
	// a new element, so refocusScreen hands the focus to it.
	screenFocused, refocusScreen bool
	// recordPrompt is a recording's file sheet being shown.
	recordPrompt bool
	// screenshotPrompt is a screenshot's Save As sheet being shown.
	screenshotPrompt     bool
	paintedSize          image.Point
	paintedTurns         int
	paintedExtra         int
	paintedLit           bool
	deferredHandoffFrame *simulatorFrame
	deferredSourceFrame  *simulatorFrame
	shownFrame           *simulatorFrame
	lastFrameAt          time.Time
	paintScale           float32
	nativeLong           float64
	streamWanted         float64
	streamWantedSince    time.Time
	streamRecheck        *time.Timer
	hiddenLimit          *time.Timer
	hingePreviewUntil    time.Time
	screenMotion         simulatorPreviewMotion
	hingeDraft           *float64
	turns                int
	extraTurns           int
	geometryPending      bool
	duoDisplay           simulatorDuoDisplay
	hingeAngle           float64
	hingeTarget          float64
	hingeRequested       time.Time
	hingeRest            *float64
	hingeSettle          *time.Timer
	zoom                 map[string]float64
	zoomViews            map[string]*simulatorZoomView
	clipboards           map[string]bool
	recording            map[string]bool
	recordingStart       map[string]bool
	// recordingSince is when each device's recording started.
	recordingSince map[string]time.Time
	// recordingMP4 is a recording to be converted to the MP4 chosen.
	recordingMP4 map[string]bool
	// recordingDisplay is the screen a foldable's recording captures.
	recordingDisplay map[string]string
	settings         map[string]simulatorDeviceSettings
	refreshCancel    context.CancelFunc
	menus            simulatorMenus
}

// simulatorDuoDisplay tracks which Duo display the simulator reports as
// active and how the preview recovers while its picture is missing.
type simulatorDuoDisplay struct {
	geometry  c.SimulatorResult
	feedSince uint64
	waitUntil time.Time
	// One HID retry, then one keyframe, before the preview reopens.
	hingeRetried, askedForKeyframe bool
	// Trace-only timing.
	feedChangedAt, paintAt time.Time
}

var simulatorTrace = os.Getenv("HEARTH_SIMULATOR_TRACE") == "1"

type simulatorDeviceSettings struct {
	appearance     string
	keyboard, slow *bool
}

type simulatorConnection struct {
	touches             simulatorTouches
	frames              simulatorFrames
	needKeyframe        chan struct{}
	reopenPreview       chan struct{}
	device, owner       string
	touchLimit          int
	ctx                 context.Context
	cancel              context.CancelFunc
	commands            chan simulatorCommand
	hinge               chan simulatorCommand
	clipboardPending    bool
	clipboardSeen       bool
	hostText, guestText string
	droppedNoticeAt     time.Time
	clipboardTicks      int
	lastInput           time.Time
	streamScale         atomic.Uint64
	// drawArmed reports that the screen's Draw asked to be painted again,
	// so Window.Repaint reaches it even while other drawings animate.
	drawArmed atomic.Bool
	rescale   chan float64
	// lastFrame holds when the preview last delivered a frame, in Unix nanoseconds.
	lastFrame      atomic.Int64
	checkingDevice atomic.Bool
	// hidden is set while the tab is out of sight: the preview stays open,
	// and its video is read and dropped instead of decoded.
	hidden atomic.Bool
}

func (c *simulatorConnection) scale() float64 {
	if bits := c.streamScale.Load(); bits != 0 {
		return math.Float64frombits(bits)
	}
	return 1
}

// Keep a short presentation queue so callback bursts can span refreshes without
// accumulating latency when the window cannot present promptly.
type simulatorFrames struct {
	mu    sync.Mutex
	size  image.Point
	queue [2]*simulatorFrame
	feeds map[string]*simulatorFrame
}

func (q *simulatorFrames) offer(frame *simulatorFrame) (changed, wake bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if frame.source.Feed != "" {
		// A dual feed captures one display. Key it by that display, which
		// takeDuo looks up from the simulator's display reports.
		feed := frame.source.DisplayID
		if q.feeds == nil {
			q.feeds = make(map[string]*simulatorFrame, 2)
		}
		previous := q.feeds[feed]
		if previous != nil && previous.source.Timestamp > frame.source.Timestamp {
			frame.recycle()
			return false, false
		}
		wake = previous == nil
		previous.recycle()
		q.feeds[feed] = frame
		return false, wake
	}
	size := frame.size()
	changed = q.size != size
	if changed {
		q.size = size
		q.queue[0].recycle()
		q.queue[1].recycle()
		q.queue = [2]*simulatorFrame{}
	}
	wake = q.queue[0] == nil
	switch {
	case wake:
		q.queue[0] = frame
	case q.queue[1] == nil:
		q.queue[1] = frame
	default:
		q.queue[0].recycle()
		q.queue[0], q.queue[1] = q.queue[1], frame
	}
	return changed, wake
}

// Keep one candidate per panel. An incoming report can authorize a new lit
// picture before input is safe, while the outgoing panel can still animate.
func (q *simulatorFrames) takeDuo(display c.SimulatorResult, shown *simulatorFrame, since uint64, protectDark bool) (frame *simulatorFrame, waitingDark bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	outgoing := ""
	if shown != nil {
		outgoing = shown.source.DisplayID
	}
	target := display.DisplayID
	if frame := q.feeds[target]; frame != nil {
		switch {
		case target != outgoing && frame.source.Timestamp < since:
			frame.recycle()
			delete(q.feeds, target)
		case shown != nil && target == outgoing && frame.source.Timestamp < shown.source.Timestamp:
			frame.recycle()
			delete(q.feeds, target)
		case !frame.blackVideo() || !display.Transitioning &&
			(target == outgoing && !protectDark || target != outgoing && frame.source.Timestamp >= display.DisplayObservedAt):
			delete(q.feeds, target)
			return frame, false
		default:
			waitingDark = target == outgoing
		}
	}
	if outgoing != target {
		frame := q.feeds[outgoing]
		if frame != nil && frame.source.Timestamp < shown.source.Timestamp {
			frame.recycle()
			delete(q.feeds, outgoing)
		} else if frame != nil && !frame.blackVideo() {
			delete(q.feeds, outgoing)
			return frame, false
		}
	}
	return nil, waitingDark
}

func (q *simulatorFrames) clear() {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, frame := range q.feeds {
		frame.recycle()
	}
	clear(q.feeds)
	q.queue[0].recycle()
	q.queue[1].recycle()
	q.queue, q.size = [2]*simulatorFrame{}, image.Point{}
}

func (q *simulatorFrames) take(size image.Point) (frame *simulatorFrame, more bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if size != q.size {
		return nil, false
	}
	frame = q.queue[0]
	q.queue[0], q.queue[1] = q.queue[1], nil
	return frame, q.queue[0] != nil
}

type simulatorCommand struct {
	method   string
	input    c.SimulatorInput
	report   bool
	callback func(c.SimulatorResult)
	settle   func()
}

func (d *desktop) openSimulatorTab() {
	if runtime.GOOS != "darwin" || d.data == nil || d.data.Session == nil {
		return
	}
	session := d.data.Session
	if d.worktreeBusy(session.WorktreeID) {
		return
	}
	d.changeChatView(session.WorktreeID, func(current *c.ChatView) (*c.ChatView, error) {
		var thread *string
		for _, tab := range current.Tabs {
			if sim, ok := tab.(*c.SimulatorTab); ok {
				if !slices.Contains(current.Sidebar.TabIDs, sim.ID) {
					return core.MoveViewTab(current, sim.ID, core.ViewTabMoveTarget{Kind: "sidebar"})
				}
				return core.ActivateViewTab(current, sim.ID)
			}
			if chat, ok := tab.(*c.ChatTab); ok {
				thread = &chat.ThreadID
			}
		}
		view := current.WorktreeID
		if thread != nil {
			view += "/" + *thread
		}
		tab := &c.SimulatorTab{
			ViewTabBase: c.ViewTabBase{ID: uuid.NewSHA1(uuid.NameSpaceOID, []byte("ios-simulator/"+view)).String(), Kind: "simulator", Title: "iOS Simulator", Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
			WorktreeID:  current.WorktreeID, ThreadID: thread,
		}
		return core.InsertViewSidebarTab(current, tab)
	})
}

func (d *desktop) simulatorView(tab *c.SimulatorTab) *simulatorTabView {
	if d.simulators == nil {
		d.simulators = make(map[string]*simulatorTabView)
	}
	if state := d.simulators[tab.ID]; state != nil {
		return state
	}
	state := &simulatorTabView{
		worktreeID: tab.WorktreeID, recordingOwner: uuid.NewString(),
		zoom: make(map[string]float64), zoomViews: make(map[string]*simulatorZoomView), clipboards: make(map[string]bool),
		recording: make(map[string]bool), recordingStart: make(map[string]bool), recordingSince: make(map[string]time.Time), recordingMP4: make(map[string]bool), recordingDisplay: make(map[string]string), settings: make(map[string]simulatorDeviceSettings),
	}
	if tab.ThreadID != nil {
		state.threadID = *tab.ThreadID
	}
	state.tabID, state.selected, state.remembered = tab.ID, tab.DeviceID, tab.DeviceID
	d.simulators[tab.ID] = state
	return state
}

func (d *desktop) refreshSimulator(state *simulatorTabView) {
	if state.loading || state.shuttingDown || state.closed || d.client == nil {
		return
	}
	state.loading = true
	ctx, cancel := context.WithCancel(context.Background())
	state.refreshCancel = cancel
	client := d.client
	go func() {
		defer cancel()
		var result c.SimulatorResult
		err := client.Request(ctx, "simulator.environment", c.SimulatorInput{}, &result)
		mygo.RunOnMain(func() {
			if ctx.Err() != nil {
				return
			}
			state.loading, state.loaded = false, true
			state.refreshCancel = nil
			state.environment = c.SimulatorEnvironment{Status: c.SimulatorEnvironmentCheckFailed}
			if err == nil && result.Environment != nil {
				state.environment = *result.Environment
			}
			if state.environment.Status == c.SimulatorEnvironmentReady {
				state.error, state.devices, state.helper = "", result.Devices, result.Helper
				state.pruneZoomViews()
				d.reconcileSimulatorSelection(state)
			} else if status := state.environment.Status; status != c.SimulatorEnvironmentCheckFailed {
				// Keep the chosen device until a ready list shows it stopped.
				state.devices, state.helper = nil, false
				state.disconnect()
			}
			d.window.Invalidate()
		})
	}()
}

func (s *simulatorTabView) cancelRefresh() {
	if s.refreshCancel != nil {
		s.refreshCancel()
		s.refreshCancel = nil
		s.loading = false
	}
	s.stopDeviceWatch()
}

// simulatorDevicePollInterval paces the device list while a view offers
// devices. Devices start and stop in other apps without notifying Hearth.
const simulatorDevicePollInterval = 3 * time.Second

// offersDevices reports whether the view shows devices to connect, which
// therefore must follow devices started or stopped elsewhere.
func (s *simulatorTabView) offersDevices() bool {
	return s.mounted && !s.closed && s.loaded && !s.loading && !s.booting && !s.shuttingDown &&
		s.connection == nil && s.environment.Status == c.SimulatorEnvironmentReady
}

func (s *simulatorTabView) stopDeviceWatch() {
	if s.deviceWatch != nil {
		s.deviceWatch.Stop()
		s.deviceWatch = nil
	}
	if s.watchCancel != nil {
		s.watchCancel()
		s.watchCancel = nil
	}
	s.watchGeneration++
}

// watchSimulatorDevices schedules the next device list while the view offers
// devices and the window can show them.
func (d *desktop) watchSimulatorDevices(state *simulatorTabView) {
	if state.deviceWatch != nil || state.watchCancel != nil || !state.offersDevices() || d.client == nil {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(simulatorDevicePollInterval, func() {
		mygo.RunOnMain(func() {
			if state.deviceWatch != timer {
				return
			}
			state.deviceWatch = nil
			if !state.offersDevices() {
				return
			}
			if !d.window.IsVisible() || d.window.IsMinimized() {
				d.watchSimulatorDevices(state)
				return
			}
			d.pollSimulatorDevices(state)
		})
	})
	state.deviceWatch = timer
}

func (d *desktop) pollSimulatorDevices(state *simulatorTabView) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	state.watchGeneration++
	generation := state.watchGeneration
	state.watchCancel = cancel
	client := d.client
	go func() {
		defer cancel()
		var result c.SimulatorResult
		err := client.Request(ctx, "simulator.list", c.SimulatorInput{}, &result)
		mygo.RunOnMain(func() {
			// A stop, boot, refresh, or newer poll since the request owns the list.
			if generation != state.watchGeneration {
				return
			}
			state.watchCancel = nil
			if err == nil && len(result.Devices) == 0 && state.offersDevices() {
				// The environment reports what to do when no device is left.
				d.refreshSimulator(state)
				return
			}
			if err == nil && state.offersDevices() && (!slices.Equal(state.devices, result.Devices) || state.helper != result.Helper) {
				state.devices, state.helper = result.Devices, result.Helper
				state.pruneZoomViews()
				d.reconcileSimulatorSelection(state)
				d.window.Invalidate()
			}
			d.watchSimulatorDevices(state)
		})
	}()
}

func (s *simulatorTabView) isBooted(id string) bool {
	for _, device := range s.devices {
		if device.ID == id {
			return device.State == "Booted"
		}
	}
	return false
}

// reconcileSelection forgets the chosen device once it is no longer running.
// It never chooses another: a device running elsewhere, such as one opened in
// Simulator.app, is connected only when the user asks.
func (s *simulatorTabView) reconcileSelection() (forgot bool) {
	if s.booting || s.selected == "" || s.isBooted(s.selected) {
		return false
	}
	s.switchDevice("")
	return true
}

func (d *desktop) reconcileSimulatorSelection(state *simulatorTabView) {
	if state.reconcileSelection() {
		d.rememberSimulatorDevice(state, "")
	}
}

// rememberSimulatorDevice saves the device the user connected with the tab,
// so returning to the view reconnects it while it still runs.
func (d *desktop) rememberSimulatorDevice(state *simulatorTabView, id string) {
	if state.remembered == id && !state.rememberFailed || state.closed || d.quitRequest != nil || d.client == nil {
		return
	}
	state.remembered, state.rememberFailed = id, false
	worktree, tab, client := state.worktreeID, state.tabID, d.client
	// The tab's view may be a Chat in the background, so the Runtime writes
	// the view that holds the tab rather than the presented one.
	d.worktreeWrites = append(d.worktreeWrites, viewWrite{
		worktreeID: worktree,
		run: func(ctx context.Context) (*c.ChatView, error) {
			return client.SetSimulatorDevice(ctx, worktree, tab, id)
		},
		settled: func(err error) {
			if err != nil && state.remembered == id {
				// The next choice must be written even if it repeats this one.
				state.rememberFailed = true
				log.Printf("hearth: save iOS Simulator device: %v", err)
			}
		},
	})
	d.flushWorktreeWrites()
}

// disconnectSimulator ends this view's preview and leaves the device running.
func (d *desktop) disconnectSimulator(state *simulatorTabView) {
	if state.booting || state.shuttingDown || state.selected == "" {
		return
	}
	state.switchDevice("")
	d.rememberSimulatorDevice(state, "")
	d.window.Invalidate()
}

func (s *simulatorTabView) switchDevice(id string) {
	// A list requested before the choice could undo it.
	s.stopDeviceWatch()
	s.disconnect()
	s.selected, s.error = id, ""
}

func (d *desktop) selectSimulator(state *simulatorTabView, id string) {
	if d.quitRequest != nil || state.booting || state.shuttingDown || id == state.selected && state.connection != nil {
		return
	}
	state.switchDevice(id)
	d.rememberSimulatorDevice(state, id)
	if state.isBooted(id) {
		d.window.Invalidate()
		return
	}
	state.booting = true
	client := d.client
	// Keep an accepted boot from racing the final device shutdown.
	d.runCloseWork(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		var result c.SimulatorResult
		err := client.Request(ctx, "simulator.boot", c.SimulatorInput{Device: id}, &result)
		for err == nil {
			if err = client.Request(ctx, "simulator.list", c.SimulatorInput{}, &result); err != nil {
				break
			}
			ready := false
			for _, device := range result.Devices {
				ready = ready || device.ID == id && device.State == "Booted"
			}
			if ready {
				break
			}
			select {
			case <-ctx.Done():
				err = ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
		}
		mygo.RunOnMain(func() {
			state.booting = false
			if err != nil {
				state.error = d.tr.UserError(err, "userErrors.simulator")
			} else {
				state.devices = result.Devices
				state.pruneZoomViews()
			}
			d.window.Invalidate()
		})
	})
}

// pruneZoomViews forgets how devices no longer listed were zoomed into.
func (s *simulatorTabView) pruneZoomViews() {
	for id := range s.zoomViews {
		if !slices.ContainsFunc(s.devices, func(device c.SimulatorDevice) bool { return device.ID == id }) {
			delete(s.zoomViews, id)
		}
	}
}

func (d *desktop) shutdownSelectedSimulator(state *simulatorTabView) {
	id := state.selected
	if d.client == nil || d.quitRequest != nil || state.booting || state.shuttingDown || !state.isBooted(id) {
		return
	}
	state.shuttingDown = true
	state.cancelRefresh()
	state.disconnect()
	// The Runtime finishes the device's recording as it shuts down: each
	// view recording it collects its video into the capture tray.
	for _, view := range d.simulators {
		d.finishSimulatorRecording(view.recordingOwner, view, id)
	}
	d.simulatorMedia(state, "simulator.shutdownDevice", c.SimulatorInput{Device: id}, func(_ c.SimulatorResult, err error) {
		state.shuttingDown = false
		if err == nil {
			for _, view := range d.simulators {
				// A recording still starting is collected as its start returns.
				delete(view.recording, id)
				delete(view.recordingSince, id)
				for i := range view.devices {
					if view.devices[i].ID == id {
						view.devices[i].State = "Shutdown"
					}
				}
				if view.selected == id {
					view.cancelRefresh()
					view.switchDevice("")
					d.rememberSimulatorDevice(view, "")
				}
			}
		}
		d.refreshSimulator(state)
	})
}

func (d *desktop) finishSimulatorRecordingsBeforeClose() bool {
	for _, state := range d.simulators {
		for id := range state.recording {
			d.finishSimulatorRecording(state.recordingOwner, state, id)
		}
	}
	if d.closeOperations != 0 {
		return false
	}
	request := d.quitRequest
	if d.simulatorSaving == 0 || request.quitNow {
		return true
	}
	// Most videos are saved within a moment of their stop. Converting or
	// joining one can take minutes: then the user chooses whether to wait.
	now := time.Now()
	if request.savingSince.IsZero() {
		request.savingSince = now
		time.AfterFunc(simulatorSaveCloseDelay, func() { mygo.RunOnMain(d.resumeApplicationClose) })
	}
	if !request.asked && now.Sub(request.savingSince) >= simulatorSaveCloseDelay {
		request.asked = true
		d.simulatorSaveClose.open = true
		d.window.Invalidate()
	}
	return false
}

// simulatorSaveCloseDelay is how long a quit waits for recordings being
// saved before it asks whether to wait for them.
const simulatorSaveCloseDelay = 1500 * time.Millisecond

type simulatorSaveCloseState struct {
	dialog u.DialogState
	open   bool
}

// simulatorSaveCloseDialog asks a quit that waits for recordings being
// saved whether to keep waiting, or quit and keep them unconverted.
func (d *desktop) simulatorSaveCloseDialog(ctx *n.Context) {
	state, request := &d.simulatorSaveClose, d.quitRequest
	if state.open && (request == nil || d.simulatorSaving == 0) {
		state.open = false
	}
	t, tr := d.theme, d.tr
	t.DialogContent(ctx, &state.dialog, &state.open, u.DialogOptions{
		Title: tr.SimulatorSavingRecordingTitle(), Description: tr.SimulatorSavingRecordingDescription(), HideCloseButton: true,
		AllowDismiss: func(u.DialogDismissReason) bool { return false },
	}, func(n.Element) {
		t.DialogHeader(ctx).Children(func() {
			t.DialogTitle(ctx, tr.SimulatorSavingRecordingTitle())
			t.DialogDescription(ctx, tr.SimulatorSavingRecordingDescription())
		})
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.SimulatorQuitNow(), Variant: u.ButtonOutline}).Clicked() {
				state.open = false
				request.quitNow = true
				d.resumeApplicationClose()
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.SimulatorWaitForRecording()}).Clicked() {
				state.open = false
			}
		})
	})
}

func (d *desktop) checkSimulatorsBeforeClose() bool {
	if runtime.GOOS != "darwin" || d.client == nil {
		return true
	}
	client, request := d.client, d.quitRequest
	return d.runQuitStep(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		var running bool
		if err := client.Request(ctx, "simulator.hasOwnedDevices", struct{}{}, &running); err != nil {
			log.Printf("Check for running iOS simulators: %v", err)
			return
		}
		mygo.RunOnMain(func() { request.simulatorsRunning = running })
	})
}

func (d *desktop) finishSimulatorsBeforeClose() bool {
	if d.client == nil || !d.quitRequest.simulatorsRunning {
		return true
	}
	if !d.quitRequest.stepStarted {
		for _, state := range d.simulators {
			state.disconnect()
		}
	}
	client := d.client
	return d.runQuitStep(func() {
		if err := requestSimulatorShutdown(client); err != nil {
			log.Printf("Shut down iOS simulators: %v", err)
		}
	})
}

func requestSimulatorShutdown(client *runtimeclient.Client) error {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	return client.Request(ctx, "simulator.shutdownOwned", struct{}{}, nil)
}

func (s *simulatorTabView) disconnect() {
	if s.hingeSettle != nil {
		s.hingeSettle.Stop()
		s.hingeSettle = nil
	}
	if s.streamRecheck != nil {
		s.streamRecheck.Stop()
		s.streamRecheck = nil
	}
	if s.hiddenLimit != nil {
		s.hiddenLimit.Stop()
		s.hiddenLimit = nil
	}
	s.paintScale, s.nativeLong, s.streamWanted = 0, 0, 0
	if conn := s.connection; conn != nil {
		conn.cancel()
		s.connection = nil
	}
	s.bitmap = nil
	s.duoCoverPicture, s.duoInnerPicture = simulatorDuoPicture{}, simulatorDuoPicture{}
	s.masks = nil
	s.screenLayout = simulatorFrameLayout{}
	s.paintedSize, s.paintedTurns, s.paintedExtra = image.Point{}, 0, 0
	s.deferredSourceFrame.recycle()
	s.deferredHandoffFrame.recycle()
	s.deferredSourceFrame = nil
	s.paintedLit, s.deferredHandoffFrame, s.shownFrame, s.hingePreviewUntil = false, nil, nil, time.Time{}
	s.screenMotion = simulatorPreviewMotion{}
	s.hingeDraft, s.hingeRest = nil, nil
	s.turns, s.extraTurns = 0, 0
	s.geometryPending = false
	s.duoDisplay = simulatorDuoDisplay{}
	s.width, s.height, s.scale, s.scaleLong = 0, 0, 0, 0
	s.touch, s.inputReady = false, false
	s.touchGesture, s.touchPair = "", false
}

func (d *desktop) connectSimulator(state *simulatorTabView) {
	if d.quitRequest != nil || state.shuttingDown || state.connection != nil || !state.helper || !state.isBooted(state.selected) || state.error != "" || d.client == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	conn := &simulatorConnection{
		device: state.selected, owner: uuid.NewString(), ctx: ctx, cancel: cancel,
		commands: make(chan simulatorCommand, 256), hinge: make(chan simulatorCommand, 1),
		needKeyframe: make(chan struct{}, 1), reopenPreview: make(chan struct{}, 1), rescale: make(chan float64, 1),
		touches: simulatorTouches{ready: make(chan struct{}, 1)},
	}
	state.connection = conn
	state.hingeAngle, state.hingeTarget, state.hingeRequested = 0, 0, time.Time{}
	for _, device := range state.devices {
		if device.ID != conn.device {
			continue
		}
		state.bezel = simulatorBezelForType(device.TypeID)
		if device.Profile != "" {
			duo := state.bezel.duo
			go func() {
				masks := loadSimulatorScreenMasks(ctx, device.Profile, duo)
				if len(masks) != 0 && ctx.Err() == nil {
					mygo.RunOnMain(func() {
						if state.connection == conn {
							state.masks = masks
							d.window.Repaint()
						}
					})
				}
			}()
		}
		break
	}
	client := d.client
	go func() {
		for {
			var command simulatorCommand
			select {
			case <-ctx.Done():
				return
			case command = <-conn.commands:
			case command = <-conn.hinge:
			}
			if ctx.Err() != nil {
				return
			}
			var result c.SimulatorResult
			err := client.Request(ctx, command.method, command.input, &result)
			if err != nil && command.report {
				if devices, stopped := simulatorDeviceStopped(ctx, client, conn.device); stopped {
					mygo.RunOnMain(func() { d.forgetStoppedSimulator(state, conn, devices) })
					return
				}
			}
			if simulatorTrace && command.input.Action == "hinge" {
				log.Printf("Simulator hinge write angle=%s final=%t error=%v", command.input.Value, command.report, err)
			}
			if command.settle == nil && ((err == nil && command.callback == nil) || (err != nil && !command.report)) {
				continue
			}
			mygo.RunOnMain(func() {
				if state.connection != conn {
					return
				}
				if command.settle != nil {
					command.settle()
				}
				if err != nil && command.report {
					d.toastError(d.tr.ErrorTitlesSimulator(), err, "userErrors.simulator")
				} else if err == nil && command.callback != nil {
					command.callback(result)
				}
				d.window.Invalidate()
			})
		}
	}()
	go func() {
		ticker := time.NewTicker(600 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				mygo.RunOnMain(func() {
					if state.connection == conn {
						d.syncSimulatorClipboard(state, conn)
					}
				})
			}
		}
	}()
	go func() {
		// A still screen sends no frames, and a device stopped elsewhere may
		// leave the stream open, so confirm the device whenever frames pause.
		const quiet = 3 * time.Second
		conn.lastFrame.Store(time.Now().UnixNano())
		ticker := time.NewTicker(quiet)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if time.Since(time.Unix(0, conn.lastFrame.Load())) >= quiet {
					d.checkSimulatorDevice(state, conn, client)
				}
			}
		}
	}()

	go func() {
		const maxFailedStarts = 3
		for failedStarts := 0; failedStarts < maxFailedStarts && ctx.Err() == nil; {
			var result c.SimulatorResult
			var ready atomic.Bool
			err := client.Request(ctx, "simulator.preview", c.SimulatorInput{Device: conn.device, Owner: conn.owner, FPS: simulatorPreviewFPS, StreamScale: conn.scale()}, &result)
			if err == nil {
				err = d.readSimulatorPreview(conn, state, result, &ready)
			}
			if err == nil || ctx.Err() != nil {
				return
			}
			if conn.hidden.Load() {
				// Runtime serves one preview; another simulator tab may have taken
				// it. A hidden tab yields it and connects again once shown.
				mygo.RunOnMain(func() {
					if state.connection == conn {
						state.disconnect()
						d.window.Invalidate()
					}
				})
				return
			}
			if ready.Load() {
				// A working preview should get a fresh retry budget after a later drop.
				failedStarts = 0
			} else {
				failedStarts++
			}
			log.Printf("Simulator preview %s disconnected (consecutive startup failures: %d): %v", conn.device, failedStarts, err)
			d.checkSimulatorDevice(state, conn, client)
			mygo.RunOnMain(func() {
				if state.connection == conn {
					state.inputReady, state.touch, conn.touchLimit = false, false, 0
					state.touchGesture, state.touchPair = "", false
					state.hingeDraft = nil
					conn.clearHinge()
					state.duoDisplay.geometry.DisplayGeneration = 0
					state.duoDisplay.feedSince = 0
					state.duoDisplay.feedChangedAt = time.Time{}
					conn.touches.clear()
					conn.clipboardSeen = false
					d.window.Invalidate()
				}
			})
			if failedStarts == maxFailedStarts {
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(250 * time.Millisecond):
			}
		}
		if ctx.Err() != nil {
			return
		}
		if devices, stopped := simulatorDeviceStopped(ctx, client, conn.device); stopped {
			mygo.RunOnMain(func() { d.forgetStoppedSimulator(state, conn, devices) })
			return
		}
		mygo.RunOnMain(func() {
			if state.connection != conn {
				return
			}
			state.disconnect()
			state.error = d.tr.SimulatorPreviewUnavailable()
			d.window.Invalidate()
		})
	}()
}

// simulatorDeviceStopped reports whether the device left the Booted state
// outside Hearth, such as from Simulator.app or simctl.
func simulatorDeviceStopped(ctx context.Context, client *runtimeclient.Client, id string) ([]c.SimulatorDevice, bool) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var result c.SimulatorResult
	if err := client.Request(ctx, "simulator.list", c.SimulatorInput{}, &result); err != nil {
		return nil, false
	}
	index := slices.IndexFunc(result.Devices, func(device c.SimulatorDevice) bool { return device.ID == id })
	return result.Devices, index < 0 || result.Devices[index].State != "Booted"
}

// checkSimulatorDevice confirms in the background that the connected device
// is still booted, and forgets it when it stopped elsewhere.
func (d *desktop) checkSimulatorDevice(state *simulatorTabView, conn *simulatorConnection, client *runtimeclient.Client) {
	if !conn.checkingDevice.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer conn.checkingDevice.Store(false)
		if devices, stopped := simulatorDeviceStopped(conn.ctx, client, conn.device); stopped {
			mygo.RunOnMain(func() { d.forgetStoppedSimulator(state, conn, devices) })
		}
	}()
}

// forgetStoppedSimulator returns every view of a device that stopped
// elsewhere to its device picker, using the fresh device list.
func (d *desktop) forgetStoppedSimulator(state *simulatorTabView, conn *simulatorConnection, devices []c.SimulatorDevice) {
	if state.connection != conn || state.shuttingDown {
		return
	}
	// A recording of a device that stopped ends with it: collect its video.
	d.finishSimulatorRecording(state.recordingOwner, state, conn.device)
	// A recording still starting is collected as its start returns.
	delete(state.recording, conn.device)
	for _, view := range d.simulators {
		if view.closed || view.shuttingDown || view.environment.Status != c.SimulatorEnvironmentReady {
			continue
		}
		// A list requested before the device stopped would bring it back.
		view.cancelRefresh()
		view.devices = slices.Clone(devices)
		view.pruneZoomViews()
		d.reconcileSimulatorSelection(view)
	}
	d.window.Invalidate()
}

func (d *desktop) readSimulatorPreview(conn *simulatorConnection, state *simulatorTabView, endpoint c.SimulatorResult, ready *atomic.Bool) error {
	socket, err := (&net.Dialer{}).DialContext(conn.ctx, "unix", endpoint.Value)
	if err != nil {
		return err
	}
	defer func() { _ = socket.Close() }()
	defer context.AfterFunc(conn.ctx, func() { _ = socket.Close() })()
	if endpoint.Helper {
		writerContext, stopWriter := context.WithCancel(conn.ctx)
		writerDone := make(chan struct{})
		go func() {
			defer close(writerDone)
			conn.writeTouches(writerContext, socket)
		}()
		defer func() {
			stopWriter()
			_ = socket.Close()
			<-writerDone
		}()
	}
	var geometry atomic.Pointer[c.SimulatorResult]
	publish := func(frame *simulatorFrame) {
		conn.lastFrame.Store(time.Now().UnixNano())
		current := geometry.Load()
		size, dual := frame.size(), frame.source.Feed != ""
		if dual && (current == nil || current.DisplayID == "") {
			frame.recycle()
			return
		}
		first := (!dual || current.DisplayID == frame.source.DisplayID) && !ready.Swap(true)
		changed, wake := conn.frames.offer(frame)
		if first || changed && !dual {
			mygo.RunOnMain(func() { d.simulatorPresentSize(conn, state, size, geometry.Load()) })
		} else if wake || dual && current.DisplayID == frame.source.DisplayID {
			if conn.drawArmed.Load() {
				d.window.Repaint()
			} else {
				// The screen sat still, so its Draw stopped asking to be painted
				// again and a repaint could skip it. Build it once to resume.
				d.window.Invalidate()
			}
		}
	}
	var recoveryMu sync.Mutex
	var recoverySince time.Time
	recoveries := 0
	requestKeyframe := func() {
		recoveryMu.Lock()
		defer recoveryMu.Unlock()
		now := time.Now()
		if now.Sub(recoverySince) > 10*time.Second {
			recoverySince, recoveries = now, 0
		}
		if recoveries >= 2 {
			// A fresh stream can recover if its decoder keeps rejecting IDRs.
			_ = socket.Close()
			return
		}
		select {
		case conn.needKeyframe <- struct{}{}:
			recoveries++
		default:
		}
	}
	type videoFeed struct {
		decoder simulatorVideoDecoder
		mount   uint64
	}
	decoders := make(map[string]videoFeed, 2)
	defer func() {
		for _, feed := range decoders {
			feed.decoder.Close()
		}
		conn.frames.clear()
	}()
	firstFrame := time.Now().Add(12 * time.Second)
	for {
		deadline := time.Now().Add(10 * time.Second)
		if !ready.Load() && firstFrame.Before(deadline) {
			deadline = firstFrame
		}
		_ = socket.SetReadDeadline(deadline)
		var header [5]byte
		if _, err := io.ReadFull(socket, header[:]); err != nil {
			return err
		}
		length := binary.LittleEndian.Uint32(header[:])
		if length == 0 || length > 32<<20 {
			return errors.New("Invalid simulator preview frame size")
		}
		data := make([]byte, length)
		if _, err := io.ReadFull(socket, data); err != nil {
			return err
		}
		switch header[4] {
		case 3:
			if len(data) < 4 {
				return errors.New("Invalid simulator video header")
			}
			offset := int64(binary.LittleEndian.Uint32(data)) + 4
			if offset >= int64(len(data)) {
				return errors.New("Invalid simulator video metadata")
			}
			var source simulatorVideoSource
			if err := json.Unmarshal(data[4:offset], &source); err != nil {
				return err
			}
			if conn.hidden.Load() {
				// Out of sight, video is not decoded. The decoders restart on the
				// key frame requested when the tab shows again.
				conn.lastFrame.Store(time.Now().UnixNano())
				for id, feed := range decoders {
					feed.decoder.Close()
					delete(decoders, id)
				}
				continue
			}
			feed := decoders[source.Feed]
			if source.Mount < feed.mount {
				continue
			}
			if feed.decoder == nil || source.Mount != feed.mount {
				if feed.decoder != nil {
					feed.decoder.Close()
				}
				feed.mount = source.Mount
				feed.decoder = newSimulatorDecoder(publish, requestKeyframe)
				decoders[source.Feed] = feed
			}
			if err := feed.decoder.Decode(data[offset:], source); err != nil {
				requestKeyframe()
			}
		case 4:
			var result c.SimulatorResult
			if err := json.Unmarshal(data, &result); err != nil {
				return err
			}
			geometry.Store(&result)
			if ready.Load() {
				mygo.RunOnMain(func() {
					if state.connection == conn && d.updateSimulatorGeometry(state, &result) {
						d.window.Invalidate()
					}
				})
			}
		case 8:
			var angle float64
			if err := json.Unmarshal(data, &angle); err != nil {
				return err
			}
			mygo.RunOnMain(func() {
				if state.connection != conn {
					return
				}
				previous := state.displayedHinge()
				if state.hingeRest != nil && math.Abs(angle-*state.hingeRest) >= 2 {
					state.hingeRest = nil
				}
				if math.Abs(angle-state.hingeAngle) >= .5 {
					state.hingePreviewUntil = time.Now().Add(simulatorDuoHandoffWindow)
				}
				state.hingeAngle = min(180, max(0, angle))
				if simulatorTrace {
					log.Printf("Simulator hinge measured angle=%.1f", state.hingeAngle)
				}
				if !state.hingeRequested.IsZero() && math.Abs(state.hingeAngle-state.hingeTarget) < 1 {
					state.hingeRequested = time.Time{}
					rest := state.hingeAngle
					state.hingeRest = &rest
				}
				if int(previous+.5) != int(state.displayedHinge()+.5) {
					d.window.Invalidate()
				}
			})
		case 5: // Keep-alive while the simulated screen is static.
		case 7:
			var result c.SimulatorTouchResult
			if err := json.Unmarshal(data, &result); err != nil {
				return err
			}
			mygo.RunOnMain(func() { d.simulatorTouchResult(conn, state, result) })
		default:
			return errors.New("Invalid simulator preview frame type")
		}
	}
}

func (d *desktop) simulatorPresentSize(conn *simulatorConnection, state *simulatorTabView, size image.Point, geometry *c.SimulatorResult) {
	if state.connection != conn {
		return
	}
	oldWidth, oldHeight := state.width, state.height
	state.width, state.height = float64(size.X), float64(size.Y)
	if state.bitmap == nil {
		state.bitmap = n.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1)))
		d.simulatorAppearance(state, "")
	}
	d.simulatorInputReady(conn, state)
	d.updateSimulatorGeometry(state, geometry)
	if oldWidth != state.width || oldHeight != state.height {
		d.releaseSimulatorTouch(state)
	}
	d.window.Invalidate()
}

func (d *desktop) updateSimulatorGeometry(state *simulatorTabView, geometry *c.SimulatorResult) bool {
	displayChanged := false
	if state.bezel.duo && geometry != nil {
		previous := state.duoDisplay.geometry
		if geometry.DisplayGeneration < previous.DisplayGeneration {
			return false
		}
		if geometry.DisplayID != previous.DisplayID || geometry.Transitioning != previous.Transitioning ||
			geometry.DisplayGeneration != previous.DisplayGeneration {
			idChanged := geometry.DisplayID != previous.DisplayID
			if idChanged || geometry.Transitioning && !previous.Transitioning {
				// A reversal can interrupt a sweep before CoreSimulator names
				// its incoming display. Recover those transitions as well.
				state.duoDisplay.waitUntil = time.Now().Add(simulatorDuoHandoffWindow)
				state.duoDisplay.askedForKeyframe = false
			}
			if idChanged {
				state.duoDisplay.feedSince = geometry.DisplayObservedAt
				if simulatorTrace {
					state.duoDisplay.feedChangedAt = time.Now()
				}
				d.releaseSimulatorTouch(state)
			}
			displayChanged = true
			if simulatorTrace {
				log.Printf("Simulator display id=%s generation=%d transitioning=%t", geometry.DisplayID, geometry.DisplayGeneration, geometry.Transitioning)
			}
		}
		state.duoDisplay.geometry = *geometry
		if displayChanged && state.connection != nil {
			d.followSimulatorRecordingDisplay(state.recordingOwner, state, state.connection.device)
		}
	}
	turns, scale, extra := state.turns, state.scale, state.extraTurns
	pending, oriented := false, false
	var device *int
	if scale <= 0 {
		scale = 2
	}
	if geometry != nil && geometry.Width > 0 && geometry.Height > 0 && geometry.Scale > 0 && state.width > 0 && state.height > 0 {
		state.nativeLong = max(geometry.Width, geometry.Height)
		screenWidth := min(geometry.Width, geometry.Height)
		if state.width > state.height {
			screenWidth = max(geometry.Width, geometry.Height)
		}
		scale = state.width / screenWidth * geometry.Scale
		state.scaleLong = max(state.width, state.height)
		if geometry.QuarterTurns != nil {
			pending = geometry.Transitioning || (geometry.Width > geometry.Height) != (state.width > state.height)
			if state.bezel.duo {
				pending = pending || simulatorDuoInner(float32(geometry.Width), float32(geometry.Height)) != simulatorDuoInner(float32(state.width), float32(state.height))
			}
			// An incoming geometry can drive the bezel as soon as its video frame arrives.
			sameOrientation := (geometry.Width > geometry.Height) == (state.width > state.height)
			if sameOrientation {
				turns, device, oriented = *geometry.QuarterTurns, geometry.DeviceQuarterTurns, true
			}
		}
	}
	turns = simulatorDisplayTurns(turns, int(state.width), int(state.height))
	if oriented {
		// The device can turn further than an application follows, as the
		// iPhone Home Screen stays upright. Turn the whole preview with it.
		extra = 0
		if device != nil {
			// A Duo's inner display is upright a quarter turn from the
			// device, which the cover shares.
			upright := 0
			if state.bezel.duo && simulatorDuoInner(float32(geometry.Width), float32(geometry.Height)) {
				upright = 1
			}
			extra = (*device + upright - turns) & 3
		}
	}
	changed := turns != state.turns || extra != state.extraTurns || scale != state.scale || pending != state.geometryPending
	if turns != state.turns || extra != state.extraTurns || pending && !state.geometryPending {
		d.releaseSimulatorTouch(state)
	}
	state.turns, state.extraTurns, state.scale = turns, extra, scale
	state.geometryPending = pending
	return changed || displayChanged
}

func (d *desktop) simulatorInputReady(conn *simulatorConnection, state *simulatorTabView) {
	if conn.touchLimit < 1 || state.bitmap == nil || state.inputReady {
		return
	}
	// A full queue leaves input unready, so the next readiness check asks again.
	state.inputReady = d.queueSimulator(state, simulatorCommand{method: "simulator.input", input: c.SimulatorInput{Action: "settings"}, callback: func(result c.SimulatorResult) {
		settings := state.settings[conn.device]
		enabled := result.Value == "on"
		settings.slow = &enabled
		state.settings[conn.device] = settings
	}})
	d.window.Invalidate()
}

func (d *desktop) simulatorTouchResult(conn *simulatorConnection, state *simulatorTabView, result c.SimulatorTouchResult) {
	if state.connection != conn {
		return
	}
	switch result.Status {
	case "ready":
		conn.touchLimit = result.MaxContacts
		d.simulatorInputReady(conn, state)
	case "completed", "cancelled":
		if result.Gesture == state.touchGesture {
			state.touch = false
		}
	case "unavailable", "failed", "partial", "rejected":
		if result.Status == "unavailable" {
			conn.touchLimit, state.inputReady = 0, false
		}
		if result.Gesture == state.touchGesture && (result.Phase == "down" || result.Phase == "end") {
			state.touch = false
		}
		if result.Message != "" && result.Code != "no_active_touch" {
			d.toastError(d.tr.ErrorTitlesSimulator(), &c.RuntimeError{Code: result.Code, Message: result.Message}, "userErrors.simulator")
		}
		d.window.Invalidate()
	}
}

func (d *desktop) queueSimulator(state *simulatorTabView, command simulatorCommand) bool {
	conn := state.connection
	if conn == nil {
		return false
	}
	command.input.Device, command.input.Owner = conn.device, conn.owner
	select {
	case conn.commands <- command:
		return true
	default:
		// A slow device operation can hold the queue. Keep the preview and
		// report the dropped command instead of treating backlog as a failure.
		if now := time.Now(); now.Sub(conn.droppedNoticeAt) > 3*time.Second {
			conn.droppedNoticeAt = now
			d.toasts.Show(u.ToastError, d.tr.SimulatorInputBusy(), u.ToastOptions{})
		}
		return false
	}
}

func (d *desktop) releaseSimulatorTouch(state *simulatorTabView) {
	if state.touch {
		state.touch = false
		d.sendSimulatorTouch(state, c.SimulatorInput{Value: "cancel"})
	}
}

// adaptSimulatorStream asks the encoder for the smallest size that still has
// a pixel for every pixel the panel shows. Encoding, transport, decoding and
// upload all scale with it. A smaller size waits until the view settles, so
// resizing and zoom animation do not restart the stream on every step.
func (d *desktop) adaptSimulatorStream(state *simulatorTabView) {
	conn := state.connection
	screen := state.screenLayout.screen
	if conn == nil || state.paintScale <= 0 || state.nativeLong <= 0 || screen.W <= 0 || screen.H <= 0 {
		return
	}
	ratio := float64(max(screen.W, screen.H)*state.paintScale) / state.nativeLong
	want := 1.0
	switch {
	case ratio <= .25*1.02:
		want = .25
	case ratio <= .5*1.02:
		want = .5
	}
	current := conn.scale()
	if want == current {
		state.streamWanted = 0
		return
	}
	now := time.Now()
	if want != state.streamWanted {
		state.streamWanted, state.streamWantedSince = want, now
	}
	delay := time.Second
	if want > current {
		delay = 250 * time.Millisecond
	}
	wait := delay - now.Sub(state.streamWantedSince)
	if state.screenMotion.moving(now) {
		wait = max(wait, state.screenMotion.began.Add(state.screenMotion.duration).Sub(now))
	}
	if state.touch || state.geometryPending {
		// The touch ending and the geometry settling each build the view again.
		return
	}
	if wait > 0 {
		if state.streamRecheck == nil {
			state.streamRecheck = time.AfterFunc(wait, func() {
				mygo.RunOnMain(func() {
					if state.connection == conn {
						state.streamRecheck = nil
						d.window.Invalidate()
					}
				})
			})
		}
		return
	}
	conn.streamScale.Store(math.Float64bits(want))
	state.streamWanted = 0
	select {
	case <-conn.rescale:
	default:
	}
	conn.rescale <- want
}

// screenInWindow is where the device's display shows in the window, and the
// radius of its corners, as it shows turned; empty while the view is not
// presented or turning.
func (s *simulatorTabView) screenInWindow() (n.Rect, float32) {
	l := s.screenLayout
	if !s.mounted || s.closed || s.bitmap == nil || s.screenBounds.W <= 0 || l.screen.W <= 0 || s.screenMotion.moving(time.Now()) {
		return n.Rect{}, 0
	}
	screen := n.Rect{X: s.screenBounds.X + l.screen.X, Y: s.screenBounds.Y + l.screen.Y, W: l.screen.W, H: l.screen.H}
	if l.extra%2 != 0 {
		// The whole device shows turned a quarter about the screen's center.
		screen = n.Rect{X: screen.X + (screen.W-screen.H)/2, Y: screen.Y + (screen.H-screen.W)/2, W: screen.H, H: screen.W}
	}
	return screen, s.bezel.corner * l.short
}
