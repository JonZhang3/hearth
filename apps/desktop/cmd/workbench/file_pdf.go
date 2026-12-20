package main

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/pdfviewer"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/timzifer/cera"
)

type filePDFState struct {
	result          *c.FileReadResult
	ctx             context.Context
	cancel          context.CancelFunc
	doc             *pdfviewer.Document
	failed          bool
	list            n.ListState
	scroll          n.ScrollState
	viewportWidth   float64
	fitPage         int
	destination     *cera.Destination
	hidden          bool
	pendingSearch   bool
	zoom, scale     float64 // Zero fits width; negative fits the full page.
	pages           map[int]*pdfPage
	workers         chan struct{}
	query, searched string
	searchCancel    context.CancelFunc
	matches         []pdfMatch
	hits            map[int][]cera.TextRange
	current         int
	anchor, head    cera.DocPos
	dragging        bool
	// unread is whether it failed before its content arrived, so that reading
	// it again may succeed.
	unread bool
}

type pdfMatch struct {
	page   int
	bounds cera.Rect
	span   cera.TextRange
}
type pdfPage struct {
	cancel          context.CancelFunc
	scale           float64
	bitmap          *n.Bitmap
	text            *cera.PageText
	links           []cera.Link
	failed          bool
	body            string
	accessibleLinks []pdfLink
}

type pdfLink struct {
	index  int
	bounds cera.Rect
	label  string
}

// A hidden tab retains its document and reading state, but owns no page renders.
func (s *filePDFState) hide() {
	if s.ctx == nil {
		return
	}
	if s.doc == nil && !s.failed {
		s.close()
		return
	}
	s.hidden = true
	s.dragging = false
	for _, p := range s.pages {
		p.cancel()
	}
	clear(s.pages)
	if s.pendingSearch && s.searchCancel != nil {
		s.searchCancel()
	}
	if row, inset, ok := s.list.ScrollAnchor(); ok {
		s.list.RestoreScrollAnchor(row, inset)
	}
}

func (s *filePDFState) close() {
	if s.cancel != nil {
		s.cancel()
	}
	*s = filePDFState{}
}

func (v *fileView) closeFilePDF() {
	if v != nil {
		v.pdf.close()
	}
}

// openPDF starts a fresh document from the bytes read returns. Closing s drops
// a result still on its way.
func (d *desktop) openPDF(s *filePDFState, read func(context.Context) ([]byte, error)) {
	s.close()
	life, cancel := context.WithCancel(context.Background())
	*s = filePDFState{ctx: life, cancel: cancel, pages: map[int]*pdfPage{}, workers: make(chan struct{}, 2), scale: 1}
	go func() {
		data, err := read(life)
		unread := err != nil
		var doc *pdfviewer.Document
		if err == nil && life.Err() == nil {
			doc, err = pdfviewer.Open(life, data)
		}
		mygo.RunOnMain(func() {
			if life.Err() != nil {
				return
			}
			s.doc, s.failed, s.unread = doc, err != nil, unread
			d.window.Invalidate()
		})
	}()
}

// showPDF resumes what hide stopped.
func (d *desktop) showPDF(s *filePDFState) {
	if !s.hidden {
		return
	}
	s.hidden = false
	if s.pendingSearch {
		query := s.searched
		s.searched = ""
		d.searchPDF(s, query)
	}
}

func (d *desktop) pdfFitWidthLabel() string {
	if d.tr.Locale == "ja" {
		return "幅に合わせる"
	}
	if strings.HasPrefix(d.tr.Locale, "zh") {
		return "适应宽度"
	}
	return "Fit width"
}

