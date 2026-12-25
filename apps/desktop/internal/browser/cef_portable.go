//go:build (windows && (amd64 || arm64)) || (linux && (amd64 || arm64))

package browser

import (
	"encoding/binary"
	"encoding/json"
	"image"
	"io"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func helperPath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	name := "hearth-cef"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(filepath.Dir(exe), "cef", name)
}
func available() bool {
	info, err := os.Stat(helperPath())
	return err == nil && info.Mode().IsRegular()
}

// The CEF host has its own message loop and sandbox bootstrap. Pipes are
// inherited by that process only. Web pages have no Hearth transport.
type portableEngine struct {
	pages    map[int]*portablePage
	next     int
	drained  func()
	overdue  *time.Timer
	process  *os.Process
	dead     bool
	root     string
	language Language
	done     chan struct{}
	writer   *sync.Cond
	queue    []wireCommand
	stopping bool
}

// hostExitLimit is how long quitting waits for the host to close its pages, and
// then to exit. A host that hangs must not keep the desktop from closing.
const hostExitLimit = 10 * time.Second

type portablePage struct {
	engine         *portableEngine
	id             int
	window         *mygo.Window
	notify         func(Event)
	focus          n.Handle
	bitmap, popup  *n.Bitmap
	popupX, popupY int
	width, height  int
	// scale is how many device pixels the host draws per DIP.
	scale float32
	// caret is where the page's text is being composed, in the view's DIPs.
	caret          n.Rect
	focused        bool
	marker         automationMarker
	paintScheduled bool
	lastPaint      time.Time
	closed         bool
}

// wireCommand travels on stdin as one JSON line. IDs are scoped to a host.
type wireCommand struct {
	ID      int     `json:"id"`
	Op      int     `json:"op"`
	Text    string  `json:"text,omitempty"`
	Profile string  `json:"profile,omitempty"`
	Number  float64 `json:"number,omitempty"`
	X       int     `json:"x,omitempty"`
	Y       int     `json:"y,omitempty"`
	DX      int     `json:"dx,omitempty"`
	DY      int     `json:"dy,omitempty"`
	Button  int     `json:"button,omitempty"`
	Clicks  int     `json:"clicks,omitempty"`
	Mods    int     `json:"mods,omitempty"`
	Key     int     `json:"key,omitempty"`
}

const (
	openPage = iota + 20
	closePage
	releaseProfile
	resizeView
	mouseDown
	mouseUp
	mouseMove
	mouseWheel
	keyDown
	keyUp
	typeText
	editCommand
	setViewFocus
	setBrowserLanguage
	composeText
)
const (
	paintView = iota + 100
	pageClosed
	popupPosition
	paintPopup
	hidePopup
	compositionBounds
)

func preload() (bool, error) { return false, nil }

func start(root string, language Language) (Engine, error) {
	e := &portableEngine{pages: map[int]*portablePage{}, root: root, language: language}
	if err := e.launch(); err != nil {
		return nil, err
	}
	return e, nil
}

