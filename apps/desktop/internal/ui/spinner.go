package ui

import (
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	n "github.com/egoist/mygo/ui"
)

// Spinner uses the same Loading03 paths, two-point stroke and linear one-second spin.
// Reduced motion retains the status icon without continuous rotation.
func (t *Theme) Spinner(ctx *n.Context, label string) n.Element {
	return SpinningIcon(ctx, icons.Get("Loading03Icon", true), time.Second).Role(n.RoleStatus).Label(label)
}

// SpinningIcon is a 16-point icon that turns once per period in the color
// it inherits. It turns in paint, rasterized at each angle as a rotated
// icon element is, so a visible spinner stays sharp and never rebuilds the
// window. Reduced motion shows the icon still.
func SpinningIcon(ctx *n.Context, svg *n.SVG, period time.Duration) n.Element {
	if ctx.Preferences().ReduceMotion {
		return n.Icon(ctx, svg).Size(16, 16)
	}
	e := n.Box(ctx).Size(16, 16)
	born := n.Local(e, "spin-origin", func() time.Time { return ctx.Now() })
	e.Draw(func(p *n.Painter, box n.Rect) {
		degrees := float32(p.Now().Sub(*born)%period) / float32(period) * 360
		p.IconTurned(svg, box, p.TextColor(), degrees)
		p.AnimationFrameRate(60)
	})
	return e
}

// RefreshIcon swaps a refresh button's decorative glyph for the shared spinner.
// The button owns the accessible name and busy state.
func (t *Theme) RefreshIcon(ctx *n.Context, loading bool) n.Element {
	if loading {
		return t.Spinner(ctx, "").AccessHidden(true)
	}
	return n.Icon(ctx, icons.Get("Refresh01Icon", false)).Size(16, 16).AccessHidden(true)
}
