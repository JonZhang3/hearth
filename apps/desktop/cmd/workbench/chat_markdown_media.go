package main

import (
	"context"
	"math"
	"net/url"
	"path"
	"path/filepath"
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
	local            bool // source is a path on this computer, outside the Worktree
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
	// sizes outlives the decoded images, so a released image keeps its room.
	sizes map[chatMarkdownMediaKey]chatMarkdownImageSize
	// nearby owns the images loading ahead of the reader.
	nearby chatMarkdownState
}

// chatMarkdownImageSize is how large an image was when last decoded. A zero
// width marks an image that could not be shown.
type chatMarkdownImageSize struct {
	width, height float32
	pixels        int
}

const chatMarkdownImageSizeLimit = 1024

func (view *chatView) chatMedia() *chatMarkdownMedia {
	if view.markdownMedia == nil {
		if view.markdownImageSizes == nil {
			view.markdownImageSizes = make(map[chatMarkdownMediaKey]chatMarkdownImageSize)
		}
		view.markdownMedia = &chatMarkdownMedia{sizes: view.markdownImageSizes}
	}
	return view.markdownMedia
}

// size returns what is known of key's image from an earlier decode.
func (m *chatMarkdownMedia) size(key chatMarkdownMediaKey) (chatMarkdownImageSize, bool) {
	key.pixels = 0
	size, ok := m.sizes[key]
	return size, ok
}

func (m *chatMarkdownMedia) rememberSize(key chatMarkdownMediaKey, image n.ImageSource) {
	size := chatMarkdownImageSize{pixels: key.pixels}
	if image != nil {
		size.width, size.height = n.ImageSize(image)
	}
	if size.width <= 0 || size.height <= 0 {
		if _, shown, _ := m.decoded(key); shown != nil {
			return
		}
		// Forget the room too, so the alternative text shows instead.
		size = chatMarkdownImageSize{}
	}
	key.pixels = 0
	saved, ok := m.sizes[key]
	if ok && size.width > 0 && size.pixels < saved.pixels {
		return
	}
	if !ok && len(m.sizes) >= chatMarkdownImageSizeLimit {
		for other := range m.sizes {
			delete(m.sizes, other)
			break
		}
	}
	if m.sizes == nil {
		m.sizes = make(map[chatMarkdownMediaKey]chatMarkdownImageSize)
	}
	m.sizes[key] = size
}

// onlyNearby reports an image that no row shows yet.
func (m *chatMarkdownMedia) onlyNearby(entry *chatMarkdownMediaEntry) bool {
	_, nearby := entry.owners[&m.nearby]
	return nearby && len(entry.owners) == 1
}

// loadsAhead reports whether an image still needs loading before it scrolls
// into view. Once decoded the image has no owner, so the images on screen can
// take its memory.
func (m *chatMarkdownMedia) loadsAhead(key chatMarkdownMediaKey) bool {
	if _, entry, _ := m.decoded(key); entry != nil {
		return false
	}
	// With its room known, an image loads ahead only into free memory. Images
	// taking turns in a full cache would load without end.
	size, ok := m.size(key)
	return !ok || size.width > 0 && m.bytes+key.pixels*key.pixels*8 <= chatMarkdownMediaBudget
}

func (m *chatMarkdownMedia) get(d *desktop, state *chatMarkdownState, key chatMarkdownMediaKey) *chatMarkdownMediaEntry {
	entry := m.want(state, key)
	if entry != nil && !entry.done && entry.cancel == nil {
		m.start(d)
	}
	return entry
}

