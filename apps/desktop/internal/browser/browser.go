package browser

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

var ErrUnavailable = errors.New("CEF is unavailable")
var ErrRestartRequired = errors.New("CEF initialization failed and requires an application restart")

type Event struct {
	Kind    EventKind
	Text    string
	A, B, C int
}

type EventKind int32

const (
	Loading EventKind = iota + 1
	Address
	Title
	Favicon
	LoadStart
	LoadError
	Crash
	FindResult
	Popup
	Shortcut
	FaviconImage
	TabOut
	RendererFrameAttached
	RendererFrameIdentified
	RendererFrameDetached
	// GuestPointerDown reports a mouse press on the page, which the page's
	// view takes. The engine hands it to MyGo as a press outside popovers.
	GuestPointerDown
	// GuestClosed means the engine has already released the Page.
	GuestClosed
	AutomationReply
	AutomationEvent
	// DialogChanged carries the JavaScript dialog that blocks the page as a
	// JSON Dialog, or no text once it closed. Engines that show dialogs
	// themselves never send it.
	DialogChanged
)

type Command int32

const (
	Navigate Command = iota + 1
	Back
	Forward
	Reload
	Stop
	Zoom
	Find
	StopFind
	Focus
	HardReload
	Visible
	RefreshRendererUsage
	AutomationCommand
	AutomationEpoch
	AutomationMarker
	RestrictToHost
	ViewportCommand
	BackgroundSurface
	answerDialog
)

// Dialog is a JavaScript dialog a page waits on. The page controls its text.
type Dialog struct {
	ID int `json:"id"`
	// Type is alert, confirm, prompt or beforeunload.
	Type    string `json:"type"`
	Origin  string `json:"origin"`
	Message string `json:"message"`
	// Value is the text a prompt starts with.
	Value string `json:"value"`
}

// Page retains a guest until Close.
type Page struct {
	// OpenOverlay embeds a private page in the same native input surface when
	// the platform hosts Chromium in AppKit views.
	OpenOverlay      func(profile, url string, notify func(Event)) (*Page, error)
	Surface          n.NativeWebView
	content          func(*n.Context) n.Element
	send             func(Command, string, float64)
	hasPointer       func() bool
	close            func()
	RestoreHostFocus func()
}

// View embeds the guest in its owning window.
func (p *Page) View(ctx *n.Context) n.Element {
	if p.content != nil {
		return p.content(ctx)
	}
	return n.WebView(ctx, p.Surface)
}

func (p *Page) Send(cmd Command, value string, number float64) { p.send(cmd, value, number) }
func (p *Page) Close()                                         { p.close() }

// AnswerDialog closes the dialog with this ID and lets the page continue. The
// text answers a prompt.
func (p *Page) AnswerDialog(id int, accept bool, text string) {
	answer, err := json.Marshal(struct {
		ID     int    `json:"id"`
		Accept bool   `json:"accept"`
		Text   string `json:"text"`
	}{id, accept, text})
	if err == nil {
		p.Send(answerDialog, string(answer), 0)
	}
}

// HasAutomationPointer reports whether this surface has a visible position to continue from.
func (p *Page) HasAutomationPointer() bool { return p.hasPointer != nil && p.hasPointer() }

// ViewportMetrics defines the page's layout size and the scale of its preview.
// Zero dimensions restore the size of the embedded browser view.
type ViewportMetrics struct {
	Width, Height int
	Scale         float64
}

// SetViewport sends a desktop-owned CEF request using the page's existing
// DevTools transport. The result arrives as AutomationReply with the given ID.
func (p *Page) SetViewport(id int, metrics ViewportMetrics) {
	request := struct {
		ID     int    `json:"id"`
		Method string `json:"method"`
		Params any    `json:"params,omitempty"`
	}{ID: id, Method: "Emulation.clearDeviceMetricsOverride"}
	if metrics.Width > 0 && metrics.Height > 0 {
		request.Method = "Emulation.setDeviceMetricsOverride"
		request.Params = struct {
			Width              int     `json:"width"`
			Height             int     `json:"height"`
			Scale              float64 `json:"scale"`
			DeviceScaleFactor  int     `json:"deviceScaleFactor"`
			Mobile             bool    `json:"mobile"`
			DontSetVisibleSize bool    `json:"dontSetVisibleSize"`
		}{Width: metrics.Width, Height: metrics.Height, Scale: metrics.Scale, DeviceScaleFactor: 1, DontSetVisibleSize: true}
	}
	data, err := json.Marshal(request)
	if err == nil {
		p.Send(ViewportCommand, string(data), 0)
	}
}

type Engine interface {
	Open(window *mygo.Window, profile, url string, notify func(Event)) (*Page, error)
	ReleasePrivateProfile(profile string)
	// Drain returns true when idle, or delivers ready once after the last guest closes.
	Drain(ready func()) bool
	Shutdown()
}

// ShortcutRouter is implemented by engines that route host shortcuts while a
// guest has the keyboard. Each spec line is "c<codepoint>" (a layout
// character) or "k<keycode>" (a macOS virtual key), then flags (1 Command,
// 2 Option, 4 Shift, 8 Control) and the command number a Shortcut event
// carries in Event.A.
type ShortcutRouter interface{ SetShortcuts(spec string) }

// Available reports whether the bundled engine is supported without loading it.
func Available() bool { return available() }

// EngineUsed reports whether the engine has started with this cache directory
// before. Chromium keeps this file when a profile's data is cleared.
func EngineUsed(root string) bool {
	info, err := os.Stat(filepath.Join(root, "Local State"))
	return err == nil && info.Mode().IsRegular()
}

// Preload maps the engine's libraries so Start spends less time on the UI
// thread. Run it off the UI thread. It reports false where the engine runs in
// its own process, whose startup never holds the UI thread.
func Preload() (bool, error) { return preload() }

// PrepareDataRoot resolves the CEF cache directory. Run it off the UI thread.
func PrepareDataRoot(root string) (string, error) {
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(root)
}

// Start starts the packaged browser on the UI thread using a prepared cache directory.
func Start(preparedRoot string) (Engine, error) {
	return StartWithLanguage(preparedRoot, LanguageFor("en"))
}

// StartWithLanguage sets the engine locale and browser language before creating tabs.
func StartWithLanguage(preparedRoot string, language Language) (Engine, error) {
	return start(preparedRoot, language)
}
