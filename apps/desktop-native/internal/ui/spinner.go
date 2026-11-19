package ui

import (
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	n "github.com/egoist/mygo/ui"
	"time"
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