func (e *portableEngine) launch() error {
	path := helperPath()
	if !available() {
		return ErrUnavailable
	}
	cmd := exec.Command(path)
	cmd.Dir = filepath.Dir(path)
	cmd.Env = append(os.Environ(), "HEARTH_CEF_CACHE="+e.root, "HEARTH_CEF_INSTANCE="+uuid.NewString(),
		"HEARTH_CEF_LOCALE="+e.language.Locale, "HEARTH_CEF_ACCEPT_LANGUAGES="+e.language.AcceptLanguages)
	if runtime.GOOS == "linux" {
		// CEF reads LANGUAGE before LC_ALL and LANG. Limit the override to its helper.
		cmd.Env = append(cmd.Env, "LANGUAGE="+e.language.unixLocale())
	}
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return err
	}
	if err = cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return err
	}
	e.process = cmd.Process
	e.dead, e.stopping = false, false
	e.writer = sync.NewCond(new(sync.Mutex))
	e.done = make(chan struct{})
	go e.write(in)
	e.SetLanguage(e.language)
	go func() {
		e.read(out)
		// Malformed output or a broken pipe ends this host's ownership.
		out.Close()
		e.stopWriter()
		_ = cmd.Wait()
		close(e.done)
		mygo.RunOnMain(func() {
			e.dead = true
			for id, p := range e.pages {
				delete(e.pages, id)
				p.hostClosed()
			}
			e.checkDrained()
		})
	}()
	return nil
}
func (e *portableEngine) write(in io.WriteCloser) {
	defer in.Close()
	encoder := json.NewEncoder(in)
	for {
		e.writer.L.Lock()
		for len(e.queue) == 0 && !e.stopping {
			e.writer.Wait()
		}
		pending := e.queue
		e.queue = nil
		stop := e.stopping
		e.writer.L.Unlock()
		for _, cmd := range pending {
			if encoder.Encode(cmd) != nil {
				return
			}
		}
		if stop {
			return
		}
	}
}
func (e *portableEngine) stopWriter() {
	e.writer.L.Lock()
	e.stopping = true
	e.writer.Signal()
	e.writer.L.Unlock()
}
func (e *portableEngine) send(cmd wireCommand) {
	e.writer.L.Lock()
	defer e.writer.L.Unlock()
	if e.stopping {
		return
	}
	// A following motion or resize supersedes the pending one for this page.
	if (cmd.Op == mouseMove || cmd.Op == resizeView) && len(e.queue) > 0 {
		last := &e.queue[len(e.queue)-1]
		if last.ID == cmd.ID && last.Op == cmd.Op {
			*last = cmd
			return
		}
	}
	e.queue = append(e.queue, cmd)
	e.writer.Signal()
}

func (e *portableEngine) read(r io.Reader) {
	for {
		var header [6]int32
		if err := binary.Read(r, binary.LittleEndian, &header); err != nil {
			return
		}
		id, kind, a, b, c, size := int(header[0]), int(header[1]), int(header[2]), int(header[3]), int(header[4]), int(header[5])
		if size < 0 || size > 64<<20 {
			return
		}
		pixels := kind == paintView || kind == paintPopup
		if pixels && (a < 1 || b < 1 || a > maxFrameSide || b > maxFrameSide || a*b*4 != size) {
			return
		}
		limit := 1 << 20
		if kind == int(AutomationReply) {
			limit = 14 << 20
		}
		if !pixels && size > limit {
			return
		}
		data := make([]byte, size)
		if _, err := io.ReadFull(r, data); err != nil {
			return
		}
		if pixels {
			for i := 0; i < size; i += 4 {
				data[i], data[i+2] = data[i+2], data[i]
			}
		}
		mygo.RunOnMain(func() {
			p := e.pages[id]
			if p == nil {
				return
			}
			if kind == pageClosed {
				delete(e.pages, id)
				p.hostClosed()
				e.checkDrained()
				return
			}
			if p.closed {
				return
			}
			if EventKind(kind) == TabOut {
				p.focus.TabOut(a != 0)
				return
			}
			if pixels {
				img := &image.RGBA{Pix: data, Stride: a * 4, Rect: image.Rect(0, 0, a, b)}
				dst := &p.bitmap
				if kind == paintPopup {
					dst = &p.popup
				}
				if *dst == nil {
					*dst = n.NewBitmap(img)
				} else {
					(*dst).Update(img)
				}
				p.repaint()
			} else if kind == popupPosition {
				p.popupX, p.popupY = a, b
			} else if kind == compositionBounds {
				if caret := (n.Rect{X: float32(a), Y: float32(b), W: 1, H: float32(c)}); caret != p.caret {
					p.caret = caret
					p.window.Invalidate()
				}
			} else if kind == hidePopup {
				p.popup = nil
				p.repaint()
			} else {
				p.notify(Event{Kind: EventKind(kind), Text: string(data), A: a, B: b, C: c})
			}
		})
	}
}
func (e *portableEngine) Open(w *mygo.Window, profile, url string, notify func(Event)) (*Page, error) {
	if e.dead {
		if err := e.launch(); err != nil {
			return nil, err
		}
	}
	e.next++
	p := &portablePage{engine: e, id: e.next, window: w, notify: notify, scale: 1}
	e.pages[p.id] = p
	e.send(wireCommand{ID: p.id, Op: openPage, Profile: profile, Text: url})
	return &Page{content: p.view, hasPointer: func() bool { return p.marker.visible(time.Now()) }, RestoreHostFocus: func() { w.Focus() }, send: func(op Command, value string, n float64) {
		if !p.closed {
			if op == AutomationMarker {
				p.updateAutomationMarker(value)
				return
			}
			if op == BackgroundSurface {
				// The helper can resize while the UI view is unmounted.
				p.width, p.height = 0, 0
			}
			e.send(wireCommand{ID: p.id, Op: int(op), Text: value, Number: n})
		}
	}, close: func() {
		if !p.closed {
			p.closed = true
			p.bitmap, p.popup = nil, nil
			e.send(wireCommand{ID: p.id, Op: closePage})
		}
	}}, nil
}
func (p *portablePage) hostClosed() {
	if !p.closed {
		p.closed = true
		p.bitmap, p.popup = nil, nil
		p.notify(Event{Kind: GuestClosed})
	}
}

