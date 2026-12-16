package main

import (
	"context"
	"math"
	"strings"
	"time"

	render "github.com/JonZhang3/hearth/apps/desktop/internal/markdownrender"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/yuin/goldmark/v2/ast"
)

const (
	chatMarkdownMediaBudget  = 32 << 20
	chatMarkdownMediaEntries = 64
	chatMarkdownImageJobs    = 2
)

var chatMarkdownMathWorker = make(chan struct{}, 1)

type chatMarkdownMediaKey struct {
	source, worktree string
	pixels           int // zero for vector figures
	display          bool
	mermaid          bool
	theme            render.DiagramTheme
}

type chatMarkdownMediaEntry struct {
	owners        map[*chatMarkdownState]uint64
	used          uint64
	weight        int
	blockedWeight int
	cancel        context.CancelFunc
	done          bool
	image         n.ImageSource
	figure        *render.Figure
}

// Chat media is shared by mounted rows in one view. Only main-thread code
// touches the cache, so a completed job can never publish into a disposed view.
type chatMarkdownMedia struct {
	entries                map[chatMarkdownMediaKey]*chatMarkdownMediaEntry
	clock                  uint64
	bytes, images, figures int
	closed                 bool
	scale                  float64
	scaleAt                time.Time
}

func (m *chatMarkdownMedia) get(d *desktop, state *chatMarkdownState, key chatMarkdownMediaKey) *chatMarkdownMediaEntry {
	if m.closed {
		return nil
	}
	if m.entries == nil {
		m.entries = make(map[chatMarkdownMediaKey]*chatMarkdownMediaEntry)
	}
	entry := m.entries[key]
	if entry == nil {
		m.trim(chatMarkdownMediaEntries-1, chatMarkdownMediaBudget)
		if len(m.entries) >= chatMarkdownMediaEntries {
			return nil
		}
		entry = &chatMarkdownMediaEntry{owners: make(map[*chatMarkdownState]uint64)}
		m.entries[key] = entry
	}
	m.clock++
	entry.used = m.clock
	entry.owners[state] = state.mediaFrame
	if state.mediaKeys == nil {
		state.mediaKeys = make(map[chatMarkdownMediaKey]struct{})
	}
	state.mediaKeys[key] = struct{}{}
	if entry.blockedWeight > 0 && m.makeRoom(entry.blockedWeight) {
		entry.blockedWeight, entry.done = 0, false
	}
	if !entry.done && entry.cancel == nil {
		m.start(d)
	}
	return entry
}

func (m *chatMarkdownMedia) remove(key chatMarkdownMediaKey, entry *chatMarkdownMediaEntry) {
	if entry.cancel != nil {
		entry.cancel()
	}
	m.bytes -= entry.weight
	delete(m.entries, key)
}

func (m *chatMarkdownMedia) trim(limit, budget int) {
	for len(m.entries) > limit || m.bytes > budget {
		var key chatMarkdownMediaKey
		var oldest *chatMarkdownMediaEntry
		for k, entry := range m.entries {
			if len(entry.owners) == 0 && (oldest == nil || entry.used < oldest.used) {
				key, oldest = k, entry
			}
		}
		if oldest == nil {
			return
		}
		m.remove(key, oldest)
	}
}

func (m *chatMarkdownMedia) makeRoom(weight int) bool {
	if weight > chatMarkdownMediaBudget {
		return false
	}
	remaining := chatMarkdownMediaBudget - weight
	if m.bytes <= remaining {
		return true
	}
	reclaimable := 0
	for _, entry := range m.entries {
		if len(entry.owners) == 0 {
			reclaimable += entry.weight
		}
	}
	if m.bytes-reclaimable > remaining {
		return false
	}
	m.trim(chatMarkdownMediaEntries, remaining)
	return true
}

