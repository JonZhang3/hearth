package main

import (
	"math"

	n "github.com/egoist/mygo/ui"
)

// sidebarDissolveEffect samples the actual MyGo row raster on the GPU. The
// swept remainder stays crisp and moving cells carry the source alpha and ink.
type sidebarDissolveEffect struct {
	progress float32
	seed     uint32
	ash      n.Color
}

func (fx sidebarDissolveEffect) EffectMargin() n.Point { return n.Point{} }

func (fx sidebarDissolveEffect) PaintEffect(p *n.Painter, box n.Rect, content *n.Bitmap, inset n.Point) {
	scale := p.Scale()
	if scale <= 0 {
		return
	}
	width, height := int(math.Round(float64(box.W*scale))), int(math.Round(float64(box.H*scale)))
	if width <= 0 || height <= 0 {
		return
	}
	const sweep = .42
	front := min(width, int(fx.progress/sweep*float32(width)))
	step := max(1, int(math.Round(float64(2*scale))))
	columns, rows := (width+step-1)/step, (height+step-1)/step
	cell := step * max(1, int(math.Ceil(math.Sqrt(float64(columns*rows)/4000))))
	state := fx.seed
	random := func() float32 {
		state += 0x6d2b79f5
		v := (state ^ (state >> 15)) * (1 | state)
		v = (v + (v^(v>>7))*(61|v)) ^ v
		return float32(v^(v>>14)) / 4294967296
	}
	white := n.RGB(255, 255, 255)
	for sy := 0; sy < height; sy += cell {
		for sx := 0; sx < width; sx += cell {
			delay := float32(sx)/float32(width)*sweep + random()*.14
			flight := .34 + random()*.1
			dx, dy := 36+random()*92, -18-random()*58
			angle := random() * math.Pi * 2
			if sx >= front && fx.progress <= delay {
				continue
			}
			age := min(1, max(0, (fx.progress-delay)/flight))
			alpha := float32(math.Pow(float64(1-age), 1.3))
			if alpha <= .01 {
				continue
			}
			ease := age*age*(3-2*age)*.35 + age*age*.65
			wobble := float32(math.Sin(float64(angle+age*math.Pi*3))) * 3 * age
			size := max(1, float32(math.Round(float64(float32(cell)*(1-age*.45))))) / scale
			src := n.Rect{X: inset.X + float32(min(sx+cell/2, width-1)), Y: inset.Y + float32(min(sy+cell/2, height-1)), W: 1, H: 1}
			dst := n.Rect{X: box.X + float32(sx)/scale + dx*ease, Y: box.Y + float32(sy)/scale + dy*ease + wobble, W: size, H: size}
			tint := white.Mix(fx.ash, min(1, age*2.2)).Alpha(alpha)
			p.ImageRegion(content, src, dst, n.ImageOptions{Tint: tint})
		}
	}
	if front < width {
		src := n.Rect{X: inset.X + float32(front), Y: inset.Y, W: float32(width - front), H: float32(height)}
		dst := n.Rect{X: box.X + float32(front)/scale, Y: box.Y, W: float32(width-front) / scale, H: box.H}
		p.ImageRegion(content, src, dst, n.ImageOptions{})
	}
}