func (e *portableEngine) checkDrained() {
	if len(e.pages) == 0 && e.drained != nil {
		fn := e.drained
		e.drained = nil
		e.overdue.Stop()
		fn()
	}
}
func (e *portableEngine) Drain(fn func()) bool {
	if len(e.pages) == 0 {
		return true
	}
	if e.drained == nil {
		e.overdue = e.endOverdueHost()
	}
	e.drained = fn
	return false
}

// endOverdueHost ends the host unless the returned timer is stopped in time. Its
// pages then close as they do after a crash.
func (e *portableEngine) endOverdueHost() *time.Timer {
	process := e.process
	return time.AfterFunc(hostExitLimit, func() {
		log.Print("The browser did not close in time and was ended")
		_ = process.Kill()
	})
}
func (e *portableEngine) Shutdown() {
	// Drain has delivered the last OnBeforeClose. EOF now asks the host to
	// flush profile storage and exit before the desktop finishes shutting down.
	e.stopWriter()
	defer e.endOverdueHost().Stop()
	<-e.done
}
func (e *portableEngine) ReleasePrivateProfile(profile string) {
	e.send(wireCommand{Op: releaseProfile, Profile: profile})
}

func (e *portableEngine) SetLanguage(language Language) {
	e.language = language
	if !e.dead && !e.stopping {
		e.send(wireCommand{Op: setBrowserLanguage, Text: language.payload()})
	}
}

// The first paint after an idle period wakes the window. While Chromium
// is animating, subsequent frames repaint the bitmap without rebuilding
// the entire desktop view. The painter stops scheduling once frames cease.
func (p *portablePage) repaint() {
	p.lastPaint = time.Now()
	if !p.paintScheduled {
		p.window.Invalidate()
	}
}

