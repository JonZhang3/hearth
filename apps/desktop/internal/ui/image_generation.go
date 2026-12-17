package ui

import (
	"time"

	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// imageGenerationSweep is how long one wave takes to cross the dots.
const imageGenerationSweep = 2400 * time.Millisecond

// A wave crosses a grid of dots from the top left, lifting each dot's size and
// tone. Each dot answers it slightly early or late, so it reads as a swell and
// not as a scan line. The grid fades out toward the edges.
var imageGenerationShader = shader.MustCompile(`package main
var Phase float
var Rest vec4
var Lit vec4
func Fragment(dst vec4, pos vec2) vec4 {
 size := rectSize()
 cell := floor(pos / 12)
 center := cell * 12 + vec2(6, 6)
 noise := fract(sin(dot(cell, vec2(12.9898, 78.233))) * 43758.5453)
 along := (center.x + center.y) / max(size.x + size.y, 1)
 offset := (along + (noise - 0.5) * 0.12 - (Phase * 1.8 - 0.4)) / 0.17
 lift := exp(-offset * offset)
 radius := mix(1, 1.5, lift)
 coverage := clamp((radius - length(pos - center)) * pixelScale() + 0.5, 0, 1)
 edge := min(min(center.x, size.x - center.x), min(center.y, size.y - center.y))
 tint := mix(Rest, Lit, lift)
 alpha := tint.a * coverage * smoothstep(0, 42, edge)
 return vec4(tint.rgb * alpha, alpha)
}`)

var (
	imageGenerationPhase = imageGenerationShader.Uniform("Phase")
	imageGenerationRest  = imageGenerationShader.Uniform("Rest")
	imageGenerationLit   = imageGenerationShader.Uniform("Lit")
)

// ImageGenerationPlaceholder stands in for an image that is being generated.
// It animates in paint only, so waiting never rebuilds the window, and shows
// the dots at rest while the desktop asks for less motion.
func (t *Theme) ImageGenerationPlaceholder(ctx *n.Context) n.Element {
	e := n.Box(ctx).Radius(RadiusLG).Background(t.Tokens.Color("well")).Border(1, t.Tokens.Color("edge")).AccessHidden(true)
	values := *n.Local(e, "values", imageGenerationShader.NewValues)
	values.Color(imageGenerationRest, t.Tokens.Color("faint-foreground").Alpha(.35)).
		Color(imageGenerationLit, t.Tokens.Color("muted-foreground"))
	still := ctx.Preferences().ReduceMotion
	born := *n.Local(e, "clock", func() time.Time { return ctx.Now() })
	e.Draw(func(p *n.Painter, box n.Rect) {
		phase := float32(0)
		if !still {
			phase = float32(p.Now().Sub(born)%imageGenerationSweep) / float32(imageGenerationSweep)
			p.AnimationFrameRate(30)
		}
		values.Float(imageGenerationPhase, phase)
		imageGenerationShader.Draw(p, box, shader.Options{Values: values, Radius: RadiusLG})
	})
	return e
}
