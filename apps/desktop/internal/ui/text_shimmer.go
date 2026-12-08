package ui

import (
	"time"

	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// The shader recolors the glyph layer's alpha, preserving shaping, ligatures,
// selection and accessibility rather than drawing a rectangle over the text.
var textShimmerEffect = shader.MustCompile(`package main
var Phase float
var Muted vec4
var Foreground vec4
func ColorEffect(pos vec2, color vec4) vec4 {
 size := rectSize()
 width := max(size.x * 2, 1)
 x := pos.x + (2 - 4 * Phase) * size.x
 x = x - floor(x / width) * width
 direction := vec2(0.9396926, 0.3420201)
 extent := direction.x * width + direction.y * size.y
 at := dot(vec2(x - width / 2, pos.y - size.y / 2), direction) / max(extent, 1) + 0.5
 highlight := clamp(min((at - 0.3) / 0.2, (0.7 - at) / 0.2), 0, 1)
 tint := mix(Muted, Foreground, highlight)
 return vec4(tint.rgb * tint.a * color.a, tint.a * color.a)
}`)

// TextShimmer draws a repeating 110-degree gradient at twice the text width.
// Zero duration uses its 2.5-second default. The caller can style the returned
// text normally; the effect changes only painted glyph colors.
func (t *Theme) TextShimmer(ctx *n.Context, label string, duration time.Duration) n.Element {
	return t.textShimmer(ctx, label, duration, t.Tokens.Color("muted-foreground"), t.Tokens.Color("foreground"))
}

var (
	textShimmerPhase      = textShimmerEffect.Uniform("Phase")
	textShimmerMuted      = textShimmerEffect.Uniform("Muted")
	textShimmerForeground = textShimmerEffect.Uniform("Foreground")
)

// textShimmer sweeps a highlight across label from base to highlight. The
// sweep advances in paint, so a visible status never rebuilds the window.
func (t *Theme) textShimmer(ctx *n.Context, label string, duration time.Duration, base, highlight n.Color) n.Element {
	if duration <= 0 {
		duration = 2500 * time.Millisecond
	}
	e := n.Text(ctx, label).FontSize(t.UIFontSize)
	values := *n.Local(e, "shimmer-values", textShimmerEffect.NewValues)
	values.Color(textShimmerMuted, base).Color(textShimmerForeground, highlight)
	if ctx.Preferences().ReduceMotion {
		values.Float(textShimmerPhase, .5)
	} else {
		born := n.Local(e, "shimmer-clock", func() time.Time { return ctx.Now() })
		// Draw runs before the effect composites the text, so the phase it
		// sets applies to the same frame.
		e.Draw(func(p *n.Painter, _ n.Rect) {
			values.Float(textShimmerPhase, float32(p.Now().Sub(*born)%duration)/float32(duration))
			p.AnimationFrameRate(60)
		})
		values.Float(textShimmerPhase, float32(ctx.Now().Sub(*born)%duration)/float32(duration))
	}
	e.Effect(textShimmerEffect.Effect(shader.Options{Values: values}))
	return e
}

// ThinkingShimmer preserves the agent loading component's faster sweep. It
// rests on the faint tier the Chat's elapsed and tool rows use, so live and
// settled process rows read as one tone, and its highlight is one tier up.
func (t *Theme) ThinkingShimmer(ctx *n.Context, label string) n.Element {
	return t.textShimmer(ctx, label, 1800*time.Millisecond, t.Tokens.Color("faint-foreground"), t.Tokens.Color("muted-foreground")).FontWeight(400)
}
