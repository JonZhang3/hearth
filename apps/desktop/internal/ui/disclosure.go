package ui

import (
	n "github.com/egoist/mygo/ui"
	"time"
)

// DisclosureState retains measured contents until their height/opacity exit ends.
type DisclosureState struct {
	present, target        bool
	started                time.Time
	from, progress, height float32
}

func (t *Theme) Disclosure(c *n.Context, s *DisclosureState, open bool, content func()) {
	t.disclosure(c, s, open, false, content)
}

// SidebarDisclosure follows the measured navigation disclosure without an initial entrance.
func (t *Theme) SidebarDisclosure(c *n.Context, s *DisclosureState, open bool, content func()) {
	t.disclosure(c, s, open, true, content)
}
func (t *Theme) disclosure(c *n.Context, s *DisclosureState, open, sidebar bool, content func()) {
	if open && !s.present {
		initial := s.started.IsZero()
		s.present = true
		s.target = true
		s.started = c.Now()
		s.progress = 0
		s.from = 0
		if sidebar && initial {
			s.from = 1
			s.progress = 1
		}
	}
	if !s.present {
		return
	}
	if open != s.target {
		s.target = open
		s.started = c.Now()
		s.from = s.progress
	}
	target := float32(0)
	if open {
		target = 1
	}
	elapsed := c.Now().Sub(s.started)
	if c.Preferences().ReduceMotion || elapsed >= 200*time.Millisecond {
		s.progress = target
		if !open {
			s.present = false
			return
		}
	} else {
		s.progress = s.from + (target-s.from)*float32(disclosureEase(sidebar)(float32(elapsed)/float32(200*time.Millisecond)))
		c.AnimationFrame()
	}
	wrapper := n.Column(c).FillWidth().Height(s.height * s.progress).Clip().Opacity(s.progress).IgnoreInput(!open).AccessHidden(!open)
	wrapper.Children(func() {
		inner := n.Column(c).FillWidth().Shrink(0)
		inner.Children(content)
		if height := inner.Bounds().H; height != s.height && height > 0 {
			s.height = height
			c.AnimationFrame()
		}
	})
}

// EnterDetails matches the caller's 200 ms fade/slide-in; Collapsible itself has no exit animation.
func (t *Theme) EnterDetails(c *n.Context, e n.Element) {
	if c.Preferences().ReduceMotion {
		return
	}
	started := n.Local(e, "detail-enter", func() time.Time { return c.Now() })
	elapsed := c.Now().Sub(*started)
	if elapsed >= 200*time.Millisecond {
		return
	}
	progress := float32(n.CubicBezier(.25, .1, .25, 1)(float32(elapsed) / float32(200*time.Millisecond)))
	e.Opacity(progress).Translate(0, -4*(1-progress))
	c.AnimationFrame()
}

// Skeleton uses the source pulse's two-second ease-in-out opacity cycle.
func (t *Theme) Skeleton(c *n.Context) n.Element {
	e := n.Box(c).Radius(RadiusLG).Background(t.Tokens.Color("state-selected")).AccessHidden(true)
	if c.Preferences().ReduceMotion {
		return e
	}
	started := n.Local(e, "pulse", func() time.Time { return c.Now() })
	phase := float32(c.Now().Sub(*started)%(2*time.Second)) / float32(time.Second)
	if phase > 1 {
		phase = 2 - phase
	}
	e.Opacity(1 - .5*float32(n.CubicBezier(.4, 0, .6, 1)(phase)))
	c.AnimationFrame()
	return e
}

func disclosureEase(sidebar bool) func(float32) float32 {
	if sidebar {
		return n.CubicBezier(.22, 1, .36, 1)
	}
	return n.CubicBezier(.16, 1, .3, 1)
}