func (d *desktop) filePDF(ctx *n.Context, tab *c.FileTab, v *fileView) {
	d.visiblePDFs = append(d.visiblePDFs, v)
	state := &v.pdf
	if state.result != v.result || state.ctx == nil {
		file := *tab
		d.openPDF(state, func(ctx context.Context) ([]byte, error) {
			ctx, stop := context.WithTimeout(ctx, 45*time.Second)
			defer stop()
			if file.ExternalPath != nil {
				var data []byte
				err := d.client.Request(ctx, "terminal.link.preview", terminalFileRequest(&file), &data)
				return data, err
			}
			return d.readWorktreePreview(ctx, file.WorktreeID, file.RelativePath, "application/pdf", 50<<20)
		})
		state.result = v.result
	}
	d.showPDF(state)
	if state.failed {
		n.Text(ctx, d.tr.UserErrorsPreview()).TextColor(d.theme.Tokens.Color("foreground"))
		return
	}
	if state.doc == nil {
		d.theme.Skeleton(ctx).Height(32).FillWidth()
		return
	}
	t := d.theme
	button := func(icon, label string) bool {
		control := t.Button(ctx.Key(icon), u.ButtonOptions{Label: label, Size: "icon-sm", Variant: u.ButtonGhost, MutedForeground: true, Children: func() {
			n.Icon(ctx, icons.Get(icon, false)).Size(16, 16)
		}}).Shrink(0)
		return t.Tooltip(ctx, control, label).Clicked()
	}
	n.Row(ctx).FillWidth().MinWidth(0).AlignItems(n.Center).Gap(2).Padding(4, 8).Children(func() {
		find := false
		n.Box(ctx).Width(224).MinWidth(0).Shrink(1).Children(func() {
			field := t.Input(ctx.Key("query"), &state.query, u.FieldOptions{Label: d.tr.EditorFind(), Placeholder: d.tr.EditorFind()}).Padding(4, 34, 4, 12)
			find = field.Submitted()
			n.Box(ctx).Absolute().Right(2).Top(2).Children(func() {
				if button("Search01Icon", d.tr.EditorFind()) {
					find = true
				}
			})
		})
		if find {
			d.pdfFind(state)
		}
		n.Box(ctx).Grow(1)
		if button("MinusSignIcon", d.tr.BrowserZoomOut()) {
			state.zoom = min(5, max(0.25, state.scale*0.8))
		}
		if button("Add01Icon", d.tr.BrowserZoomIn()) {
			state.zoom = max(0.25, min(5, state.scale*1.25))
		}
		n.Box(ctx).Width(1).Height(16).Margin(0, 5).Background(t.Tokens.Color("edge")).Shrink(0)
		if button("ArrowLeftRightIcon", d.pdfFitWidthLabel()) {
			state.fitCurrentPage(0)
		}
		if button("ShrinkIcon", d.tr.SimulatorFit()) {
			state.fitCurrentPage(-1)
		}
	})
	d.pdfPages(ctx.Key(tab.ID), state)
}

func (s *filePDFState) fitCurrentPage(zoom float64) {
	s.fitPage, _, _ = s.list.ScrollAnchor()
	s.scroll.X = 0
	s.zoom = zoom
}

func (d *desktop) pdfFind(s *filePDFState) {
	d.searchPDF(s, strings.TrimSpace(s.query))
}

