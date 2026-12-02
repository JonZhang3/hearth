package browser

import (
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
	UserInput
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
	AutomationControl
	AutomationMarker
	AutomationNetwork
)

// Page retains a guest until Close.
type Page struct {
	// OpenOverlay embeds a private page in the same native input surface when
	// the platform hosts Chromium in AppKit views.
	OpenOverlay      func(profile, url string, notify func(Event)) (*Page, error)
	Surface          n.NativeWebView
	content          func(*n.Context) n.Element
	send             func(Command, string, float64)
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
