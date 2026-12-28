package design

import "slices"

// DefaultZoom shows the interface at its own size.
const DefaultZoom = 100

// ZoomLevels are the interface zooms in percent, from the smallest. They lie
// closer together near 100, where a small change is easier to notice.
var ZoomLevels = [...]int{50, 67, 75, 80, 90, 100, 110, 125, 150, 175, 200}

// ValidZoom reports whether percent is one of ZoomLevels.
func ValidZoom(percent int) bool { return slices.Contains(ZoomLevels[:], percent) }

// StepZoom returns the level steps after percent, or before it when steps is
// negative, stopping at the first and last level.
func StepZoom(percent, steps int) int {
	i := slices.Index(ZoomLevels[:], percent)
	if i < 0 {
		return DefaultZoom
	}
	return ZoomLevels[min(len(ZoomLevels)-1, max(0, i+steps))]
}
