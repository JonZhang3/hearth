package platform

import "errors"

// ErrScreenSamplingPermission keeps permission recovery separate from an actual
// capture failure or cancellation, neither of which may overwrite a color.
var ErrScreenSamplingPermission = errors.New("screen color sampling needs screen capture permission")