func (m *chatMarkdownMedia) publish(entry *chatMarkdownMediaEntry, image n.ImageSource, figure *render.Figure, weight int) {
	entry.done, entry.cancel = true, nil
	if !m.makeRoom(weight) {
		entry.blockedWeight = weight
		return
	}
	entry.image, entry.figure, entry.weight, entry.blockedWeight = image, figure, weight, 0
	m.bytes += weight
}

func (m *chatMarkdownMedia) dropInterest(state *chatMarkdownState, all bool) {
	for key := range state.mediaKeys {
		entry := m.entries[key]
		if entry == nil {
			delete(state.mediaKeys, key)
			continue
		}
		if frame, ok := entry.owners[state]; !ok || all || frame != state.mediaFrame {
			delete(state.mediaKeys, key)
			delete(entry.owners, state)
			// Keep the fallback while any occurrence is visible. Once all
			// leave, a subsequent visit can retry a failed image.
			if len(entry.owners) == 0 && (!entry.done || entry.blockedWeight > 0 || (key.pixels != 0 && entry.image == nil)) {
				m.remove(key, entry)
			}
		}
	}

	m.trim(chatMarkdownMediaEntries, chatMarkdownMediaBudget)
}

func (m *chatMarkdownMedia) release(state *chatMarkdownState) { m.dropInterest(state, true) }

func (m *chatMarkdownMedia) clear() {
	m.closed = true
	for key, entry := range m.entries {
		m.remove(key, entry)
	}
	m.entries = nil
}

