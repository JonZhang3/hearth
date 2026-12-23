package main

import (
	"time"

	n "github.com/egoist/mygo/ui"
)

var sidebarIconBadges = map[string]*n.SVG{
	"remote":   n.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8" fill="currentColor"><path d="M2.25 7.25A1.85 1.85 0 0 1 1.9 3.6 2.45 2.45 0 0 1 6.5 3.25 2 2 0 0 1 6.1 7.25z"/></svg>`)),
	"chat":     n.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8" fill="currentColor"><path d="M2.75.75h2.5A2.25 2.25 0 0 1 7.5 3v.5a2.25 2.25 0 0 1-2.25 2.25H3.6L1.95 7.25a.3.3 0 0 1-.5-.22V5.6A2.25 2.25 0 0 1 .5 3.5V3A2.25 2.25 0 0 1 2.75.75"/></svg>`)),
	"terminal": n.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8" fill="currentColor"><path fill-rule="evenodd" d="M2.5.5h3a2 2 0 0 1 2 2v3a2 2 0 0 1-2 2h-3a2 2 0 0 1-2-2v-3a2 2 0 0 1 2-2M1.85 2.95l1.1 1.05-1.1 1.05.7.7L4.35 4 2.55 2.25zM4.5 5h1.6v.9H4.5z"/></svg>`)),
}

var badgePulseEase = n.CubicBezier(.4, 0, .6, 1)

func (d *desktop) sidebarBadgedIcon(ctx *n.Context, base func() n.Element, badge, status string) n.Element {
	return d.badgedIcon(ctx, 14, base, badge, status)
}

// badgedIcon keeps the badge gap transparent so selection and hover paint
// through it.
func (d *desktop) badgedIcon(ctx *n.Context, size float32, base func() n.Element, badge, status string) n.Element {
	mark := sidebarIconBadges[badge]
	if mark == nil {
		return base().Size(size, size).Shrink(0).AccessHidden(true)
	}
	return n.Box(ctx).Size(size, size).Shrink(0).AccessHidden(true).Children(func() {
		base().Size(size, size).MaskRadialGradient(n.RadialGradient{
			Center: n.Point{X: (size - 2) / size, Y: (size - 2) / size}, Radius: 5.5,
			Stops: []n.GradientStop{{Color: n.Transparent, At: 5.0 / 5.5}, {Color: n.RGB(255, 255, 255), At: 1}},
		})
		if badge == "remote" && status == "connecting" && !ctx.Preferences().ReduceMotion {
			// Pulse in paint only, so the connecting badge never rebuilds the window.
			color := d.agentActivityColor("waiting-input")
			e := n.Box(ctx).Absolute().Right(-2).Bottom(-2).Size(8, 8).AccessHidden(true)
			start := n.Local(e, "connecting", func() time.Time { return ctx.Now() })
			e.Draw(func(p *n.Painter, box n.Rect) {
				phase := float32(p.Now().Sub(*start)%(2*time.Second)) / float32(time.Second)
				p.Icon(mark, box, color.Alpha(1-.5*badgePulseEase(2*min(phase, 1-phase))))
				p.AnimationFrameRate(30)
			})
			return
		}
		e := n.Icon(ctx, mark).Absolute().Right(-2).Bottom(-2).Size(8, 8).Opacity(.7)
		if badge == "remote" {
			color, alpha := d.theme.Tokens.Color("muted-foreground"), float32(.7)
			switch status {
			case "connected":
				color, alpha = d.agentActivityColor("done"), 1
			case "connecting":
				color, alpha = d.agentActivityColor("waiting-input"), 1
			case "error":
				color, alpha = d.agentActivityColor("failed"), 1
			}
			e.TextColor(color).Opacity(alpha)
		}
	})
}
