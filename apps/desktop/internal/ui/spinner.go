package ui

import (
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	n "github.com/egoist/mygo/ui"
)

// Spinner uses the same Loading03 paths, two-point stroke and linear one-second spin.
// Reduced motion retains the status icon without continuous rotation.
func (t *Theme) Spinner(ctx *n.Context, label string) n.Element {
	e := n.Icon(ctx, icons.Get("Loading03Icon", true)).Size(16, 16).Role(n.RoleStatus).Label(label)
	born := n.Local(e, "spin-origin", func() time.Time { return ctx.Now() })
	if !ctx.Preferences().ReduceMotion {
		e.Rotate(float32(ctx.Now().Sub(*born)%time.Second) / float32(time.Second) * 360)
		ctx.AnimationFrame()
	}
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
