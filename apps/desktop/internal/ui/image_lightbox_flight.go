package ui

import (
	"time"

	n "github.com/egoist/mygo/ui"
)

const (
	lightboxOpens  = 300 * time.Millisecond
	lightboxCloses = 220 * time.Millisecond
	lightboxFades  = 120 * time.Millisecond
	// The controls come as the image settles and leave as soon as it moves.
	lightboxControlsFrom = .9
)

// lightboxFlight moves a preview between the picture it was opened from and
// the window's center. Its progress is 0 at the picture and 1 at the center.
type lightboxFlight struct {
	// present outlasts the preview's open value until the image is back.
	present, target bool
	started, seen   time.Time
	from, progress  float32
	reduce          bool
	// key names the picture on screen that the image belongs to.
	key     any
	sources map[any]lightboxSource
	// The image grows from grownW by grownH to its own size, once known.
	growing, grows bool
	growStarted    time.Time
	grownW, grownH float32
	w, h           float32
}

type lightboxSource struct {
	rect   n.Rect
	radius float32
}

func (f *lightboxFlight) launch(key any) {
	*f = lightboxFlight{present: true, key: key, sources: f.sources}
}

// advance moves the flight to this frame, once. The pictures behind the
// preview ask first, so one shows again in the very frame the image lands.
func (f *lightboxFlight) advance(ctx *n.Context, open bool) {
	now := ctx.Now()
	if !f.present || f.seen.Equal(now) && f.target == open {
		return
	}
	f.seen, f.reduce = now, ctx.Preferences().ReduceMotion
	if f.started.IsZero() || f.target != open {
		f.from, f.target, f.started = f.progress, open, now
	}
	target, duration := float32(0), lightboxCloses
	if open {
		target, duration = 1, lightboxOpens
	}
	if f.reduce {
		duration = lightboxFades
	}
	elapsed := now.Sub(f.started)
	if elapsed >= duration || f.from == target {
		f.progress, f.present = target, open
		return
	}
	f.progress = f.from + (target-f.from)*lightboxEase(elapsed, duration)
	ctx.AnimationFrame()
}

// lightboxEase sets off quickly and settles for long, without a bounce.
func lightboxEase(elapsed, duration time.Duration) float32 {
	return float32(n.CubicBezier(.32, .72, 0, 1)(float32(elapsed) / float32(duration)))
}

// grow returns the image's size on the way to w by h, so that it does not jump
// as its full size replaces its thumbnail's.
func (f *lightboxFlight) grow(ctx *n.Context, w, h float32) (float32, float32) {
	if f.growing {
		f.growing, f.grows = false, f.w > 0 && f.h > 0 && !f.reduce
		f.grownW, f.grownH, f.growStarted = f.w, f.h, ctx.Now()
	}
	if f.grows {
		if elapsed := ctx.Now().Sub(f.growStarted); elapsed < lightboxOpens {
			eased := lightboxEase(elapsed, lightboxOpens)
			w, h = f.grownW+(w-f.grownW)*eased, f.grownH+(h-f.grownH)*eased
			ctx.AnimationFrame()
		} else {
			f.grows = false
		}
	}
	f.w, f.h = w, h
	return w, h
}

// place is where the image is drawn on its way to the rectangle to.
func (f *lightboxFlight) place(to n.Rect, radius float32) (n.Rect, float32) {
	source, ok := f.sources[f.key]
	if !ok || f.key == nil {
		// Nothing on screen to return to: it recedes where it is.
		scale := .94 + .06*f.progress
		w, h := to.W*scale, to.H*scale
		return n.Rect{X: to.X + (to.W-w)/2, Y: to.Y + (to.H-h)/2, W: w, H: h}, radius
	}
	mix := func(from, to float32) float32 { return from + (to-from)*f.progress }
	return n.Rect{X: mix(source.rect.X, to.X), Y: mix(source.rect.Y, to.Y), W: mix(source.rect.W, to.W), H: mix(source.rect.H, to.H)},
		mix(source.radius, radius)
}

// opacity is the image's: one that flies to its picture never fades.
func (f *lightboxFlight) opacity() float32 {
	if _, ok := f.sources[f.key]; ok && f.key != nil && !f.reduce {
		return 1
	}
	return f.progress
}

func (f *lightboxFlight) controls() float32 {
	if f.reduce {
		return f.progress
	}
	return max(0, (f.progress-lightboxControlsFrom)/(1-lightboxControlsFrom))
}

// Source offers the picture that e shows with fit as the place the preview's
// image of that key flies from and back to. Call it in every frame before
// ImageLightbox. It reports whether the image is in the preview now, so that
// the picture must not show as well.
func (p *ImageLightboxState) Source(ctx *n.Context, key any, e n.Element, picture n.ImageSource, fit n.Fit, radius float32) bool {
	rect := e.Bounds()
	w, h := n.ImageSize(picture)
	if rect.W <= 0 || rect.H <= 0 || w <= 0 || h <= 0 {
		return false
	}
	p.flight.advance(ctx, p.open)
	if e.InView() {
		if fit != n.Cover {
			scale := min(rect.W/w, rect.H/h)
			if fit == n.ScaleDown {
				scale = min(1, scale)
			}
			drawn := n.Rect{W: w * scale, H: h * scale}
			if rect.W-drawn.W > 1 || rect.H-drawn.H > 1 {
				radius = 0
			}
			drawn.X, drawn.Y = rect.X+(rect.W-drawn.W)/2, rect.Y+(rect.H-drawn.H)/2
			rect = drawn
		}
		if p.flight.sources == nil {
			p.flight.sources = map[any]lightboxSource{}
		}
		p.flight.sources[key] = lightboxSource{rect: rect, radius: radius}
	}
	return p.flight.present && p.flight.key == key && !p.flight.reduce
}
