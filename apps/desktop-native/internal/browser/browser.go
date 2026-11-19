package browser

import (
	"errors"

	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

var ErrUnavailable = errors.New("CEF is unavailable")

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
)

// Page retains a guest until Close.
type Page struct {
	Surface          n.NativeWebView
	send             func(Command, string, float64)
	close            func()
	RestoreHostFocus func()
}

func (p *Page) Send(cmd Command, value string, number float64) { p.send(cmd, value, number) }
func (p *Page) Close()                                         { p.close() }

type Engine interface {
	Open(window *mygo.Window, profile, url string, notify func(Event)) (*Page, error)
	ReleasePrivateProfile(profile string)
	Drain() bool
	Shutdown()
}

func Start(root string) (Engine, error) { return start(root) }
