package main

import (
	"strings"
	"time"

	n "github.com/egoist/mygo/ui"
)

const (
	sidebarTitleHoverDelay  = 300 * time.Millisecond
	sidebarTitleScrollSpeed = 40 // DIPs per second
	sidebarTitleFadeWidth   = 9
)

var sidebarTitleSingleLine = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\u2028", " ", "\u2029", " ")

type sidebarTitleLayer struct {
	layout                 *n.TextLayout
	width, height          float32
	opacity, reveal, shift float32
	rtl                    bool
}

type sidebarTitleState struct {
	text             string
	font             n.Font
	current          sidebarTitleLayer
	outgoing         []sidebarTitleLayer
	changed, hovered time.Time
	paintedProgress  float32
}

func (d *desktop) sidebarChatTitle(ctx *n.Context, title n.Element, text string, color n.Color, hovered bool) {
	t := d.theme
	font := n.Font{Family: t.UIFont, Size: t.UIFontSize, Weight: 400, Lang: ctx.Locale()}
	motion := t.Tokens.Animation("motion-emphasis", "easing-standard")
	if ctx.Preferences().ReduceMotion {
		motion.Duration = 0
		hovered = false
	}
	state := n.Local(title, "motion", func() sidebarTitleState { return sidebarTitleState{} })
	state.update(text, font, ctx.Now(), motion)
	if !hovered || !ctx.Preferences().Hover() {
		state.hovered = time.Time{}
		hovered = false
	}
	title.Draw(func(p *n.Painter, bounds n.Rect) {
		state.paint(p, bounds, color, hovered, motion)
	})
}

func (s *sidebarTitleState) progress(now time.Time, motion n.Animation) float32 {
	if s.changed.IsZero() || motion.Duration <= 0 || now.Sub(s.changed) >= motion.Duration {
		return 1
	}
	return motion.Ease(max(0, float32(now.Sub(s.changed))/float32(motion.Duration)))
}

func (s *sidebarTitleState) update(text string, font n.Font, now time.Time, motion n.Animation) {
	if motion.Duration <= 0 {
		s.changed, s.outgoing = time.Time{}, nil
	}
	if s.current.layout != nil && s.text == text && s.font == font {
		return
	}
	if s.current.layout != nil && s.text != text && s.font == font && motion.Duration > 0 {
		// Preserve the visible layers when a new title interrupts a reveal.
		progress := s.paintedProgress
		kept := s.outgoing[:0]
		for _, layer := range s.outgoing {
			layer.opacity *= 1 - progress
			if layer.opacity >= .01 {
				kept = append(kept, layer)
			}
		}
		clear(s.outgoing[len(kept):])
		s.outgoing = kept
		if progress >= .01 {
			previous := s.current
			previous.opacity, previous.reveal = progress, sidebarTitleReveal(progress)
			s.outgoing = append(s.outgoing, previous)
		}
		s.changed, s.paintedProgress = now, 0
	} else {
		s.changed, s.outgoing = time.Time{}, nil
		s.paintedProgress = 1
	}
	s.hovered = time.Time{}
	s.text, s.font = text, font
	layout := n.ShapeText(sidebarTitleSingleLine.Replace(text), font, 0)
	w, h := layout.Size()
	lines := layout.Lines()
	s.current = sidebarTitleLayer{layout: layout, width: w, height: h, opacity: 1, reveal: 1, rtl: len(lines) > 0 && lines[0].RTL}
}

func sidebarTitleReveal(progress float32) float32 { return min(1, 1.5*progress) }

func (s *sidebarTitleState) paint(p *n.Painter, bounds n.Rect, color n.Color, hovered bool, motion n.Animation) {
	if bounds.W <= 0 {
		s.hovered = time.Time{}
		s.current.shift = 0
		return
	}
	progress := s.progress(p.Now(), motion)
	s.paintedProgress = progress
	if progress < 1 {
		for _, layer := range s.outgoing {
			layer.opacity *= 1 - progress
			layer.paint(p, bounds, color)
		}
		incoming := s.current
		incoming.opacity, incoming.reveal = progress, sidebarTitleReveal(progress)
		incoming.paint(p, bounds, color)
		p.AnimationFrameRate(60)
		return
	}
	s.changed, s.outgoing = time.Time{}, nil
	overflow := s.current.width - bounds.W
	if hovered && overflow > 0 {
		if s.hovered.IsZero() {
			s.hovered = p.Now()
		}
		elapsed := p.Now().Sub(s.hovered) - sidebarTitleHoverDelay
		s.current.shift = min(overflow, max(0, float32(elapsed.Seconds())*sidebarTitleScrollSpeed))
		if elapsed < 0 {
			p.After(-elapsed)
		} else if s.current.shift < overflow {
			p.AnimationFrameRate(60)
		}
	} else {
		s.hovered = time.Time{}
		s.current.shift = 0
	}
	s.current.paint(p, bounds, color)
}

func (l sidebarTitleLayer) paint(p *n.Painter, bounds n.Rect, color n.Color) {
	viewport := min(bounds.W, l.width)
	visible := viewport * l.reveal
	if l.opacity <= 0 || visible <= 0 {
		return
	}
	shift := min(l.shift, l.width-viewport)
	startFade := min(sidebarTitleFadeWidth, shift, visible/2)
	endFade := min(sidebarTitleFadeWidth, max(0, l.width-shift-visible), visible/2)
	x := bounds.X - shift
	if l.rtl {
		x = bounds.X + viewport - l.width + shift
	}
	y := bounds.Y + (bounds.H-l.height)/2
	// Clip distances are measured from the reading start of the shaped line.
	paint := func(from, to, alpha float32) {
		if to > from {
			if l.rtl {
				from, to = viewport-to, viewport-from
			}
			p.Clip(n.Rect{X: bounds.X + from, Y: bounds.Y, W: to - from, H: bounds.H}, 0, func() {
				p.TextLayout(l.layout, x, y, color.Alpha(l.opacity*alpha))
			})
		}
	}
	paint(startFade, visible-endFade, 1)
	// Clip the same shaped line into narrow bands so the fade works over any row fill.
	const bands = 6
	for i := range bands {
		from, to := float32(i)/bands, float32(i+1)/bands
		alpha := (from + to) / 2
		paint(startFade*from, startFade*to, alpha)
		paint(visible-endFade*to, visible-endFade*from, alpha)
	}
}