// want registers state's interest in key without starting its work.
func (m *chatMarkdownMedia) want(state *chatMarkdownState, key chatMarkdownMediaKey) *chatMarkdownMediaEntry {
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
	if entry.blockedWeight > 0 && m.makeRoomFor(key, entry.blockedWeight) {
		entry.blockedWeight, entry.done = 0, false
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

// sameImage reports whether two keys decode one image at different sizes.
func (key chatMarkdownMediaKey) sameImage(other chatMarkdownMediaKey) bool {
	other.pixels = key.pixels
	return key.pixels != 0 && key == other
}

// decoded returns the largest decode at hand of key's image, so a new width
// never replaces an image on screen with its alternative text. sharp is false
// when a decode at key's own size would show more detail.
func (m *chatMarkdownMedia) decoded(key chatMarkdownMediaKey) (found chatMarkdownMediaKey, entry *chatMarkdownMediaEntry, sharp bool) {
	for other, candidate := range m.entries {
		if other.pixels != 0 && candidate.image != nil && other.sameImage(key) && (entry == nil || other.pixels > found.pixels) {
			found, entry = other, candidate
		}
	}
	if entry == nil {
		return key, nil, false
	}
	width, height := n.ImageSize(entry.image)
	// A decode that its limit did not reduce already has every pixel.
	return found, entry, found.pixels >= key.pixels || int(max(width, height)) < found.pixels
}

// makeRoomFor also counts the smaller decodes that key's image replaces.
func (m *chatMarkdownMedia) makeRoomFor(key chatMarkdownMediaKey, weight int) bool {
	for other, entry := range m.entries {
		if other != key && other.sameImage(key) && other.pixels < key.pixels && len(entry.owners) > 0 {
			weight -= entry.weight
		}
	}
	return m.makeRoom(max(0, weight))
}

func (m *chatMarkdownMedia) publish(key chatMarkdownMediaKey, entry *chatMarkdownMediaEntry, image n.ImageSource, figure *render.Figure, weight int) {
	entry.done, entry.cancel = true, nil
	if !m.makeRoomFor(key, weight) {
		entry.blockedWeight = weight
		return
	}
	if image != nil {
		for other, smaller := range m.entries {
			if other.sameImage(key) && other.pixels < key.pixels {
				m.remove(other, smaller)
			}
		}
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
		var ahead bool
		for key, candidate := range m.entries {
			if candidate.done || candidate.cancel != nil || len(candidate.owners) == 0 ||
				(key.pixels != 0 && m.images >= chatMarkdownImageJobs) || (key.pixels == 0 && m.figures != 0) {
				continue
			}
			// Images ahead of the reader leave a worker to those on screen.
			nearby := m.onlyNearby(candidate)
			if nearby && m.images >= chatMarkdownImageJobs-1 {
				continue
			}
			if entry == nil || ahead && !nearby || ahead == nearby && candidate.used > entry.used {
				chosen, entry, ahead = key, candidate, nearby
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
				image, _ = d.loadChatMarkdownImage(ctx, key.worktree, key.source, key.local, key.pixels)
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
					if key.pixels != 0 {
						m.rememberSize(key, image)
					}
					m.publish(key, entry, image, figure, size)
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
	return min(2048, max(128, int(math.Ceil(float64(width)*m.scale*float64(d.interfaceZoom())/128))*128))
}

// chatMarkdownImageRoom is the largest an image on its own line shows.
func chatMarkdownImageRoom(font, width float32) (available, maxHeight float32) {
	available = font * 28
	if width > 0 {
		available = min(available, width)
	}
	return available, font * 14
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

func (d *desktop) chatMarkdownImage(ctx *n.Context, state *chatMarkdownState, part chatMarkdownPart, node *ast.Image, block, linked bool) {
	alt := markdownPlain(part, node)
	if alt == "" {
		alt = part.doc.ImageSource(node)
	}
	d.chatMarkdownImageURL(ctx, state, node.Destination.Value(part.doc.Bytes), alt, block, linked)
}

// chatMarkdownImageURL shows an image that opens in the preview, unless a link
// around it already has the click.
func (d *desktop) chatMarkdownImageURL(ctx *n.Context, state *chatMarkdownState, href, alt string, block, linked bool) {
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
			available, maxHeight = chatMarkdownImageRoom(d.theme.UIFontSize, state.width)
		}
		pixels := state.media.imagePixels(d, ctx.Now(), max(available, maxHeight))
		source, local := chatMarkdownImageTarget(href, state)
		key := chatMarkdownMediaKey{source: source, worktree: state.worktree, pixels: pixels, local: local}
		shown, entry, sharp := state.media.decoded(key)
		if visible {
			if entry != nil {
				state.media.get(d, state, shown)
			}
			if !sharp {
				state.media.get(d, state, key)
			}
		}
		if entry == nil || entry.image == nil {
			// Hold the image's room, so nothing around it moves as it arrives.
			size, known := state.media.size(key)
			switch {
			case known && size.width <= 0 || !known && !block:
				fallback()
			case !known:
				// Most images are wide enough to fill this height.
				d.chatMarkdownImagePlaceholder(ctx, alt, available, min(maxHeight, available*9/16))
			default:
				scale := min(1, available/size.width, maxHeight/size.height)
				width, height := size.width*scale, size.height*scale
				if block {
					d.chatMarkdownImagePlaceholder(ctx, alt, width, height)
				} else {
					n.RichText(ctx, n.Span{Text: "\uFFFC", ObjectWidth: width, ObjectHeight: height}).Role(n.RoleImage).Label(alt)
				}
			}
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
		preview, away := state.preview, false
		if linked {
			preview = nil
		}
		if preview != nil {
			button := anchor
			if block {
				button = d.theme.ButtonBase(ctx, false).Size(width, height)
				button.Children(func() { n.Image(ctx, img).Fill().AccessHidden(true) })
			} else {
				button.Focusable().Cursor(d.theme.ActionCursor(false))
			}
			place := n.Local(button, "preview", func() int { return 0 })
			if away = preview.Source(ctx, place, button, img, n.Contain, 0); away && block {
				button.Opacity(0)
			}
			picture := func() pictureSource { return d.chatMarkdownPicture(state, source, local) }
			d.localPictureMenu(ctx, button, picture)
			if button.Role(n.RoleButton).Label(alt).Clicked() {
				d.openImageLightbox(preview, d.pictureLightboxItem(place, alt, img, picture()), false)
			}
			if block {
				return
			}
		}
		if block {
			n.Image(ctx, img).Size(width, height).Role(n.RoleImage).Label(alt)
		} else {
			n.RichText(ctx, n.Span{Text: "\uFFFC", ObjectWidth: width, ObjectHeight: height}).
				Role(n.RoleImage).Label(alt).DrawObjects(func(p *n.Painter, _ int, r n.Rect) {
				if !away {
					p.Image(img, r, n.FillBox)
				}
			})
		}
	})
}

func (d *desktop) chatMarkdownImagePlaceholder(ctx *n.Context, alt string, width, height float32) {
	t := d.theme
	n.Box(ctx).Size(width, height).Center().Clip().Background(t.Tokens.Color("well")).Role(n.RoleImage).Label(alt).Children(func() {
		if height >= t.UIFontSize*2 {
			n.Text(ctx, alt).MaxWidthPercent(100).SingleLine().PaddingX(8).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground")).AccessHidden(true)
		}
	})
}

// chatMarkdownPicture is the image that chatMarkdownImageTarget resolved.
func (d *desktop) chatMarkdownPicture(state *chatMarkdownState, source string, local bool) pictureSource {
	worktree := state.worktree
	picture := pictureSource{name: chatMarkdownImageName(source), chat: state.chat, load: func() ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return d.readChatMarkdownImage(ctx, worktree, source, local)
	}}
	if local {
		picture.locate = func() (pictureFile, error) { return pictureFile{path: source}, nil }
	} else if target, err := url.Parse(source); err == nil && target.Scheme == "" {
		if relative, err := chatMarkdownWorktreeImagePath(worktree, target); err == nil {
			picture.locate = d.worktreePicture(worktree, relative)
		}
	}
	return picture
}

// chatMarkdownImageName is the file name a saved image starts from.
func chatMarkdownImageName(source string) string {
	name := source
	if target, err := url.Parse(source); err == nil && (target.Path != "" || target.Host != "") {
		name = target.Path
	}
	if name = path.Base(filepath.ToSlash(name)); name == "." || name == "/" {
		return "image.png"
	}
	return name
}