func (p *portablePage) view(ctx *n.Context) n.Element {
	view := n.Box(ctx).Focusable().Bind(&p.focus).TextCaret(p.caret).HandleInput(p.input)
	if focused := view.Focused(); focused != p.focused {
		p.focused = focused
		value := 0
		if focused {
			value = 1
		}
		p.engine.send(wireCommand{ID: p.id, Op: setViewFocus, X: value})
	}
	bounds := view.Bounds()
	w, h := int(bounds.W), int(bounds.H)
	return view.Draw(func(painter *n.Painter, r n.Rect) {
		// Only the painter knows the scale of the display the window is on.
		if scale := frameScale(w, h, painter.Scale()); w > 0 && h > 0 && (p.width != w || p.height != h || p.scale != scale) {
			p.width, p.height, p.scale = w, h, scale
			p.engine.send(wireCommand{ID: p.id, Op: resizeView, X: w, Y: h, Number: float64(scale)})
		}
		p.paintScheduled = time.Since(p.lastPaint) < 100*time.Millisecond
		if p.paintScheduled {
			painter.After(time.Second / 30)
		}
		if p.bitmap != nil {
			painter.Image(p.bitmap, r, n.FillBox)
		}
		if p.popup != nil {
			pw, ph := p.popup.Size()
			painter.Image(p.popup, n.Rect{X: r.X + float32(p.popupX), Y: r.Y + float32(p.popupY), W: float32(pw) / p.scale, H: float32(ph) / p.scale}, n.FillBox)
		}
		p.marker.paint(painter, r)
	})
}

// Limits of one frame, which the host and read apply too.
const (
	maxFrameSide   = 8192
	maxFramePixels = 16 << 20
)

// frameScale returns the scale to draw a view of w by h DIPs with: the
// display's, or less where the frame would pass the limits and never arrive.
func frameScale(w, h int, display float32) float32 {
	if w <= 0 || h <= 0 || display <= 0 {
		return 1
	}
	width, height := float64(w), float64(h)
	limit := min(maxFrameSide/width, maxFrameSide/height, math.Sqrt(maxFramePixels/(width*height)))
	if float64(display) <= limit {
		return display
	}
	// Chromium rounds each side up, which must not pass the limit again.
	return float32(limit * 0.999)
}

func (p *portablePage) input(ev n.InputEvent) bool {
	mods := 0
	if ev.Mods&n.Shift != 0 {
		mods |= 2
	}
	if ev.Mods&n.Ctrl != 0 {
		mods |= 4
	}
	if ev.Mods&n.Alt != 0 {
		mods |= 8
	}
	cmd := wireCommand{ID: p.id, Mods: mods}

	switch ev.Kind {
	case n.InputPointerDown, n.InputPointerUp, n.InputPointerMove, n.InputScroll:
		now := time.Now()
		if p.marker.visible(now) {
			tip := p.marker.position(now.Sub(p.marker.created))
			x, y := ev.X-tip.X, ev.Y-tip.Y
			if x*x+y*y <= 36*36 {
				p.marker.dismissed = true
				p.window.Invalidate()
			}
		}
		cmd.Op = map[n.InputKind]int{n.InputPointerDown: mouseDown, n.InputPointerUp: mouseUp, n.InputPointerMove: mouseMove, n.InputScroll: mouseWheel}[ev.Kind]
		cmd.X, cmd.Y = int(ev.X), int(ev.Y)
		cmd.Clicks, cmd.Button = ev.Clicks, ev.Button
		if ev.Kind == n.InputPointerMove && ev.Button >= 0 && ev.Button <= 2 {
			cmd.Mods = mods | []int{16, 64, 32}[ev.Button]
		}
		cmd.DX, cmd.DY = -int(ev.DX), -int(ev.DY)
	case n.InputKeyDown, n.InputKeyUp:
		cmd.Op = keyDown
		if ev.Kind == n.InputKeyUp {
			cmd.Op = keyUp
		}
		key := virtualKey(ev.Key)
		if key == 0 {
			return false
		}
		cmd.Key = key
	case n.InputText:
		cmd.Op = typeText
		cmd.Text = ev.Text
	case n.InputCompose:
		cmd.Op = composeText
		cmd.Text = ev.Text
		// The host counts UTF-16 units, the event runes.
		runes := []rune(ev.Text)
		cmd.X = len(utf16.Encode(runes[:min(max(ev.Caret, 0), len(runes))]))
	case n.InputCommand:
		cmd.Op = editCommand
		cmd.Text = ev.Text
	default:
		return false
	}
	p.engine.send(cmd)
	return true
}
func virtualKey(k n.Key) int {
	switch {
	case k >= n.KeyA && k <= n.KeyZ:
		return int(k-n.KeyA) + 'A'
	case k >= n.Key0 && k <= n.Key9:
		return int(k-n.Key0) + '0'
	case k >= n.KeyF1 && k <= n.KeyF12:
		return int(k-n.KeyF1) + 112
	}
	return map[n.Key]int{n.KeyEnter: 13, n.KeyBackspace: 8, n.KeyTab: 9, n.KeyEscape: 27, n.KeySpace: 32, n.KeyDelete: 46, n.KeyInsert: 45, n.KeyHome: 36, n.KeyEnd: 35, n.KeyPageUp: 33, n.KeyPageDown: 34, n.KeyLeft: 37, n.KeyUp: 38, n.KeyRight: 39, n.KeyDown: 40}[k]
}

