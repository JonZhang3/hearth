//go:build !darwin || !cgo

package platform

import "errors"

// SampleColor reports an unavailable platform service instead of pretending a
// color was selected. Platform sampling is currently implemented on macOS.
func SampleColor(label, help string, done func(string, error)) {
	done("", errors.New("screen color sampling is unavailable on this platform"))
}

// RequestScreenSamplingAccess is unavailable without a native platform backend.
func RequestScreenSamplingAccess() bool { return false }

// OpenScreenSamplingSettings is unavailable without a native platform backend.
func OpenScreenSamplingSettings() {}
