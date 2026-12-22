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
	initialize     func(string, string, string, uintptr) int32
	initializeTest func(string, string, string, uintptr) int32
	setLanguage    func(string)
	callback       uintptr
	create         func(uint64, uintptr, string, string) uintptr
	createOverlay  func(uint64, uintptr, string, string) uintptr
	send           func(uintptr, Command, string, float64)
	hasPointer     func(uintptr) int32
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

// preload keeps the libraries mapped for the process; loadEngine and CEF's own
// loader then reuse them.
func preload() (bool, error) {
	path, err := libraryPath()
	if err != nil {
		return false, err
	}
	const framework = "Chromium Embedded Framework"
	for _, library := range []string{filepath.Join(filepath.Dir(path), framework+".framework", framework), path} {
		if _, err := purego.Dlopen(library, purego.RTLD_LAZY|purego.RTLD_LOCAL); err != nil {
			return false, fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
	}
	return true, nil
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
	purego.RegisterLibFunc(&e.initialize, library, "hearth_cef_init_localized")
	if symbol, err := purego.Dlsym(library, "hearth_cef_init_test_profile"); err == nil {
		purego.RegisterFunc(&e.initializeTest, symbol)
	}
	purego.RegisterLibFunc(&e.setLanguage, library, "hearth_cef_set_language")
	purego.RegisterLibFunc(&e.create, library, "hearth_cef_create")
	if symbol, err := purego.Dlsym(library, "hearth_cef_create_overlay"); err == nil {
		purego.RegisterFunc(&e.createOverlay, symbol)
	}
	purego.RegisterLibFunc(&e.send, library, "hearth_cef_command")
	if symbol, err := purego.Dlsym(library, "hearth_cef_has_pointer"); err == nil {
		purego.RegisterFunc(&e.hasPointer, symbol)
	}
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

func start(root string, language Language) (Engine, error) {
	testRoot, testing := os.LookupEnv("HEARTH_CEF_TEST_PROFILE_ROOT")
	if testing {
		// A test may use its disposable profile only. An inherited test setting
		// must never open a regular profile with the mock encryption key.
		if os.Getenv("HEARTH_RUN_WINDOW_TESTS") != "1" || testRoot != root || !filepath.IsAbs(testRoot) {
			return nil, fmt.Errorf("browser test profile does not match its isolated root")
		}
	}
	engine, err := loadEngine()
	if err != nil {
		return nil, err
	}
	initialize := engine.initialize
	if testing {
		initialize = engine.initializeTest
		if initialize == nil {
			return nil, fmt.Errorf("packaged browser lacks isolated test keychain support")
		}
	}
	switch initialize(root, language.Locale, language.AcceptLanguages, engine.callback) {
	case 1:
		engine.SetLanguage(language)
		return engine, nil
	case -1:
		return nil, ErrRestartRequired
	default:
		return nil, ErrUnavailable
	}
}

func (e *cefEngine) Open(window *mygo.Window, profile, url string, notify func(Event)) (*Page, error) {
	var focused *Page
	view, parent, err := window.NewEmbeddedView(func() {
		if focused != nil {
			focused.Send(Focus, "", 0)
		}
	})
	if err != nil {
		return nil, err
	}
	page, err := e.openView(view, parent, profile, url, notify, false)
	if err != nil {
		view.Destroy()
		return nil, err
	}
	focused = page
	closePage := page.close
	page.close = func() { closePage(); view.Destroy() }
	if e.createOverlay != nil {
		page.OpenOverlay = func(profile, url string, notify func(Event)) (*Page, error) {
			overlay, err := e.openView(view, parent, profile, url, notify, true)
			if err != nil {
				return nil, err
			}
			send, closeOverlay := overlay.send, overlay.close
			overlay.send = func(command Command, value string, number float64) {
				if command == Visible {
					if number != 0 {
						focused = overlay
					} else {
						focused = page
					}
				}
				send(command, value, number)
			}
			overlay.close = func() { focused = page; closeOverlay() }
			return overlay, nil
		}
	}
	return page, nil
}

func (e *cefEngine) openView(view *mygo.EmbeddedView, parent uintptr, profile, url string, notify func(Event), overlay bool) (*Page, error) {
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
	create := e.create
	if overlay {
		create = e.createOverlay
	}
	handle := create(id, parent, profile, url)
	if handle == 0 {
		delete(e.listeners, id)
		return nil, ErrUnavailable
	}
	return &Page{
		Surface:          view,
		RestoreHostFocus: view.RestoreHostFocus,
		hasPointer:       func() bool { return handle != 0 && e.hasPointer != nil && e.hasPointer(handle) != 0 },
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

func (e *cefEngine) SetLanguage(language Language) { e.setLanguage(language.payload()) }
