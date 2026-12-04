//go:build (windows && (amd64 || arm64)) || (linux && (amd64 || arm64))

package browser

import (
	"encoding/binary"
	"encoding/json"
	"image"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"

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
	dead     bool
	root     string
	language Language
	done     chan struct{}
	writer   *sync.Cond
	queue    []wireCommand
	stopping bool
}
type portablePage struct {
	engine         *portableEngine
	id             int
	window         *mygo.Window
	notify         func(Event)
	focus          n.Handle
	bitmap, popup  *n.Bitmap
	popupX, popupY int
	width, height  int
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
)
const (
	paintView = iota + 100
	pageClosed
	popupPosition
	paintPopup
	hidePopup
)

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
		if pixels && (a < 1 || b < 1 || a > 8192 || b > 8192 || a*b*4 != size) {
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
	p := &portablePage{engine: e, id: e.next, window: w, notify: notify}
	e.pages[p.id] = p
	e.send(wireCommand{ID: p.id, Op: openPage, Profile: profile, Text: url})
	return &Page{content: p.view, RestoreHostFocus: func() { w.Focus() }, send: func(op Command, value string, n float64) {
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
		fn()
	}
}
func (e *portableEngine) Drain(fn func()) bool {
	if len(e.pages) == 0 {
		return true
	}
	e.drained = fn
	return false
}
func (e *portableEngine) Shutdown() {
	// Drain has delivered the last OnBeforeClose. EOF now asks the host to
	// flush profile storage and exit before the desktop finishes shutting down.
	e.stopWriter()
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
	view := n.Box(ctx).Focusable().Bind(&p.focus).TextCaret(n.Rect{}).HandleInput(p.input)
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
	if w > 0 && h > 0 && (p.width != w || p.height != h) {
		p.width, p.height = w, h
		p.engine.send(wireCommand{ID: p.id, Op: resizeView, X: w, Y: h})
	}
	return view.Draw(func(painter *n.Painter, r n.Rect) {
		p.paintScheduled = time.Since(p.lastPaint) < 100*time.Millisecond
		if p.paintScheduled {
			painter.After(time.Second / 30)
		}
		if p.bitmap != nil {
			painter.Image(p.bitmap, r, n.FillBox)
		}
		if p.popup != nil {
			pw, ph := p.popup.Size()
			painter.Image(p.popup, n.Rect{X: r.X + float32(p.popupX), Y: r.Y + float32(p.popupY), W: float32(pw), H: float32(ph)}, n.FillBox)
		}
		p.marker.paint(painter, r)
	})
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
	X, Y, W, H           float32
	R, G, B              uint8
	Typing, ReduceMotion bool
	created              time.Time
}

func (p *portablePage) updateAutomationMarker(value string) {
	active := !p.marker.created.IsZero()
	p.marker = automationMarker{}
	if value != "" && json.Unmarshal([]byte(value), &p.marker) == nil {
		p.marker.created = time.Now()
		active = true
	}
	if active {
		p.window.Invalidate()
	}
}

func (m automationMarker) paint(p *n.Painter, bounds n.Rect) {
	if m.created.IsZero() {
		return
	}
	const duration = 450 * time.Millisecond
	elapsed := time.Since(m.created)
	if elapsed >= duration {
		return
	}
	alpha := uint8(255)
	if m.ReduceMotion {
		p.After(duration - elapsed)
	} else {
		p.After(time.Second / 60)
		alpha = uint8(255 * (1 - float32(elapsed)/float32(duration)))
	}
	x, y := bounds.X+m.X, bounds.Y+m.Y
	color := n.Color{R: m.R, G: m.G, B: m.B, A: alpha}
	if m.Typing {
		p.Stroke(n.Rect{X: x - m.W/2, Y: y - m.H/2, W: m.W, H: m.H}, color, 4, 2)
	} else {
		const diameter = 24
		p.Stroke(n.Rect{X: x - diameter/2, Y: y - diameter/2, W: diameter, H: diameter}, color, diameter/2, 2)
	}
	p.Fill(n.Rect{X: x - 4, Y: y - 4, W: 8, H: 8}, color, 4)
}
