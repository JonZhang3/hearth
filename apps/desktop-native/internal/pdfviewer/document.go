// Package pdfviewer opens authorized PDF bytes and renders bounded page images.
package pdfviewer

import (
	"context"
	"errors"
	"image"
	"image/color"
	"math"

	"github.com/timzifer/cera"
	"github.com/timzifer/cera/fonts/cjk"
	"github.com/timzifer/cera/fonts/cjk/cns1"
	"github.com/timzifer/cera/fonts/cjk/gb1"
	"github.com/timzifer/cera/fonts/cjk/japan1"
	"github.com/timzifer/cera/fonts/cjk/korea1"
)

// Size measures a displayed page in points, including its intrinsic rotation.
type Size struct{ Width, Height float64 }

// Document shares immutable page geometry and a bounded text index across workers.
type Document struct {
	Pages []Size
	Max   Size
	Index *cera.TextIndex
}

// Open resolves page geometry off the UI thread.
func Open(ctx context.Context, data []byte) (*Document, error) {
	doc, err := cera.OpenWith(data, cera.OpenOptions{
		Fonts:            cjk.Provider{japan1.Collection, gb1.Collection, cns1.Collection, korea1.Collection},
		ImageCacheBytes:  32 << 20,
		StreamCacheBytes: 16 << 20,
	})
	if err != nil {
		return nil, err
	}
	if doc.NumPages() == 0 {
		return nil, errors.New("empty PDF")
	}
	d := &Document{Index: cera.NewTextIndex(doc, cera.TextOptions{}, 12)}
	for i := 0; i < doc.NumPages(); i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page, err := doc.Page(i)
		if err != nil {
			return nil, err
		}
		w, h := page.Size()
		if !(w > 0 && h > 0 && w <= math.MaxInt32 && h <= math.MaxInt32) {
			return nil, errors.New("invalid PDF page dimensions")
		}
		d.Pages = append(d.Pages, Size{w, h})
		d.Max.Width = max(d.Max.Width, w)
		d.Max.Height = max(d.Max.Height, h)
	}
	return d, nil
}

// RasterScale is the effective pixels per point used for rendering and cache identity.
func (s Size) RasterScale(requested, pixelBudget float64) float64 {
	return min(requested, 4096/max(s.Width, s.Height), math.Sqrt(min(pixelBudget, 2<<20)/(s.Width*s.Height)))
}

// Render caps both dimensions and pixel count before allocating a raster.
func (d *Document) Render(ctx context.Context, i int, scale float64) (*image.RGBA, []cera.Link, error) {
	p, err := d.Index.Document().Page(i)
	if err != nil {
		return nil, nil, err
	}
	scale = d.Pages[i].RasterScale(scale, 2<<20)
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	img := image.NewRGBA(p.Bounds(scale))
	if err := p.Render(ctx, img, cera.RenderOptions{Scale: scale, Background: color.RGBA{255, 255, 255, 255}, Workers: 1}); err != nil {
		return nil, nil, err
	}
	return img, p.Links(), nil
}
