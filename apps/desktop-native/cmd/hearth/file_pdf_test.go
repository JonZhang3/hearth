package main

import (
	"context"
	"image"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/pdfviewer"
	n "github.com/egoist/mygo/ui"
	"github.com/timzifer/cera"
)

// A reader can follow links without a pointer, find text beyond the viewport,
// and return to that passage after using another tab.
func TestPDFReadingAcrossTabs(t *testing.T) {
	raw, err := os.ReadFile("testdata/pdf-navigation.pdf")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	doc, err := pdfviewer.Open(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	file := &fileView{}
	state := &file.pdf
	*state = filePDFState{ctx: ctx, cancel: stop, doc: doc, scale: 1, zoom: 1, pages: map[int]*pdfPage{}}
	// Preload the two page workers' results for a deterministic input and layout loop.
	loadPages := func() {
		t.Helper()
		for i := range doc.Pages {
			img, links, err := doc.Render(ctx, i, 2)
			if err != nil {
				t.Fatal(err)
			}
			text, err := doc.Index.Page(ctx, i)
			if err != nil {
				t.Fatal(err)
			}
			body, targets := pdfAccessibility(text, links)
			state.pages[i] = &pdfPage{scale: doc.Pages[i].RasterScale(2, 2<<20), cancel: func() {}, bitmap: n.NewBitmap(img), text: text, links: links, body: body, accessibleLinks: targets}
		}
	}
	loadPages()
	visible := true
	desktop := &desktop{}
	view := n.NewTester(func(ctx *n.Context) {
		n.Column(ctx).Fill().Children(func() {
			if visible {
				desktop.pdfPages(ctx, state)
			}
		})
	}, 300, 200)
	view.Frame()

	body := state.pages[0].body
	if _, ok := view.AccessByRole(n.RoleText, body); !ok || !strings.Contains(body, "Offscreen") {
		t.Fatal("reader cannot access the first page text")
	}
	link := func() n.AccessInfo {
		info, ok := view.AccessByRole(n.RoleLink, "Second page")
		if !ok {
			t.Fatal("missing named document link")
		}
		return info
	}
	for i := 0; i < 12 && !link().Focused; i++ {
		view.Key(0, n.KeyTab)
	}
	if !link().Focused {
		t.Fatal("tab traversal did not reach the document link")
	}
	view.Key(0, n.KeyEnter)
	view.Frame()
	if row, _, _ := state.list.ScrollAnchor(); row != 1 {
		t.Fatalf("link opened page %d, want page 2", row+1)
	}

	// A destination into the middle of a wide page must expose its exact passage.
	for _, dest := range []struct {
		target      cera.LinkTarget
		x, y, scale float64
	}{
		{cera.LinkTarget{Page: 1, Fit: "XYZ", Params: []float64{400, 550, 1.5}}, 400, 150, 1.5},
		{cera.LinkTarget{Page: 1, Fit: "FitR", Params: []float64{600, 400, 800, 500}}, 600, 200, (state.viewportWidth - 8) / 200},
	} {
		target, ok := doc.Index.Document().Destination(&dest.target)
		if !ok {
			t.Fatal("unresolved destination")
		}
		state.destination = &target
		view.Frame()
		row, inset, _ := state.list.ScrollAnchor()
		if row != 1 || math.Abs(state.scale-dest.scale) > .01 || math.Abs(float64(state.scroll.X)-dest.x*dest.scale) > 1 || math.Abs(inset-dest.y*dest.scale) > 1 {
			t.Fatalf("%s: page %d at (%v,%v) scale %v", target.Fit, row, state.scroll.X, inset, state.scale)
		}
	}
	state.fitCurrentPage(0)
	if state.fitPage != 1 || state.scroll.X != 0 {
		t.Fatal("fit width did not return to the left edge of the current page")
	}
	for i, size := range doc.Pages {
		state.fitPage, state.zoom = i, 0
		view.Frame()
		if math.Abs(state.scale*size.Width-(state.viewportWidth-8)) > 1 {
			t.Fatal("fit width used another page")
		}
	}
	state.zoom = -1
	state.fitPage = 0
	// A short viewport makes page height the limiting dimension.
	if got := state.layoutScale(n.Rect{W: 800, H: 128}); math.Abs(got-.3) > 1e-6 {
		t.Fatalf("fit page scale %g", got)
	}
	state.zoom = 1
	view.Frame()

	state.query = "Offscreen"
	text := state.pages[0].text
	hits := text.Find(state.query, cera.SearchOptions{})
	if len(hits) != 2 {
		t.Fatal("fixture must contain two matches on the same line")
	}
	box := text.Quads(hits[0].Range)[0].Bounds()
	state.searched = state.query
	state.hits = map[int][]cera.TextRange{}
	for _, h := range hits {
		state.hits[0] = append(state.hits[0], h.Range)
		state.matches = append(state.matches, pdfMatch{0, text.Quads(h.Range)[0].Bounds(), h.Range})
	}
	state.current = len(hits) - 1
	desktop.pdfFind(state)
	view.Frame()
	row, y, _ := state.list.ScrollAnchor()
	x := state.scroll.X
	if row != 0 || float64(x) > box.X0 || float64(x)+state.viewportWidth < box.X1 {
		t.Fatalf("search left %v outside the viewport at (%v,%v)", box, x, y)
	}
	// Keep both hits in view while advancing to the next occurrence.
	state.scroll.X = float32(box.X0 - 16)
	view.Frame()
	x = state.scroll.X
	_, y, _ = state.list.ScrollAnchor()
	activePixels := func(img *image.RGBA, b cera.Rect) int {
		count := 0
		for py := int(b.Y0 - y); py < int(b.Y1-y); py++ {
			for px := int(b.X0 - float64(x)); px < int(b.X1-float64(x)); px++ {
				c := img.RGBAAt(px, py)
				if c.R > 200 && c.G < 185 && c.B < 110 {
					count++
				}
			}
		}
		return count
	}
	for i := range hits {
		frame := view.Image()
		active := activePixels(frame, state.matches[i].bounds)
		other := activePixels(frame, state.matches[1-i].bounds)
		if active < 20 || active < 3*other {
			t.Fatalf("active highlight %d: %d orange pixels, other hit %d", i, active, other)
		}
		desktop.pdfFind(state)
		view.Frame()
	}
	state.anchor, state.head = cera.DocPos{Pos: 1}, cera.DocPos{Pos: 4}
	visible = false
	view.Frame()
	file.hideFilePDF()
	if state.doc != doc || ctx.Err() != nil || len(state.pages) != 0 {
		t.Fatal("inactive tab lost its document or kept its page rasters")
	}
	loadPages()
	visible = true
	view.Frame()
	restored, inset, _ := state.list.ScrollAnchor()
	if restored != row || math.Abs(inset-y) > 1 || state.scroll.X != x || state.zoom != 1 || state.searched != "Offscreen" || state.head.Pos != 4 {
		t.Fatal("returning to the PDF lost the reading position, search or selection")
	}
}

// An unembedded font must still produce readable glyphs in each supported CJK collection.
func TestPDFUnembeddedCJK(t *testing.T) {
	raw, err := os.ReadFile("testdata/pdf-cjk.pdf")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	doc, err := pdfviewer.Open(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	for i, script := range []string{"Japanese", "Simplified Chinese", "Traditional Chinese", "Korean"} {
		t.Run(script, func(t *testing.T) {
			img, _, err := doc.Render(ctx, i, 1)
			if err != nil {
				t.Fatal(err)
			}
			// The fixture lays out three full-width 22-point glyphs from x=20.
			for glyph := 0; glyph < 3; glyph++ {
				ink := 0
				for x := 20 + 22*glyph; x < 20+22*(glyph+1); x++ {
					for y := 0; y < img.Bounds().Dy(); y++ {
						if img.RGBAAt(x, y).R < 128 {
							ink++
						}
					}
				}
				if ink < 10 {
					t.Fatalf("glyph %d is blank", glyph)
				}
			}
			page, err := doc.Index.Document().Page(i)
			if err != nil {
				t.Fatal(err)
			}
			var stats cera.Stats
			if err := page.Render(ctx, img, cera.RenderOptions{Scale: 1, Stats: &stats}); err != nil {
				t.Fatal(err)
			}
			if stats.Glyphs != 3 || len(stats.Unsupported) != 0 {
				t.Fatalf("incomplete glyph rendering: %+v", stats)
			}
		})
	}
}
