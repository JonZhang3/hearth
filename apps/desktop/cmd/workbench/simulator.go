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

type simulatorTabView struct {
	worktreeID, threadID             string
	recordingOwner                   string
	selected                         string
	devices                          []c.SimulatorDevice
	loading, booting, loaded, closed bool
	shuttingDown                     bool
	helper, inputReady               bool
	error                            string
	environment                      c.SimulatorEnvironment
	connection                       *simulatorConnection
	bitmap                           *n.Bitmap
	width, height, scale             float64
	touch                            bool
	touchGesture                     string
	touchPair                        bool
	bezel                            simulatorBezel
	masks                            []*simulatorScreenMask
	screenLayout                     simulatorFrameLayout
	paintedSize                      image.Point
	paintedTurns                     int
	paintedLit                       bool
	deferredDarkFrame                *simulatorFrame
	shownFrame                       *simulatorFrame
	lastFrameAt                      time.Time
	paintScale                       float32
	nativeLong                       float64
	streamWanted                     float64
	streamWantedSince                time.Time
	streamRecheck                    *time.Timer
	hingePreviewUntil                time.Time
	screenMotion                     simulatorPreviewMotion
	hingeDirectUntil                 time.Time
	turns                            int
	geometryPending                  bool
	hingeAngle                       float64
	hingeTarget                      float64
	hingeRequested                   time.Time
	hingeSettle                      *time.Timer
	zoom                             map[string]float64
	clipboards                       map[string]bool
	recording                        map[string]bool
	recordingStart                   map[string]bool
	settings                         map[string]simulatorDeviceSettings
	refreshCancel                    context.CancelFunc
	menus                            simulatorMenus
}

type simulatorDeviceSettings struct {
	appearance     string
	keyboard, slow *bool
}

type simulatorConnection struct {
	touches             simulatorTouches
	frames              simulatorFrames
	needKeyframe        chan struct{}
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
}

func (q *simulatorFrames) offer(frame *simulatorFrame) (changed, wake bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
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
	d.changeWorktreeSession(session.WorktreeID, func(current *c.WorktreeSession) (*c.WorktreeSession, error) {
		var thread *string
		for _, tab := range current.Tabs {
			if sim, ok := tab.(*c.SimulatorTab); ok {
				if !slices.Contains(current.Sidebar.TabIDs, sim.ID) {
					return core.MoveWorktreeTab(current, sim.ID, core.WorktreeTabMoveTarget{Kind: "sidebar"})
				}
				return core.ActivateWorktreeTab(current, sim.ID)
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
			WorktreeTabBase: c.WorktreeTabBase{ID: uuid.NewSHA1(uuid.NameSpaceOID, []byte("ios-simulator/"+view)).String(), Kind: "simulator", Title: "iOS Simulator", Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
			WorktreeID:      current.WorktreeID, ThreadID: thread,
		}
		return core.InsertWorktreeSidebarTab(current, tab)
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
		zoom: make(map[string]float64), clipboards: make(map[string]bool),
		recording: make(map[string]bool), recordingStart: make(map[string]bool), settings: make(map[string]simulatorDeviceSettings),
	}
	if tab.ThreadID != nil {
		state.threadID = *tab.ThreadID
	}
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
				state.reconcileSelection()
			} else if status := state.environment.Status; status != c.SimulatorEnvironmentCheckFailed {
				state.devices, state.helper = nil, false
				state.reconcileSelection()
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
}

func (s *simulatorTabView) isBooted(id string) bool {
	for _, device := range s.devices {
		if device.ID == id {
			return device.State == "Booted"
		}
	}
	return false
}

func (s *simulatorTabView) reconcileSelection() {
	if s.booting || s.isBooted(s.selected) {
		return
	}
	var id string
	if index := slices.IndexFunc(s.devices, func(device c.SimulatorDevice) bool { return device.State == "Booted" }); index >= 0 {
		id = s.devices[index].ID
	}
	if id != s.selected {
		s.switchDevice(id)
	}
}

func (s *simulatorTabView) switchDevice(id string) {
	s.disconnect()
	s.selected, s.error = id, ""
}

func (d *desktop) selectSimulator(state *simulatorTabView, id string) {
	if d.quitRequest != nil || state.booting || state.shuttingDown || id == state.selected && state.connection != nil {
		return
	}
	state.switchDevice(id)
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
				state.error = d.tr.SimulatorOperationFailed(err.Error())
			} else {
				state.devices = result.Devices
			}
			d.window.Invalidate()
		})
	})
}

