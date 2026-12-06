package browser

import "time"

const PointerTravel = 200 * time.Millisecond

// PointerMarker carries desktop-space geometry and localized feedback to the
// native and offscreen browser hosts. A nil Point reuses the previous position.
type PointerMarker struct {
	Sequence     uint64        `json:"sequence"`
	Point        *PointerPoint `json:"point,omitempty"`
	Label        string        `json:"label"`
	Font         string        `json:"font"`
	FontSize     float32       `json:"fontSize"`
	Fill         [3]uint8      `json:"fill"`
	Ink          [3]uint8      `json:"ink"`
	MoveMS       int64         `json:"moveMS"`
	LabelMS      int64         `json:"labelMS"`
	HoldMS       int64         `json:"holdMS"`
	FadeMS       int64         `json:"fadeMS"`
	RippleMS     int64         `json:"rippleMS"`
	ReduceMotion bool          `json:"reduceMotion"`
}

type PointerPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}
