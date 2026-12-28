package ui

import (
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	n "github.com/egoist/mygo/ui"
)

// DisclosureState retains measured contents until their height/opacity exit ends.
type DisclosureState struct {
	present, target        bool
	started                time.Time
	from, progress, height float32
}

// DisclosureButton folds and unfolds what its caller shows while open.
func (t *Theme) DisclosureButton(c *n.Context, label string, open *bool) n.Element {
	icon := "ArrowDown01Icon"
	if *open {
		icon = "ArrowUp01Icon"
	}
	// The padding only gives the focus ring room, so the text keeps the edge.
	button := t.Button(c, ButtonOptions{Label: label, Variant: ButtonText, Size: "sm", Children: func() {
		n.Text(c, label).SingleLine()
		n.Icon(c, icons.Get(icon, false)).Size(14, 14)
	}}).AlignSelf(n.Start).PaddingX(4).MarginStart(-5).Expanded(*open)
	if button.Clicked() {
		*open = !*open
		c.Invalidate()
	}
	return button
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
	wrapper := n.Column(c).FillWidth().Clip().Opacity(s.progress).IgnoreInput(!open).AccessHidden(!open)
	// Content that is open from the start has its own height until it is measured. A height
	// of zero would show it folded for a frame.
	if s.height > 0 || s.progress < 1 {
		wrapper.Height(s.height * s.progress)
	}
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
	return t.SkeletonRadius(c, RadiusLG)
}

var skeletonPulse = n.CubicBezier(.4, 0, .6, 1)

// SkeletonRadius pulses in paint only, so a visible placeholder never
// rebuilds the window while content loads.
func (t *Theme) SkeletonRadius(c *n.Context, radius float32) n.Element {
	e := n.Box(c).Radius(radius).AccessHidden(true)
	color := t.Tokens.Color("state-selected")
	if c.Preferences().ReduceMotion {
		return e.Background(color)
	}
	started := n.Local(e, "pulse", func() time.Time { return c.Now() })
	e.Draw(func(p *n.Painter, box n.Rect) {
		phase := float32(p.Now().Sub(*started)%(2*time.Second)) / float32(time.Second)
		if phase > 1 {
			phase = 2 - phase
		}
		p.Fill(box, color.Alpha(1-.5*skeletonPulse(phase)), min(radius, box.W/2, box.H/2))
		p.AnimationFrameRate(30)
	})
	return e
}

func disclosureEase(sidebar bool) func(float32) float32 {
	if sidebar {
		return n.CubicBezier(.22, 1, .36, 1)
	}
	return n.CubicBezier(.16, 1, .3, 1)
}