func (d *desktop) searchPDF(s *filePDFState, query string) {
	if query == s.searched {
		if len(s.matches) > 0 {
			s.current = (s.current + 1) % len(s.matches)
			s.jumpMatch()
		}
		return
	}
	if s.searchCancel != nil {
		s.searchCancel()
	}
	s.pendingSearch = query != ""
	s.searched = query
	s.hits = nil
	s.matches = nil
	s.current = 0
	if query == "" {
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.searchCancel = cancel
	index := s.doc.Index
	go func() {
		hits := map[int][]cera.TextRange{}
		var matches []pdfMatch
		for i := 0; i < index.Document().NumPages(); i++ {
			if ctx.Err() != nil {
				return
			}
			text, err := index.Page(ctx, i)
			if err != nil {
				continue
			}
			for _, m := range text.Find(query, cera.SearchOptions{}) {
				if ctx.Err() != nil {
					return
				}
				quads := text.Quads(m.Range)
				if len(quads) == 0 {
					continue
				}
				hits[i] = append(hits[i], m.Range)
				matches = append(matches, pdfMatch{i, quads[0].Bounds(), m.Range})
			}
		}
		mygo.RunOnMain(func() {
			if ctx.Err() != nil {
				return
			}
			s.pendingSearch = false
			s.hits, s.matches = hits, matches
			if len(matches) > 0 {
				s.jumpMatch()
			}
			d.window.Invalidate()
		})
	}()
}

func (s *filePDFState) jumpMatch() {
	m := s.matches[s.current]
	left, right := m.bounds.X0*s.scale, m.bounds.X1*s.scale
	x := float64(s.scroll.X)
	if left < x || right-left >= s.viewportWidth {
		s.scroll.X = float32(max(0, left-8))
	} else if right > x+s.viewportWidth {
		s.scroll.X = float32(max(0, min(left, right+8-s.viewportWidth)))
	}
	s.list.RestoreScrollAnchor(m.page, max(0, m.bounds.Y0*s.scale-12))
}

func (d *desktop) loadPDFPage(s *filePDFState, i int, scale float64) {
	old := s.pages[i]
	if old != nil && old.scale == scale {
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	entry := &pdfPage{scale: scale, cancel: cancel}
	if old != nil {
		old.cancel()
		entry.bitmap, entry.text, entry.links = old.bitmap, old.text, old.links
		entry.body, entry.accessibleLinks = old.body, old.accessibleLinks
	}
	s.pages[i] = entry
	doc, slots := s.doc, s.workers
	go func() {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return
		}
		defer func() { <-slots }()
		img, links, err := doc.Render(ctx, i, scale)
		var text *cera.PageText
		if err == nil {
			text, _ = doc.Index.Page(ctx, i)
		}
		body, accessibleLinks := pdfAccessibility(text, links)
		mygo.RunOnMain(func() {
			if ctx.Err() != nil {
				return
			}
			entry.body, entry.accessibleLinks = body, accessibleLinks
			entry.failed = err != nil
			if err == nil {
				if entry.bitmap == nil {
					entry.bitmap = n.NewBitmap(img)
				} else {
					entry.bitmap.Update(img)
				}
				entry.text, entry.links = text, links
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) pdfPages(ctx *n.Context, s *filePDFState) {
	list := n.List(ctx, &s.list, len(s.doc.Pages)).Grow(1).FillWidth().MinHeight(0)
	bounds := list.Bounds()
	s.viewportWidth = float64(bounds.W)
	scale := s.layoutScale(bounds)
	first, last := s.list.Visible()
	if last < first {
		first, last = 0, 0
	}
	first = max(0, first-1)
	last = min(len(s.doc.Pages)-1, last+1)
	for i, page := range s.pages {
		if i < first || i > last {
			page.cancel()
			delete(s.pages, i)
		}
	}
	// Share a 32 MiB pixel budget among the visible pages and their neighbors.
	budget := float64(8<<20) / float64(last-first+1)
	for i := first; i <= last; i++ {
		size := s.doc.Pages[i]
		d.loadPDFPage(s, i, size.RasterScale(scale*2, budget))
	}
	held := false
	var over *cera.DocPos
	list.RowWidth(float32(s.doc.Max.Width * scale)).TrackScroll(&s.scroll).Rows(func(row n.ListRow) {
		i := row.Index
		size := s.doc.Pages[i]
		surface := n.Box(row.Context).Size(float32(size.Width*scale), float32(size.Height*scale)).Margin(0, 0, 4, 0).Shrink(0).Focusable()
		entry := s.pages[i]
		surface.Background(n.RGB(255, 255, 255))
		if entry == nil {
			return
		}
		if entry.failed {
			surface.Children(func() { n.Text(row.Context, d.tr.UserErrorsPreview()) })
			return
		}
		button, pressed := surface.PressedButton()
		clicked := surface.Clicked()
		var x, y float32
		var inside bool
		if pressed && button == 0 || s.dragging || clicked {
			x, y, inside = surface.PointerPosition()
		}
		if pressed && button == 0 {
			held = true
		}
		if inside && entry.text != nil {
			pos := cera.DocPos{Page: i, Pos: entry.text.PosAt(float64(x)/scale, float64(y)/scale)}
			over = &pos
			if pressed && button == 0 && !s.dragging {
				s.anchor = pos
				s.head = pos
				s.dragging = true
			}
		}
		if clicked && s.anchor == s.head {
			for _, link := range entry.links {
				if link.Target.External || link.Target.URI != "" || !link.Contains(float64(x)/scale, float64(y)/scale) {
					continue
				}
				s.followLink(ctx, &link.Target)
			}
		}
		surface.Role(n.RoleGroup).Children(func() {
			if entry.body != "" {
				n.Box(row.Context).Absolute().Fill().Role(n.RoleText).Label(entry.body)
			}
			for _, a := range entry.accessibleLinks {
				b := a.bounds
				// The page owns pointer selection and exact quad hit testing. The overlay
				// exposes the same destination to keyboard and accessibility activation.
				link := n.Box(row.Context.Key(fmt.Sprint(a.index))).Absolute().Left(float32(b.X0*scale)).Top(float32(b.Y0*scale)).Size(float32(b.Dx()*scale), float32(b.Dy()*scale)).Role(n.RoleLink).Label(a.label).Focusable().HitTest(func(float32, float32, n.Rect) bool { return false })
				if link.Shortcut(0, n.KeyEnter) || link.Clicked() {
					s.followLink(ctx, &entry.links[a.index].Target)
				}
			}
		})
		if entry.bitmap == nil {
			return
		}
		s.drawPage(surface, entry, i, scale)
	})
	if s.dragging && over != nil {
		s.head = *over
	}
	s.dragging = held
	if list.FocusWithin() && (ctx.Shortcut(n.Cmd, n.KeyC) || ctx.Shortcut(n.Ctrl, n.KeyC)) && s.anchor != s.head {
		index, life, a, b := s.doc.Index, s.ctx, s.anchor, s.head
		go func() {
			value, err := index.TextOf(life, a, b, cera.TextFormat{})
			mygo.RunOnMain(func() {
				if err == nil && life.Err() == nil && !s.hidden && a == s.anchor && b == s.head {
					mygo.Clipboard.WriteText(value)
				}
			})
		}()
	}
}

func (s *filePDFState) drawPage(surface n.Element, entry *pdfPage, i int, scale float64) {
	surface.Draw(func(p *n.Painter, r n.Rect) {
		p.Image(entry.bitmap, r, n.FillBox)
		if entry.text == nil {
			return
		}
		highlight := func(sel cera.TextRange, col n.Color) {
			for _, q := range entry.text.Quads(sel) {
				b := q.Bounds()
				p.Fill(n.Rect{X: r.X + float32(b.X0*scale), Y: r.Y + float32(b.Y0*scale), W: float32(b.Dx() * scale), H: float32(b.Dy() * scale)}, col, 0)
			}
		}
		for _, hit := range s.hits[i] {
			col := n.RGBA(255, 185, 0, .4)
			if len(s.matches) > 0 && s.matches[s.current].page == i && s.matches[s.current].span == hit {
				col = n.RGBA(255, 115, 0, .75)
			}
			highlight(hit, col)
		}
		a, b := s.anchor, s.head
		if a.Page > b.Page || a.Page == b.Page && a.Pos > b.Pos {
			a, b = b, a
		}
		if a != b && i >= a.Page && i <= b.Page {
			sel := entry.text.All()
			if i == a.Page {
				sel.Start = a.Pos
			}
			if i == b.Page {
				sel.End = b.Pos
			}
			highlight(sel, n.RGBA(60, 130, 255, .34))
		}
	})
}

func (s *filePDFState) followLink(ctx *n.Context, target *cera.LinkTarget) {
	if dest, ok := s.doc.Index.Document().Destination(target); ok {
		s.destination = &dest
		ctx.Invalidate()
	}
}

// Resolve the destination before building rows so zoom and both scroll offsets
// take effect in the same layout, including links across differently sized pages.
func (s *filePDFState) layoutScale(bounds n.Rect) float64 {
	dest := s.destination
	if bounds.W <= 1 || bounds.H <= 1 {
		return s.scale
	}
	width, height := float64(max(1, bounds.W-8)), float64(max(1, bounds.H-8))
	row, inset, anchored := s.list.ScrollAnchor()
	old := s.scale
	x, y := float64(s.scroll.X)/old, inset/old
	if dest != nil {
		s.fitPage = dest.Page
		size := s.doc.Pages[dest.Page]
		switch dest.Fit {
		case "XYZ":
			s.zoom = old
			if dest.Zoom > 0 {
				s.zoom = dest.Zoom
			}
		case "FitH", "FitBH":
			s.zoom = 0
			x = 0
		case "FitV", "FitBV":
			s.zoom = height / size.Height
			y = 0
		case "FitR":
			if dest.Rect.Dx() > 0 && dest.Rect.Dy() > 0 {
				s.zoom = min(width/dest.Rect.Dx(), height/dest.Rect.Dy())
				x, y = dest.Rect.X0, dest.Rect.Y0
			} else {
				s.zoom = -1
				x, y = 0, 0
			}
		default:
			s.zoom = -1
			x, y = 0, 0
		}
		if !math.IsNaN(dest.X) {
			x = dest.X
		}
		if !math.IsNaN(dest.Y) {
			y = dest.Y
		}
	}
	scale := s.zoom
	if scale <= 0 {
		size := s.doc.Pages[s.fitPage]
		scale = width / size.Width
		if s.zoom < 0 {
			scale = min(scale, height/size.Height)
		}
	}
	if dest != nil {
		s.scroll.X = float32(max(0, x*scale))
		s.list.RestoreScrollAnchor(dest.Page, max(0, y*scale))
		s.destination = nil
	} else if anchored && scale != old {
		s.list.RestoreScrollAnchor(row, y*scale)
	}
	s.scale = scale
	return scale
}

func pdfAccessibility(text *cera.PageText, links []cera.Link) (string, []pdfLink) {
	var body string
	if text != nil {
		body = text.String()
	}
	var targets []pdfLink
	for i, l := range links {
		if l.Target.External || l.Target.URI != "" || l.Target.Page < 0 || len(l.Quads) == 0 {
			continue
		}
		bounds := l.Quads[0].Bounds()
		var words []string
		for _, q := range l.Quads {
			b := q.Bounds()
			bounds = cera.Rect{X0: min(bounds.X0, b.X0), Y0: min(bounds.Y0, b.Y0), X1: max(bounds.X1, b.X1), Y1: max(bounds.Y1, b.Y1)}
			if text != nil {
				for _, r := range text.InRect(b) {
					words = append(words, text.TextOf(r, cera.TextFormat{}))
				}
			}
		}
		label := strings.TrimSpace(strings.Join(words, " "))
		if label == "" {
			label = l.Target.Named
		}
		if label == "" {
			label = fmt.Sprintf("→ %d", l.Target.Page+1)
		}
		targets = append(targets, pdfLink{i, bounds, label})
	}
	return body, targets
}