func (d *desktop) shutdownSelectedSimulator(state *simulatorTabView) {
	id := state.selected
	if d.client == nil || d.quitRequest != nil || state.booting || state.shuttingDown || !state.isBooted(id) {
		return
	}
	index := slices.IndexFunc(state.devices, func(device c.SimulatorDevice) bool { return device.ID == id })
	if index < 0 {
		return
	}
	choice, err := mygo.Dialog.Message(mygo.MessageOptions{
		Parent: d.window, Type: mygo.MessageWarning, Title: d.tr.SimulatorShutdown(),
		Message: d.tr.SimulatorShutdownConfirm(state.devices[index].Name),
		Buttons: []string{d.tr.SimulatorShutdown(), d.tr.CommonCancel()}, DefaultButton: 1, CancelButton: 1,
	})
	if err != nil || choice.Button != 0 || state.closed || state.selected != id || d.quitRequest != nil || !state.isBooted(id) {
		return
	}
	state.shuttingDown = true
	state.cancelRefresh()
	state.disconnect()
	d.simulatorMedia(state, "simulator.shutdownDevice", c.SimulatorInput{Device: id}, func(err error) {
		state.shuttingDown = false
		if err == nil {
			for _, view := range d.simulators {
				delete(view.recording, id)
				for i := range view.devices {
					if view.devices[i].ID == id {
						view.devices[i].State = "Shutdown"
					}
				}
				if view.selected == id {
					view.cancelRefresh()
					view.disconnect()
					view.selected = ""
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
	return d.closeOperations == 0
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
	s.paintScale, s.nativeLong, s.streamWanted = 0, 0, 0
	if conn := s.connection; conn != nil {
		conn.cancel()
		s.connection = nil
	}
	s.bitmap = nil
	s.masks = nil
	s.screenLayout = simulatorFrameLayout{}
	s.paintedSize, s.paintedTurns = image.Point{}, 0
	s.paintedLit, s.deferredDarkFrame, s.shownFrame, s.hingePreviewUntil = false, nil, nil, time.Time{}
	s.screenMotion = simulatorPreviewMotion{}
	s.hingeDirectUntil = time.Time{}
	s.turns = 0
	s.geometryPending = false
	s.width, s.height, s.scale = 0, 0, 0
	s.touch, s.inputReady = false, false
	s.touchGesture, s.touchPair = "", false
}

func (d *desktop) connectSimulator(state *simulatorTabView) {
	if d.quitRequest != nil || state.shuttingDown || state.connection != nil || !state.helper || !state.isBooted(state.selected) || state.error != "" || d.client == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	conn := &simulatorConnection{device: state.selected, owner: uuid.NewString(), ctx: ctx, cancel: cancel, commands: make(chan simulatorCommand, 256), hinge: make(chan simulatorCommand, 1), needKeyframe: make(chan struct{}, 1), rescale: make(chan float64, 1), touches: simulatorTouches{ready: make(chan struct{}, 1)}}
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
					d.toasts.Show(u.ToastError, d.tr.SimulatorOperationFailed(err.Error()), u.ToastOptions{})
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
		const maxFailedStarts = 3
		for failedStarts := 0; failedStarts < maxFailedStarts && ctx.Err() == nil; {
			var result c.SimulatorResult
			var ready atomic.Bool
			err := client.Request(ctx, "simulator.preview", c.SimulatorInput{Device: conn.device, Owner: conn.owner, FPS: 60, StreamScale: conn.scale()}, &result)
			if err == nil {
				err = d.readSimulatorPreview(conn, state, result, &ready)
			}
			if err == nil || ctx.Err() != nil {
				return
			}
			if ready.Load() {
				// A working preview should get a fresh retry budget after a later drop.
				failedStarts = 0
			} else {
				failedStarts++
			}
			log.Printf("Simulator preview %s disconnected (consecutive startup failures: %d): %v", conn.device, failedStarts, err)
			mygo.RunOnMain(func() {
				if state.connection == conn {
					state.inputReady, state.touch, conn.touchLimit = false, false, 0
					state.touchGesture, state.touchPair = "", false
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

func (d *desktop) readSimulatorPreview(conn *simulatorConnection, state *simulatorTabView, endpoint c.SimulatorResult, ready *atomic.Bool) error {
	socket, err := (&net.Dialer{}).DialContext(conn.ctx, "unix", endpoint.Value)
	if err != nil {
		return err
	}
	defer socket.Close()
	defer context.AfterFunc(conn.ctx, func() { socket.Close() })()
	if endpoint.Helper {
		writerContext, stopWriter := context.WithCancel(conn.ctx)
		writerDone := make(chan struct{})
		go func() {
			defer close(writerDone)
			conn.writeTouches(writerContext, socket)
		}()
		defer func() {
			stopWriter()
			socket.Close()
			<-writerDone
		}()
	}
	var geometry atomic.Pointer[c.SimulatorResult]
	publish := func(frame *simulatorFrame) {
		first := !ready.Swap(true)
		changed, wake := conn.frames.offer(frame)
		if first || changed {
			size := frame.size()
			mygo.RunOnMain(func() { d.simulatorPresentSize(conn, state, size, geometry.Load()) })
		} else if wake {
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
			socket.Close()
			return
		}
		select {
		case conn.needKeyframe <- struct{}{}:
			recoveries++
		default:
		}
	}
	decoder := newSimulatorDecoder(func(frame *n.YUVImage) { publish(&simulatorFrame{video: frame}) }, requestKeyframe)
	defer decoder.Close()
	firstFrame := time.Now().Add(12 * time.Second)
	for {
		deadline := time.Now().Add(10 * time.Second)
		if !ready.Load() && firstFrame.Before(deadline) {
			deadline = firstFrame
		}
		socket.SetReadDeadline(deadline)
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
			if err := decoder.Decode(data[offset:]); err != nil {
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
				if math.Abs(angle-state.hingeAngle) >= .5 {
					state.hingePreviewUntil = time.Now().Add(simulatorDuoHandoffWindow)
				}
				state.hingeAngle = min(180, max(0, angle))
				if math.Abs(state.hingeAngle-state.hingeTarget) < 1 {
					state.hingeRequested = time.Time{}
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
	turns, scale := state.turns, state.scale
	pending := false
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
		if geometry.QuarterTurns != nil {
			pending = geometry.Transitioning || (geometry.Width > geometry.Height) != (state.width > state.height)
			if state.bezel.duo {
				pending = pending || simulatorDuoInner(float32(geometry.Width), float32(geometry.Height)) != simulatorDuoInner(float32(state.width), float32(state.height))
			}
			// An incoming geometry can drive the bezel as soon as its video frame arrives.
			sameOrientation := (geometry.Width > geometry.Height) == (state.width > state.height)
			if sameOrientation {
				turns = *geometry.QuarterTurns
			}
		}
	}
	turns = simulatorDisplayTurns(turns, int(state.width), int(state.height))
	changed := turns != state.turns || scale != state.scale || pending != state.geometryPending
	if turns != state.turns || pending && !state.geometryPending {
		d.releaseSimulatorTouch(state)
	}
	state.turns, state.scale = turns, scale
	state.geometryPending = pending
	return changed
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
			d.toasts.Show(u.ToastError, d.tr.SimulatorOperationFailed(result.Message), u.ToastOptions{})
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