type automationMarker struct {
	PointerMarker
	from, target            n.Point
	created                 time.Time
	travel, hold, labelHold time.Duration
	fade, ripple            time.Duration
	text                    *n.TextLayout
	textW, textH            float32
	dismissed               bool
}

func (m automationMarker) visible(now time.Time) bool {
	return !m.created.IsZero() && !m.dismissed && now.Sub(m.created) < m.hold+m.fade
}

func (m automationMarker) opacity(elapsed, until time.Duration) float32 {
	if elapsed < until {
		return 1
	}
	if m.fade <= 0 {
		return 0
	}
	return max(0, 1-float32(elapsed-until)/float32(m.fade))
}

func (m automationMarker) position(elapsed time.Duration) n.Point {
	if m.travel == 0 || elapsed >= m.travel {
		return m.target
	}
	remaining := 1 - float32(elapsed)/float32(m.travel)
	weight := remaining * remaining * remaining
	return n.Point{X: m.target.X + (m.from.X-m.target.X)*weight, Y: m.target.Y + (m.from.Y-m.target.Y)*weight}
}

func (p *portablePage) updateAutomationMarker(value string) {
	previous := p.marker
	var marker PointerMarker
	if value == "" || json.Unmarshal([]byte(value), &marker) != nil {
		p.marker = automationMarker{}
	} else {
		if marker.Sequence == previous.Sequence && previous.dismissed {
			return
		}
		now := time.Now()
		from := n.Point{X: float32(p.width) / 2, Y: float32(p.height) / 2}
		continuing := previous.visible(now)
		if continuing {
			from = previous.position(now.Sub(previous.created))
		}
		target := from
		if marker.Point != nil {
			target = n.Point{X: float32(marker.Point.X), Y: float32(marker.Point.Y)}
		}
		travel := time.Duration(marker.MoveMS) * time.Millisecond
		if !continuing {
			from, travel = target, 0
		}
		text := n.ShapeText(marker.Label, n.Font{Family: marker.Font, Size: marker.FontSize, Weight: 400}, 0)
		w, h := text.Size()
		p.marker = automationMarker{PointerMarker: marker, created: now, from: from, target: target, text: text, textW: w, textH: h,
			travel: travel, hold: time.Duration(marker.HoldMS) * time.Millisecond, labelHold: time.Duration(marker.LabelMS) * time.Millisecond,
			fade: time.Duration(marker.FadeMS) * time.Millisecond, ripple: time.Duration(marker.RippleMS) * time.Millisecond}
	}
	if !previous.created.IsZero() || !p.marker.created.IsZero() {
		p.window.Invalidate()
	}
}

