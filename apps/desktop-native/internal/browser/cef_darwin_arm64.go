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
	create         func(uint64, uintptr, string, string) uintptr
	send           func(uintptr, Command, string, float64)
	close          func(uintptr)
	releasePrivate func(string)
	drained        func() int32
	shutdown       func()
	next           uint64
	listeners      map[uint64]func(Event)
}

func start(root string) (Engine, error) {
	version, _ := unix.Sysctl("kern.osproductversion")
	major, _ := strconv.Atoi(strings.Split(version, ".")[0])
	if major < 13 {
		return nil, ErrUnavailable
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(filepath.Dir(exe), "..", "Frameworks", "libhearth-cef.dylib")
	library, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	e := &cefEngine{listeners: make(map[uint64]func(Event))}
	var initialize func(string, uintptr) int32
	purego.RegisterLibFunc(&initialize, library, "hearth_cef_init")
	purego.RegisterLibFunc(&e.create, library, "hearth_cef_create")
	purego.RegisterLibFunc(&e.send, library, "hearth_cef_command")
	purego.RegisterLibFunc(&e.close, library, "hearth_cef_close")
	purego.RegisterLibFunc(&e.releasePrivate, library, "hearth_cef_release_private_profile")
	purego.RegisterLibFunc(&e.drained, library, "hearth_cef_drained")
	purego.RegisterLibFunc(&e.shutdown, library, "hearth_cef_shutdown")
	callback := purego.NewCallback(func(id uint64, kind EventKind, value *byte, a, b, c int32) {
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
	if initialize(root, callback) == 0 {
		return nil, ErrUnavailable
	}
	return e, nil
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

func (e *cefEngine) Drain() bool {
	return e.drained() != 0
}

func (e *cefEngine) ReleasePrivateProfile(profile string) {
	e.releasePrivate(profile)
}

func (e *cefEngine) Shutdown() {
	e.shutdown()
}