func (m *chatMarkdownMedia) start(d *desktop) {
	for {
		var chosen chatMarkdownMediaKey
		var entry *chatMarkdownMediaEntry
		for key, candidate := range m.entries {
			if candidate.done || candidate.cancel != nil || len(candidate.owners) == 0 ||
				(key.pixels != 0 && m.images >= chatMarkdownImageJobs) || (key.pixels == 0 && m.figures != 0) {
				continue
			}
			if entry == nil || candidate.used > entry.used {
				chosen, entry = key, candidate
			}
		}
		if entry == nil {
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		entry.cancel = cancel
		if chosen.pixels != 0 {
			m.images++
		} else {
			m.figures++
		}
		go func(key chatMarkdownMediaKey, entry *chatMarkdownMediaEntry) {
			defer cancel()
			var image n.ImageSource
			var figure *render.Figure
			if key.pixels != 0 {
				image, _ = d.loadChatMarkdownImage(ctx, key.worktree, key.source, key.pixels)
			} else if key.mermaid {
				figure, _ = render.RenderDiagram(ctx, key.source, key.theme)
			} else {
				select {
				case chatMarkdownMathWorker <- struct{}{}:
					if ctx.Err() == nil {
						figure, _ = render.RenderMathContext(ctx, key.source, key.display)
					}
					<-chatMarkdownMathWorker
				case <-ctx.Done():
				}
			}
			size := 0
			if image != nil {
				w, h := n.ImageSize(image)
				size = int(w*h) * 8 // Include the eventual GPU texture and the decoded bitmap.
			} else if figure != nil {
				size = max(4096, len(key.source)*16)
			}
			mygo.RunOnMain(func() {
				if key.pixels != 0 {
					m.images--
				} else {
					m.figures--
				}
				if m.closed {
					return
				}
				if m.entries[key] == entry {
					m.publish(entry, image, figure, size)
					if d.window != nil {
						d.window.Invalidate()
					}
				}
				m.start(d)
			})
		}(chosen, entry)
	}
}

func (m *chatMarkdownMedia) imagePixels(d *desktop, now time.Time, width float32) int {
	if m.scale == 0 || now.Sub(m.scaleAt) > 2*time.Second {
		m.scale, m.scaleAt = 2, now
		if d.window != nil {
			m.scale = max(1, mygo.Screen.DisplayMatching(d.window.Bounds()).ScaleFactor)
		}
	}
	// Stable size buckets avoid reloading an image while dragging the sidebar.
	return min(2048, max(128, int(math.Ceil(float64(width)*m.scale/128))*128))
}

func (d *desktop) chatMarkdownFormula(ctx *n.Context, state *chatMarkdownState, source, raw string, display, complete bool) {
	t := d.theme
	fallback := func() { n.Text(ctx, raw) }
	if state.media == nil || state.streaming && !complete || len(source) > 64<<10 || strings.TrimSpace(source) == "" {
		fallback()
		return
	}
	var anchor n.Element
	if display {
		anchor = n.Column(ctx).FillWidth()
	} else {
		anchor = n.Text(ctx, "")
	}
	visible := anchor.InView() && !ctx.WindowHidden()
	anchor.Children(func() {
		key := chatMarkdownMediaKey{source: source, display: display}
		entry := state.media.entries[key]
		if visible {
			entry = state.media.get(d, state, key)
		}

		if entry == nil || entry.figure == nil {
			fallback()
			return
		}
		figure := entry.figure
		size := t.UIFontSize
		color := chatTextColor(t, state.bubble)
		width, height := figure.Width*size, figure.Height*size
		if width <= 0 || height <= 0 || math.IsNaN(float64(width+height)) || math.IsInf(float64(width+height), 0) {
			fallback()
			return
		}
		marker := state.formulaMarker(raw)
		if marker == "" {
			fallback()
			return
		}
		draw := func() {
			n.RichText(ctx, n.Span{Text: marker, ObjectWidth: width, ObjectHeight: figure.Ascent * size, ObjectDescent: figure.Depth * size}).
				Role(n.RoleImage).Label(source).DrawObjects(func(p *n.Painter, _ int, r n.Rect) { figure.Draw(p, r, color) })
		}
		if display {
			n.ScrollHorizontal(ctx).Width(width).MaxWidthPercent(100).AlignSelf(n.Center).Children(draw)
		} else {
			draw()
		}
	})
}

func (d *desktop) chatMarkdownImage(ctx *n.Context, state *chatMarkdownState, part chatMarkdownPart, node *ast.Image, block bool) {
	alt := markdownPlain(part, node)
	if alt == "" {
		alt = part.doc.ImageSource(node)
	}
	d.chatMarkdownImageURL(ctx, state, node.Destination.Value(part.doc.Bytes), alt, block)
}
func (d *desktop) chatMarkdownImageURL(ctx *n.Context, state *chatMarkdownState, href, alt string, block bool) {
	fallback := func() { n.Text(ctx, alt).TextColor(d.theme.Tokens.Color("muted-foreground")) }
	if state.media == nil || href == "" || len(href) > 8192 {
		fallback()
		return
	}
	var anchor n.Element
	if block {
		anchor = n.Column(ctx).FillWidth()
	} else {
		anchor = n.Text(ctx, "")
	}
	visible := anchor.InView() && !ctx.WindowHidden()
	anchor.Children(func() {
		available := d.theme.UIFontSize * 8
		maxHeight := d.theme.UIFontSize * 3
		if block {
			available = state.width
			maxHeight = d.theme.UIFontSize * 28
			if available <= 0 {
				available = d.theme.UIFontSize * 40
			}
		}
		pixels := state.media.imagePixels(d, ctx.Now(), max(available, maxHeight))
		key := chatMarkdownMediaKey{source: href, worktree: state.worktree, pixels: pixels}
		entry := state.media.entries[key]
		if visible {
			entry = state.media.get(d, state, key)
		}

		if entry == nil || entry.image == nil {
			fallback()
			return
		}
		img := entry.image
		width, height := n.ImageSize(img)
		if width <= 0 || height <= 0 {
			fallback()
			return
		}
		scale := min(1, available/width, maxHeight/height)
		width, height = width*scale, height*scale
		if block {
			n.Image(ctx, img).Size(width, height).Role(n.RoleImage).Label(alt)
		} else {
			n.RichText(ctx, n.Span{Text: "\uFFFC", ObjectWidth: width, ObjectHeight: height}).
				Role(n.RoleImage).Label(alt).DrawObjects(func(p *n.Painter, _ int, r n.Rect) { p.Image(img, r, n.FillBox) })
		}
	})
}