func (m automationMarker) paint(p *n.Painter, bounds n.Rect) {
	now := time.Now()
	if !m.visible(now) {
		return
	}
	elapsed := now.Sub(m.created)
	labelEnd := m.travel + m.labelHold
	opacity, labelOpacity := m.opacity(elapsed, m.hold), m.opacity(elapsed, labelEnd)
	if elapsed < m.travel || elapsed < m.ripple && !m.ReduceMotion ||
		elapsed >= labelEnd && labelOpacity > 0 || elapsed >= m.hold {
		p.AnimationFrameRate(60)
	} else {
		next := m.hold
		for _, deadline := range [...]time.Duration{m.ripple, labelEnd} {
			if elapsed < deadline {
				next = min(next, deadline)
			}
		}
		p.After(next - elapsed)
	}

	pos := m.position(elapsed)
	x := bounds.X + min(max(pos.X, 0), max(0, bounds.W-1))
	y := bounds.Y + min(max(pos.Y, 0), max(0, bounds.H-1))
	right, bottom := bounds.X+bounds.W, bounds.Y+bounds.H
	dx, dy := float32(1), float32(1)
	if x > right-16 {
		dx = -1
	}
	if y > bottom-17 {
		dy = -1
	}
	fill := n.RGB(m.Fill[0], m.Fill[1], m.Fill[2]).Alpha(opacity)
	ink := n.RGB(m.Ink[0], m.Ink[1], m.Ink[2]).Alpha(opacity)
	p.Clip(bounds, 0, func() {
		if elapsed < m.ripple {
			progress := float32(elapsed) / float32(m.ripple)
			radius, alpha := float32(10), opacity
			if !m.ReduceMotion {
				radius = 4 + 16*(1-(1-progress)*(1-progress))
				alpha *= 1 - progress
			}
			ring := new(n.Path).Circle(x, y, radius)
			p.FillPath(ring, fill.Alpha(alpha*.18))
			p.StrokePath(ring, 2, fill.Alpha(alpha))
		}
		cursor := roundedPolygon(1.8, [2]float32{x, y}, [2]float32{x + 14*dx, y + 8.5*dy},
			[2]float32{x + 7*dx, y + 10*dy}, [2]float32{x + 4*dx, y + 15.5*dy})
		p.FillPath(cursor, fill)
		p.StrokePath(cursor, 1.4, n.RGB(255, 255, 255).Alpha(opacity))
		if labelOpacity <= 0 {
			return
		}
		w, h := min(m.textW+12, max(0, bounds.W-8)), m.textH+6
		labelX, labelY := x+16, y+11
		if labelX+w > right-4 {
			labelX = x - w - 10
		}
		if labelY+h > bottom-4 {
			labelY = y - h - 8
		}
		label := n.Rect{X: min(max(labelX, bounds.X+4), max(bounds.X+4, right-w-4)),
			Y: min(max(labelY, bounds.Y+4), max(bounds.Y+4, bottom-h-4)), W: w, H: h}
		p.Fill(label, fill.Alpha(labelOpacity), 6)
		p.Clip(label, 6, func() {
			p.TextLayout(m.text, label.X+6, label.Y+3, ink.Alpha(labelOpacity))
		})
	})
}

// roundedPolygon closes points into a path whose corners curve through each
// vertex, cutting at most radius from every edge.
func roundedPolygon(radius float32, points ...[2]float32) *n.Path {
	toward := func(from, to [2]float32) [2]float32 {
		dx, dy := to[0]-from[0], to[1]-from[1]
		length := float32(math.Hypot(float64(dx), float64(dy)))
		if length == 0 {
			return from
		}
		t := min(radius, length/2) / length
		return [2]float32{from[0] + dx*t, from[1] + dy*t}
	}
	path := new(n.Path)
	count := len(points)
	for i, vertex := range points {
		before := toward(vertex, points[(i+count-1)%count])
		after := toward(vertex, points[(i+1)%count])
		if i == 0 {
			path.MoveTo(before[0], before[1])
		} else {
			path.LineTo(before[0], before[1])
		}
		path.QuadTo(vertex[0], vertex[1], after[0], after[1])
	}
	return path.Close()
}

func (l Language) unixLocale() string {
	return strings.ReplaceAll(l.Locale, "-", "_")
}
