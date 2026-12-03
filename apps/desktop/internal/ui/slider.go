package ui

import (
	"math"
	"slices"
	"time"

	n "github.com/egoist/mygo/ui"
)

// SliderOptions preserves the original multi-thumb range and commit boundary.
// Max defaults to 100 and Step to 1; a nil/empty value slice draws no thumbs.
type SliderOptions struct {
	Label                                    string
	ThumbLabels                              []string
	Min, Max, Step                           float64
	MinStepsBetweenThumbs                    int
	Disabled, Vertical, Inverted, Controlled bool
	OnValueChange, OnValueCommit             func([]float64)
}

// Slider is the shared Slider, separate from the product's segmented effort
// slider. Values remain sorted when a thumb crosses its neighbor.
func (t *Theme) Slider(c *n.Context, values *[]float64, o SliderOptions) n.Element {
	maximum := o.Max
	if maximum == 0 && o.Min == 0 {
		maximum = 100
	}
	p := n.MultiSliderBase(c, values, n.MultiSliderOptions{Min: o.Min, Max: maximum, Step: o.Step, MinStepsBetweenThumbs: o.MinStepsBetweenThumbs, Vertical: o.Vertical, Inverted: o.Inverted, Disabled: o.Disabled, Controlled: o.Controlled, Label: o.Label, ThumbLabels: o.ThumbLabels, OnValueChange: o.OnValueChange, OnValueCommit: o.OnValueCommit})
	root := p.Root.DimDisabled(false)
	if o.Vertical {
		root.MinHeight(176)
	} else {
		root.FillWidth()
	}
	if o.Disabled {
		root.Opacity(.5)
	}
	reversed := o.Inverted
	if !o.Vertical && c.Direction() == n.RightToLeft {
		reversed = !reversed
	}
	root.Draw(func(painter *n.Painter, r n.Rect) {
		start, end := float32(0), float32(0)
		if len(*values) > 0 && maximum > o.Min {
			start = float32((slices.Min(*values) - o.Min) / (maximum - o.Min))
			end = float32((slices.Max(*values) - o.Min) / (maximum - o.Min))
			if len(*values) == 1 {
				start = 0
			}
		}
		start, end = max(0, min(1, start)), max(0, min(1, end))
		if reversed {
			start, end = 1-end, 1-start
		}
		track := n.Rect{X: r.X, Y: r.Y + (r.H-6)/2, W: r.W, H: 6}
		rangeRect := n.Rect{X: r.X + r.W*start, Y: track.Y, W: r.W * (end - start), H: 6}
		if o.Vertical {
			track = n.Rect{X: r.X + (r.W-6)/2, Y: r.Y, W: 6, H: r.H}
			rangeRect = n.Rect{X: track.X, Y: r.Y + r.H*(1-end), W: 6, H: r.H * (end - start)}
		}
		radius := min(track.W, track.H) / 2
		painter.Fill(track, t.Tokens.Color("muted"), radius)
		if end > start {
			painter.Clip(track, radius, func() {
				painter.Fill(rangeRect, t.Tokens.Color("primary"), 0)
			})
		}
	})
	const thumbDiameter = 16
	for _, thumb := range p.Thumbs {
		thumb.Size(thumbDiameter, thumbDiameter).Radius(thumbDiameter/2.0).Background(t.Tokens.Color("background")).Border(1, t.Tokens.Color("primary")).TextColor(t.Tokens.Color("foreground")).FocusRing(false)
		t.Tokens.Elevate(thumb, "whisper")
		ring := float32(0)
		if thumb.Hovered() && !o.Disabled {
			ring = .2
		}
		if thumb.FocusVisible() && !o.Disabled {
			ring = .3
		}
		alpha := thumb.AnimateTo("ring", ring, n.Animation{Duration: 150 * time.Millisecond, Ease: n.CubicBezier(.22, 1, .36, 1), NonMotion: true})
		thumb.DrawOver(func(painter *n.Painter, r n.Rect) {
			if alpha > 0 && !math.IsNaN(float64(alpha)) {
				painter.Stroke(n.Rect{X: r.X - 4, Y: r.Y - 4, W: r.W + 8, H: r.H + 8}, t.Tokens.Color("ring").Alpha(alpha), min(r.W, r.H)/2+4, 4)
			}
		})
	}
	return root
}
