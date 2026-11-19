//go:build darwin && cgo

package platform

/*
#cgo LDFLAGS: -framework AppKit -framework CoreGraphics
#include <stdint.h>
#include <stdlib.h>
void hearthSampleColor(uintptr_t token, const char *label, const char *help);
int hearthRequestColorSamplingAccess(void);
void hearthOpenColorSamplingSettings(void);
*/
import "C"

import (
	"errors"
	"fmt"
	"log"
	"os"
	"runtime/cgo"
	"unsafe"
)

// SampleColor uses a user-controlled native sampler. Cancellation reports no
// color and never changes a preference. Call from the application main thread;
// completion also runs on that thread.
func SampleColor(label, help string, done func(string, error)) {
	if os.Getenv("HEARTH_VALIDATE_SETTINGS") == "1" {
		log.Print("native color sampler requested")
	}
	title, instructions := C.CString(label), C.CString(help)
	defer C.free(unsafe.Pointer(title))
	defer C.free(unsafe.Pointer(instructions))
	C.hearthSampleColor(C.uintptr_t(cgo.NewHandle(done)), title, instructions)
}

//export hearthColorSampled
func hearthColorSampled(token C.uintptr_t, accepted C.int, red, green, blue C.int) {
	if os.Getenv("HEARTH_VALIDATE_SETTINGS") == "1" {
		log.Printf("native color sampler completed: status=%d", int(accepted))
	}
	handle := cgo.Handle(token)
	done := handle.Value().(func(string, error))
	handle.Delete()
	if accepted == 2 {
		done("", ErrScreenSamplingPermission)
		return
	}
	if accepted > 2 {
		done("", errors.New("screen color sampling failed"))
		return
	}
	if accepted == 0 {
		done("", nil)
		return
	}
	// A wide-gamut sample may exceed sRGB's channel range after conversion.
	channel := func(value C.int) int { return min(255, max(0, int(value))) }
	done(fmt.Sprintf("#%02x%02x%02x", channel(red), channel(green), channel(blue)), nil)
}

// RequestScreenSamplingAccess presents the system permission request after an
// explicit action. It never grants permission or changes settings itself.
func RequestScreenSamplingAccess() bool { return C.hearthRequestColorSamplingAccess() != 0 }

// OpenScreenSamplingSettings opens the OS permission page for a denied request.
func OpenScreenSamplingSettings() { C.hearthOpenColorSamplingSettings() }
