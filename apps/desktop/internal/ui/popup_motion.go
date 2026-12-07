package ui

import (
	"time"

	n "github.com/egoist/mygo/ui"
)

// popupMotion owns the shared reveal and exit of a measured transient surface.
type popupMotion struct {
	present, target, measured, instant bool
	started                            time.Time
	from, progress                     float32
	bounds                             n.Rect
	collapsed                          [4]float32
}

func (s *popupMotion) start(c *n.Context, instant bool) {
	*s = popupMotion{present: true, target: true, measured: instant, instant: instant, started: c.Now()}
}

func (s *popupMotion) setCollapseBounds(bounds n.Rect, originX, originY float32) {
	x := max(12, min(bounds.W-12, originX-bounds.X))
	y := max(12, min(bounds.H-12, originY-bounds.Y))
	s.collapsed = [4]float32{max(0, y-8), max(0, bounds.W-x-8), max(0, bounds.H-y-8), max(0, x-8)}
}

// measureFromTrigger reveals the panel from the trigger edge facing it.
func (s *popupMotion) measureFromTrigger(c *n.Context, bounds, trigger n.Rect) {
	originY := trigger.Y + trigger.H
	if bounds.Y < trigger.Y {
		originY = trigger.Y
	}
	s.measure(c, bounds, trigger.X+trigger.W/2, originY)
}

func (s *popupMotion) measure(c *n.Context, bounds n.Rect, originX, originY float32) {
	if bounds.W > 0 && bounds.H > 0 {
		if !s.measured && c.Now().After(s.started) {
			s.setCollapseBounds(bounds, originX, originY)
			s.measured, s.started = true, c.Now()
			c.AnimationFrame()
		}
		if s.measured {
			s.bounds = bounds
		}
	}
	if !s.measured {
		// Bounds becomes available after the first collision-adjusted layout.
		c.AnimationFrame()
	}
}

func (t *Theme) advancePopupMotion(c *n.Context, s *popupMotion, open bool) {
	if !s.present || !s.measured {
		return
	}
	if s.target != open {
		s.target = open
		s.from = s.progress
		s.started = c.Now()
	}
	duration, target, ease := 300*time.Millisecond, float32(1), t.Tokens.Easing("easing-emphasized")
	if !open {
		duration, target, ease = t.Tokens.Duration("motion-fast"), 0, t.Tokens.Easing("easing-exit")
	}
	if c.Preferences().ReduceMotion {
		duration, ease = t.Tokens.Duration("motion-fast"), t.Tokens.Easing("easing-emphasized")
	}
	if s.instant {
		duration = 0
	}
	elapsed := c.Now().Sub(s.started)
	if elapsed >= duration {
		s.progress = target
		s.present = open
		return
	}
	s.progress = s.from + (target-s.from)*float32(ease(float32(elapsed)/float32(duration)))
	c.AnimationFrame()
}

func (t *Theme) paintPopupMotion(c *n.Context, panel, shadow n.Element, s *popupMotion, radius float32, elevation string) {
	panel.Opacity(s.progress)
	if s.instant {
		t.Tokens.Elevate(panel, elevation)
		return
	}
	if !s.measured {
		return
	}
	var top, right, bottom, left float32
	if !c.Preferences().ReduceMotion && s.progress < 1 {
		hidden := 1 - s.progress
		top, right, bottom, left = s.collapsed[0]*hidden, s.collapsed[1]*hidden, s.collapsed[2]*hidden, s.collapsed[3]*hidden
		radius = max(0, radius-4*hidden)
		panel.ClipInset(top, right, bottom, left, radius)
	}
	// The shadow follows the revealed outline without being clipped by it.
	b := s.bounds
	shadow.Left(b.X+left).Top(b.Y+top).Size(max(0, b.W-left-right), max(0, b.H-top-bottom)).Radius(radius).Opacity(s.progress)
	t.Tokens.Elevate(shadow, elevation)
}
