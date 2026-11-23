package ui

import (
	"math"
	"time"
	"unicode/utf8"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	n "github.com/egoist/mygo/ui"
)

// FastModeState animates only a change in service tier, never a screen remount.
type FastModeState struct {
	initialized, previous bool
	started               time.Time
}

// FastModeToggle follows the source EffortPicker's chip, bolt and width transition.
func (t *Theme) FastModeToggle(ctx *n.Context, state *FastModeState, on bool, label, short, hint string) n.Element {
	if state.initialized && state.previous != on && on {
		state.started = ctx.Now()
	}
	state.initialized, state.previous = true, on
	e := t.ButtonBase(ctx, false).Key(state).Role(n.RoleToggleButton).Checked(on).Label(label).Height(28).PaddingX(6).Radius(RadiusFull).AlignItems(n.Center)
	t.focus(e, false)
	background, color := n.Transparent, t.Tokens.Color("muted-foreground")
	if on {
		background, color = t.Tokens.Color("fast-surface"), t.Tokens.Color("fast")
	} else if e.Hovered() {
		background, color = t.Tokens.Color("state-hover"), t.Tokens.Color("foreground")
	}
	e.Background(t.color(e, "background", background, e.Pressed())).TextColor(t.color(e, "foreground", color, e.Pressed()))
	press := float32(1)
	if e.Pressed() {
		press = .95
	}
	scale := e.AnimateTo("press", press, t.Tokens.Animation("motion-fast", "easing-standard"))
	t.Tooltip(ctx, e, hint)
	e.Scale(scale, scale)
	spring := n.Animation{Spring: n.SpringOptions{Stiffness: 460, Damping: 30, Mass: .55}}
	width, _ := ctx.MeasureText(10000, n.Span{Text: short, Font: t.UIFont, Size: t.UIFontSize, Weight: 600})
	width = float32(math.Ceil(float64(width) + float64(utf8.RuneCountInString(short))*.025*float64(t.UIFontSize)))
	target := float32(0)
	if on {
		target = width + 6
	}
	labelWidth := max(0, e.AnimateTo("label-width", target, spring))
	alpha := e.AnimateTo("label-opacity", boolFloat(on), spring)
	e.Children(func() {
		icon := icons.Get("ZapIcon", false)
		if on {
			icon = icons.Filled("ZapIcon")
		}
		bolt := n.Icon(ctx, icon).Size(16, 16)
		elapsed := ctx.Now().Sub(state.started)
		if on && !state.started.IsZero() && elapsed < 420*time.Millisecond && !ctx.Preferences().ReduceMotion {
			p := float32(n.CubicBezier(0, 0, .58, 1)(float32(elapsed) / float32(420*time.Millisecond)))
			scale := burstInterpolate(p, []float32{0, .5, 1}, []float32{1, 1.3, 1})
			bolt.Scale(scale, scale).Rotate(burstInterpolate(p, []float32{0, 1.0 / 3, 2.0 / 3, 1}, []float32{0, -14, 10, 0}))
			ctx.AnimationFrame()
		}
		n.Box(ctx).Width(labelWidth).Clip().Opacity(max(0, min(1, alpha))).Children(func() {
			n.Text(ctx, short).Width(width+6).MinWidth(width+6).Shrink(0).Padding(0, 2, 0, 4).SingleLine().FontSize(t.UIFontSize).FontWeight(600).LetterSpacing(.025 * t.UIFontSize)
		})
	})
	return e
}

func boolFloat(value bool) float32 {
	if value {
		return 1
	}
	return 0
}
