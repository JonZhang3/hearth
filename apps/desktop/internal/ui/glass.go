package ui

import (
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

var glassBackdrop = func() *shader.Shader {
	s, err := shader.Compile(`package main
var Tint vec4

func Fragment(dst vec4, pos vec2) vec4 {
 return vec4(Tint.rgb * Tint.a, Tint.a) + backdropSample(pos) * (1 - Tint.a)
}`)
	if err != nil {
		panic(err)
	}
	return s
}()

// PaintGlass draws a tinted surface over a blurred backdrop. It uses an
// opaque fill when the desktop asks for less transparency, and where the CPU
// draws, which would take seconds to blur.
func PaintGlass(p *n.Painter, bounds n.Rect, clip float32, radii [4]float32, blur float32, surface n.Color, opacity float32) {
	p.Clip(bounds, clip, func() {
		if p.Preferences().ReduceTransparency || !p.Accelerated() {
			p.FillRadii(bounds, radii, surface)
			return
		}
		// Blend the backdrop and tint before the painter applies the surface fade.
		glassBackdrop.Draw(p, bounds, shader.Options{
			BackdropBlur: blur,
			Uniforms:     map[string]any{"Tint": surface.Alpha(opacity)},
		})
	})
}

// PopoverSurface applies the shared popup material and its edge.
func (t *Theme) PopoverSurface(c *n.Context, panel n.Element, radius float32) {
	t.popupSurface(c, panel, radius, t.Tokens.Color("edge-strong"))
}

func (t *Theme) popupSurface(c *n.Context, panel n.Element, radius float32, edge n.Color) {
	const borderWidth, blur, opacity = 1, 40, .98
	surface := t.Tokens.Color("popover")
	panel.Radius(radius).TextColor(t.Tokens.Color("popover-foreground"))
	if c.Preferences().ReduceTransparency {
		panel.Background(surface).Border(borderWidth, edge)
		return
	}
	panel.Background(n.Transparent).Border(borderWidth, n.Transparent).Draw(func(p *n.Painter, bounds n.Rect) {
		PaintGlass(p, bounds, radius, [4]float32{radius, radius, radius, radius}, blur, surface, opacity)
		// Draw the border over the glass while reserving its normal layout inset.
		p.Stroke(bounds, edge, radius, borderWidth)
	})
}
