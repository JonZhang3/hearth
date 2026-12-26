package intro

import "github.com/egoist/mygo/ui/shader"

// roomShader paints the room from its two plates: the cold one around the pit
// as far as a small flame reaches, and the lit one, which opens from the fire.
// Glows tint only what is painted, so none of them shows on the desktop.
var roomShader = shader.MustCompile(`package main

var Origin vec2 // Of the painted area in the plates, in their pixels.
var Night, NightRadius, LitRadius, Fade float
var NightCenter, LitCenter vec2
var Glows [6]vec4 // Center, radius and strength.
var GlowColors [6]vec4

func Fragment(dst vec4, pos vec2) vec4 {
	at := pos + Origin
	lit := image0Sample(at) * (1 - clamp((distance(at, LitCenter)/LitRadius-0.5)/0.5, 0, 1))
	dark := image1Sample(at) * Night * (1 - clamp((distance(at, NightCenter)/NightRadius-0.45)/0.55, 0, 1))
	c := lit + dark*(1-lit.a)
	for i := 0; i < 6; i++ {
		d := distance(at, Glows[i].xy) / max(Glows[i].z, 1)
		// A bright middle and a long, faint edge.
		glow := max(0, max(1-d*1.55, 0.4*(1-d)/0.6*step(0.4, d)))
		c = vec4(mix(c.rgb, GlowColors[i].rgb*c.a, clamp(glow, 0, 1)*Glows[i].w), c.a)
	}
	return c * Fade
}
`)

// fireShader paints the fire as three sets of tongues, each a leaf on a swaying
// spine that is wide at the foot and ends in a thin tip. Foot is the middle of
// the fire's foot in the rectangle.
var fireShader = shader.MustCompile(`package main

var Foot vec2
var Time, Up, Fade float

// tongue returns how much of the pixel at q the tongue covers, and how high in
// the tongue the pixel is, from 0 at the foot to 1 at the tip.
func tongue(q vec2, x, width, height, phase, lean, soft float) vec2 {
	h := height * Up * (1 + 0.08*sin(Time*6.3+phase) + 0.05*sin(Time*10.7+phase*2))
	k := q.y / max(h, 1)
	at := clamp(k, 0, 1)
	spine := x + lean*at*at + at*width*(0.42*sin(Time*4.6+phase-at*4.2)+0.16*sin(Time*9.1+phase*1.7-at*7))
	half := width * 0.5 * sin(3.14159265*pow(0.10+0.90*at, 0.58)) * (1 - 0.12*at)
	cover := 1 - smoothstep(half-soft, half+soft, abs(q.x-spine))
	cover *= smoothstep(-width*0.12, 0, q.y) * (1 - smoothstep(h-2*soft, h, q.y))
	return vec2(cover, at)
}

// over paints a color that is not premultiplied over c.
func over(c vec4, color vec4, cover float) vec4 {
	a := color.a * cover
	return vec4(color.rgb*a, a) + c*(1-a)
}

func outer(k float) vec4 {
	c := mix(vec4(1, 0.627, 0.157, 0.92), vec4(0.988, 0.478, 0.094, 0.9), clamp(k/0.4, 0, 1))
	c = mix(c, vec4(0.910, 0.282, 0.063, 0.72), clamp((k-0.4)/0.42, 0, 1))
	return mix(c, vec4(0.784, 0.157, 0.039, 0.1), clamp((k-0.82)/0.18, 0, 1))
}

func middle(k float) vec4 {
	c := mix(vec4(1, 0.769, 0.329, 0.95), vec4(1, 0.643, 0.180, 0.88), clamp(k/0.45, 0, 1))
	return mix(c, vec4(0.973, 0.431, 0.094, 0.25), clamp((k-0.45)/0.55, 0, 1))
}

func core(k float) vec4 {
	c := mix(vec4(1, 0.957, 0.769, 0.95), vec4(1, 0.871, 0.502, 0.85), clamp(k/0.5, 0, 1))
	return mix(c, vec4(1, 0.706, 0.235, 0), clamp((k-0.5)/0.5, 0, 1))
}

func Fragment(dst vec4, pos vec2) vec4 {
	q := vec2(pos.x-Foot.x, Foot.y-pos.y)
	c := vec4(0)
	t := tongue(q, -50, 40, 84, 0, -14, 2)
	c = over(c, outer(t.y), t.x)
	t = tongue(q, 50, 42, 92, 2.1, 16, 2)
	c = over(c, outer(t.y), t.x)
	t = tongue(q, -20, 58, 140, 4, -10, 2)
	c = over(c, outer(t.y), t.x)
	t = tongue(q, 24, 54, 128, 1.2, 18, 2)
	c = over(c, outer(t.y), t.x)
	t = tongue(q, 2, 70, 176, 3.1, 8, 2)
	c = over(c, outer(t.y), t.x)
	t = tongue(q, -34, 34, 62, 1, -8, 1.4)
	c = over(c, middle(t.y), t.x)
	t = tongue(q, 36, 34, 72, 3.4, 10, 1.4)
	c = over(c, middle(t.y), t.x)
	t = tongue(q, -10, 48, 112, 5.2, -6, 1.4)
	c = over(c, middle(t.y), t.x)
	t = tongue(q, 10, 44, 132, 2.4, 10, 1.4)
	c = over(c, middle(t.y), t.x)
	t = tongue(q, -18, 28, 52, 2, -4, 2.5)
	c = over(c, core(t.y), t.x)
	t = tongue(q, 18, 28, 58, 4.4, 6, 2.5)
	c = over(c, core(t.y), t.x)
	t = tongue(q, 0, 36, 82, 0.6, 3, 2.5)
	c = over(c, core(t.y), t.x)
	return c * Fade
}
`)

// puffStride is how many values puffShader reads for each puff: a color, its
// strength, how much of the radius is solid, and how much it adds light rather
// than covers.
const puffStride = 6

// puffShader paints the many soft spots of steam, sparks and shade in one draw.
var puffShader = shader.MustCompile(`package main

func Fragment(dst vec4, pos vec2) vec4 {
	d := length(pos*2/rectSize() - vec2(1))
	a := instanceData(3) * (1 - clamp((d-instanceData(4))/(1-instanceData(4)), 0, 1))
	return vec4(vec3(instanceData(0), instanceData(1), instanceData(2))*a, a*(1-instanceData(5)))
}
`)

// openingShader opens a plain surface from the fire outward through a soft edge
// that carries the fire's light with it.
var openingShader = shader.MustCompile(`package main

var Center vec2
var Radius, Rim, Fade float
var Surface vec4

func Fragment(dst vec4, pos vec2) vec4 {
	d := distance(pos, Center) / Radius
	warm := mix(vec4(1, 0.839, 0.549, 0.25), vec4(1, 0.690, 0.329, 0.95), smoothstep(0.35, 0.75, d))
	c := mix(Surface.rgb, warm.rgb, warm.a*Rim*smoothstep(0, 0.35, d))
	a := (1 - clamp((d-0.6)/0.4, 0, 1)) * Fade
	return vec4(c*a, a)
}
`)
