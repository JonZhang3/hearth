package browser

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo"
	"golang.org/x/sys/unix"
)

type cefEngine struct {
	initialize     func(string, uintptr) int32
	callback       uintptr
	create         func(uint64, uintptr, string, string) uintptr
	send           func(uintptr, Command, string, float64)
	close          func(uintptr)
	releasePrivate func(string)
	awaitDrain     func() int32
	onDrained      func()
	shutdown       func()
	setShortcuts   func(string)
	next           uint64
	listeners      map[uint64]func(Event)
}

func libraryPath() (string, error) {
	version, _ := unix.Sysctl("kern.osproductversion")
	major, _ := strconv.Atoi(strings.Split(version, ".")[0])
	if major < 13 {
		return "", ErrUnavailable
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(exe), "..", "Frameworks", "libhearth-cef.dylib"), nil
}

func available() bool {
	path, err := libraryPath()
	if err != nil {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// CEF initialization and all bridge calls belong to the AppKit main thread.
var loadedEngine *cefEngine

func loadEngine() (*cefEngine, error) {
	if loadedEngine != nil {
		return loadedEngine, nil
	}
	path, err := libraryPath()
	if err != nil {
		return nil, err
	}
	library, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	e := &cefEngine{listeners: make(map[uint64]func(Event))}
	purego.RegisterLibFunc(&e.initialize, library, "hearth_cef_init")
	purego.RegisterLibFunc(&e.create, library, "hearth_cef_create")
	purego.RegisterLibFunc(&e.send, library, "hearth_cef_command")
	purego.RegisterLibFunc(&e.close, library, "hearth_cef_close")
	purego.RegisterLibFunc(&e.releasePrivate, library, "hearth_cef_release_private_profile")
	purego.RegisterLibFunc(&e.awaitDrain, library, "hearth_cef_await_drain")
	purego.RegisterLibFunc(&e.shutdown, library, "hearth_cef_shutdown")
	purego.RegisterLibFunc(&e.setShortcuts, library, "hearth_cef_set_shortcuts")
	e.callback = purego.NewCallback(func(id uint64, kind EventKind, value *byte, a, b, c int32) {
		// Page IDs start at one. Zero identifies the engine drain notification.
		if id == 0 {
			ready := e.onDrained
			e.onDrained = nil
			if ready != nil {
				ready()
			}
			return
		}
		notify := e.listeners[id]
		if notify == nil {
			return
		}
		var size int
		for *(*byte)(unsafe.Add(unsafe.Pointer(value), size)) != 0 {
			size++
		}
		notify(Event{Kind: kind, Text: string(unsafe.Slice(value, size)), A: int(a), B: int(b), C: int(c)})
	})
	loadedEngine = e
	return e, nil
}

func start(root string) (Engine, error) {
	engine, err := loadEngine()
	if err != nil {
		return nil, err
	}
	switch engine.initialize(root, engine.callback) {
	case 1:
		return engine, nil
	case -1:
		return nil, ErrRestartRequired
	default:
		return nil, ErrUnavailable
	}
}

func (e *cefEngine) Open(window *mygo.Window, profile, url string, notify func(Event)) (*Page, error) {
	var handle uintptr
	view, parent, err := window.NewEmbeddedView(func() {
		if handle != 0 {
			e.send(handle, Focus, "", 0)
		}
	})
	if err != nil {
		return nil, err
	}
	e.next++
	id := e.next
	e.listeners[id] = func(event Event) {
		if event.Kind == TabOut {
			view.TabOut(event.A != 0)
			return
		}
		if event.Kind == GuestPointerDown {
			// Close the host's open popovers, as a press on a web view does.
			view.Pressed()
			return
		}
		notify(event)
	}
	handle = e.create(id, parent, profile, url)
	if handle == 0 {
		delete(e.listeners, id)
		view.Destroy()
		return nil, ErrUnavailable
	}
	return &Page{
		Surface:          view,
		RestoreHostFocus: view.RestoreHostFocus,
		send: func(command Command, value string, number float64) {
			if handle != 0 {
				e.send(handle, command, value, number)
			}
		},
		close: func() {
			if handle != 0 {
				delete(e.listeners, id)
				e.close(handle)
				handle = 0
				view.Destroy()
			}
		},
	}, nil
}

func (e *cefEngine) Drain(ready func()) bool {
	if e.awaitDrain() != 0 {
		e.onDrained = nil
		return true
	}
	e.onDrained = ready
	return false
}

func (e *cefEngine) ReleasePrivateProfile(profile string) {
	e.releasePrivate(profile)
}

// SetShortcuts replaces the bindings routed from a focused guest (see
// ShortcutRouter). Main thread only.
func (e *cefEngine) SetShortcuts(spec string) { e.setShortcuts(spec) }

func (e *cefEngine) Shutdown() {
	e.shutdown()
}
