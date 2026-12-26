package platform

import (
	"os"
	"sync"

	"github.com/ebitengine/purego"
)

// transparencyLibrary reads whether something composites the X11 screen. GTK
// has loaded GDK by then.
var transparencyLibrary = sync.OnceValue(func() func() bool {
	library, err := purego.Dlopen("libgdk-3.so.0", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return func() bool { return false }
	}
	var screen func() uintptr
	var composited func(uintptr) bool
	purego.RegisterLibFunc(&screen, library, "gdk_screen_get_default")
	purego.RegisterLibFunc(&composited, library, "gdk_screen_is_composited")
	return func() bool {
		current := screen()
		return current != 0 && composited(current)
	}
})

// TransparentWindows reports whether the desktop shows what is behind a
// transparent window, and whether windows know where they are on it. Without a
// compositor X11 shows black instead, and Wayland tells no window its place.
func TransparentWindows() (supported, placed bool) {
	placed = os.Getenv("WAYLAND_DISPLAY") == "" || os.Getenv("GDK_BACKEND") == "x11"
	return transparencyLibrary()(), placed
}
