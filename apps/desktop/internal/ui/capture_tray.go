package ui

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	"github.com/egoist/mygo/transfer"
	n "github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"
)

type CaptureKind uint8

const (
	CaptureImage CaptureKind = iota
	CaptureVideo
)

// CaptureItem is a file a capture just saved, kept at hand in the corner of
// its window until the user closes it.
type CaptureItem struct {
	ID   string
	Kind CaptureKind
	// Path is empty while the capture is still being saved: the item shows
	// at once, and offers its file when Resolve gives it.
	Path     string
	Preview  *n.Bitmap
	Duration time.Duration
	// Origin is what was captured, in window DIPs. The item flies from it.
	Origin n.Rect
}

// captureTrayLimit bounds the tray, not the files: the oldest capture
// leaves the tray, and stays on disk, as a new one arrives.
const captureTrayLimit = 12

const (
	captureTrayMargin  float32 = 16
	captureTrayPadding float32 = 12
	captureCardWidth   float32 = 112
	captureCardHeight  float32 = 150
	captureCardGap     float32 = 8
	// captureDockPeek is how much of a docked tray's tab shows.
	captureDockPeek float32 = 20
)

// captureTrayIdle is how long the tray waits untouched before it docks at
// the window's edge, out of the content's way.
const captureTrayIdle = 8 * time.Second

// captureClearStagger staggers the cards of a tray cleared at once.
const captureClearStagger = 30 * time.Millisecond

type captureEntry struct {
	CaptureItem
	leaving time.Time
	// delay staggers the cards of a cleared tray as they leave.
	delay time.Duration
	// exitX is where a leaving card goes, fixed as it starts to leave.
	exitX   float32
	exiting bool
	placed  bool
	// flight is a new card's way from what was captured into the tray.
	flight   bool
	x, y, r  float32
	w, h     float32
	menu     ContextMenuState
	captured []CaptureItem
}

type captureFlash struct {
	id     uint64
	rect   n.Rect
	radius float32
	at     time.Time
}

// CaptureTrayState holds a window's recent captures. It lives with the
// window and is changed on the main thread.
type CaptureTrayState struct {
	entries  []*captureEntry // oldest first
	flashes  []captureFlash
	expanded bool
	menu     ContextMenuState
	captured []CaptureItem
	sequence uint64
	// touched is when the tray was last used; docked, whether it has since
	// gone to the window's edge.
	touched time.Time
	docked  bool
}

// wake brings a docked tray back and restarts its idle time.
func (s *CaptureTrayState) wake() {
	s.touched, s.docked = time.Now(), false
}

// Flash lights rect, in window DIPs, as a camera's flash does.
func (s *CaptureTrayState) Flash(rect n.Rect, radius float32) {
	if rect.W > 0 && rect.H > 0 {
		s.sequence++
		s.flashes = append(s.flashes, captureFlash{id: s.sequence, rect: rect, radius: radius})
	}
}

// Add puts a capture on top of the tray.
func (s *CaptureTrayState) Add(item CaptureItem) string {
	if item.ID == "" {
		s.sequence++
		item.ID = "capture-" + strconv.FormatUint(s.sequence, 10)
	}
	s.entries = append(s.entries, &captureEntry{CaptureItem: item})
	s.wake()
	live := s.live()
	for _, entry := range live[:max(0, len(live)-captureTrayLimit)] {
		entry.leaving = time.Now()
	}
	return item.ID
}

// Resolve gives a pending capture its saved file and, when not nil, the
// preview of that file.
func (s *CaptureTrayState) Resolve(id, path string, preview *n.Bitmap) {
	for _, entry := range s.entries {
		if entry.ID == id {
			entry.Path = path
			if preview != nil {
				entry.Preview = preview
			}
		}
	}
}

// Remove takes captures out of the tray. Their files stay.
func (s *CaptureTrayState) Remove(ids ...string) {
	for _, entry := range s.entries {
		if entry.leaving.IsZero() && slices.Contains(ids, entry.ID) {
			entry.leaving = time.Now()
		}
	}
	if len(s.live()) < 2 {
		s.expanded = false
	}
	s.wake()
}

// Clear takes every capture out of the tray together.
func (s *CaptureTrayState) Clear() {
	live := s.live()
	for i, entry := range live {
		// The top card leaves first.
		entry.leaving, entry.delay = time.Now(), time.Duration(len(live)-1-i)*captureClearStagger
	}
	s.expanded = false
}

// Items lists the captures in the tray, newest first.
func (s *CaptureTrayState) Items() []CaptureItem {
	live := s.live()
	items := make([]CaptureItem, len(live))
	for i, entry := range live {
		items[len(live)-1-i] = entry.CaptureItem
	}
	return items
}

func (s *CaptureTrayState) live() []*captureEntry {
	live := make([]*captureEntry, 0, len(s.entries))
	for _, entry := range s.entries {
		if entry.leaving.IsZero() {
			live = append(live, entry)
		}
	}
	return live
}

type CaptureTrayOptions struct {
	Label, CloseLabel string
	// BottomInset is the height along the window's bottom edge the tray
	// stays above, such as a status area's.
	BottomInset float32
	// ItemLabel names one capture for assistive technology.
	ItemLabel func(CaptureItem) string
	// Actions lists the commands of the menu opened on items, newest first.
	Actions func(items []CaptureItem) []ContextMenuAction
	// OnAction runs the command chosen for items.
	OnAction func(id string, items []CaptureItem)
	// Open shows one capture.
	Open func(CaptureItem)
	// Away reports whether the capture card shows is in Open's preview now,
	// which leaves the card's place empty. It is asked in every frame.
	Away func(item CaptureItem, card n.Element) bool
	// Hold keeps the tray as it is, expanded or not and undocked, while
	// something it opened, such as Open's preview, takes the input.
	Hold bool
}

// CaptureTray stacks the window's recent captures in its bottom right
// corner. A click on the stack spreads them upward; each drags its file,
// and the stack drags them all.
func (t *Theme) CaptureTray(ctx *n.Context, s *CaptureTrayState, o CaptureTrayOptions) {
	now := ctx.Now()
	reduce := ctx.Preferences().ReduceMotion
	flashFor := t.Tokens.Duration("motion-slow")
	s.flashes = slices.DeleteFunc(s.flashes, func(f captureFlash) bool { return reduce || !f.at.IsZero() && now.Sub(f.at) >= flashFor })
	exit := t.Tokens.Duration("motion-emphasis")
	s.entries = slices.DeleteFunc(s.entries, func(e *captureEntry) bool {
		return !e.leaving.IsZero() && (reduce || !e.placed || now.Sub(e.leaving) >= exit+e.delay)
	})
	live := s.live()
	if len(live) < 2 {
		s.expanded = false
	}
	if len(s.entries) == 0 && len(s.flashes) == 0 {
		return
	}
	if o.ItemLabel == nil {
		o.ItemLabel = func(item CaptureItem) string {
			if item.Path == "" {
				// A capture still being saved has no file name yet.
				return o.Label
			}
			return filepath.Base(item.Path)
		}
	}
	width, height := ctx.Size()
	// The tray lays out in the window above the bottom inset, with a gap
	// over it as the content keeps from the window's edges.
	height -= max(0, o.BottomInset+8-captureTrayMargin)
	n.Overlay(ctx, func() {
		for i := range s.flashes {
			t.captureFlash(ctx, &s.flashes[i], flashFor)
		}
		if len(s.entries) == 0 {
			return
		}
		t.captureStack(ctx, s, o, live, width, height, now)
	})
}

func (t *Theme) captureFlash(ctx *n.Context, f *captureFlash, duration time.Duration) {
	if f.at.IsZero() {
		f.at = ctx.Now()
	}
	at, radius := f.at, f.radius
	ctx.After(duration - ctx.Now().Sub(at))
	color := t.Tokens.Color("capture-flash")
	n.Box(ctx.Key("capture-flash-"+strconv.FormatUint(f.id, 10))).Absolute().Left(f.rect.X).Top(f.rect.Y).Size(f.rect.W, f.rect.H).PassThrough().AccessHidden(true).
		Draw(func(p *n.Painter, rect n.Rect) {
			progress := float32(time.Since(at)) / float32(duration)
			if progress >= 1 {
				return
			}
			// Light at once, then fade as a flash's afterglow does.
			fade := (1 - progress) * (1 - progress)
			p.Fill(rect, color.Alpha(float32(color.A)/255*.9*fade), radius)
			p.AnimationFrameRate(60)
		})
}

// captureCardSize fits a preview into the card's box.
func captureCardSize(item CaptureItem) (float32, float32) {
	if item.Preview == nil {
		return captureCardWidth, captureCardWidth * .75
	}
	w, h := item.Preview.Size()
	if w <= 0 || h <= 0 {
		return captureCardWidth, captureCardWidth * .75
	}
	scale := min(captureCardWidth/float32(w), captureCardHeight/float32(h))
	return float32(w) * scale, float32(h) * scale
}

type capturePose struct {
	x, y, rotation, opacity float32
	w, h                    float32
	z                       int
}

// captureLayers lean the cards under the top one, as prints on a pile do.
var captureLayers = [...]struct{ x, y, rotation float32 }{{0, 0, 0}, {-4, -5, -5}, {3, -8, 6}}

func (t *Theme) captureStack(ctx *n.Context, s *CaptureTrayState, o CaptureTrayOptions, live []*captureEntry, width, height float32, now time.Time) {
	pad := captureTrayPadding
	poses := map[*captureEntry]capturePose{}
	var frontW, frontH, stackW, stackH float32
	if len(live) > 0 {
		frontW, frontH = captureCardSize(live[len(live)-1].CaptureItem)
	}
	if s.expanded {
		total := float32(0)
		for _, entry := range live {
			_, h := captureCardSize(entry.CaptureItem)
			total += h
		}
		total += captureCardGap * float32(len(live)-1)
		scale := min(1, max(.3, (height-2*captureTrayMargin-2*pad-8)/total))
		offset := float32(0)
		for k := range live {
			entry := live[len(live)-1-k]
			w, h := captureCardSize(entry.CaptureItem)
			w, h = w*scale, h*scale
			poses[entry] = capturePose{y: -offset, opacity: 1, w: w, h: h, z: 100 - k}
			offset += h + captureCardGap*scale
			stackW = max(stackW, w)
		}
		stackH = offset - captureCardGap*scale
	} else {
		for k := range live {
			entry := live[len(live)-1-k]
			w, h := captureCardSize(entry.CaptureItem)
			layer := captureLayers[min(k, len(captureLayers)-1)]
			pose := capturePose{x: layer.x - (frontW-w)/2, y: layer.y - (frontH-h)/2, rotation: layer.rotation, opacity: 1, w: w, h: h, z: 100 - k}
			if k >= len(captureLayers) {
				pose.opacity = 0
			}
			poses[entry] = pose
		}
		stackW, stackH = frontW, frontH+10
	}
	stackW, stackH = max(stackW, captureCardWidth*.5), max(stackH, 1)
	container := n.Box(ctx.Key(s)).Absolute().Left(width-captureTrayMargin-stackW-2*pad).Top(height-captureTrayMargin-stackH-2*pad).
		Size(stackW+2*pad, stackH+2*pad).PassThrough().Role(n.RoleRegion).Label(o.Label)
	t.observeTransientInput(container)
	fly := t.Tokens.Animation("motion-flight", "easing-device")
	move := t.Tokens.Animation("motion-base", "easing-emphasized")
	dock := t.Tokens.Animation("motion-emphasis", "easing-standard")
	leave := t.Tokens.Animation("motion-emphasis", "easing-exit")
	// offscreen moves a card of width w from the tray past the window's edge.
	offscreen := func(w float32) float32 { return captureTrayMargin + pad + w + 24 }
	fade := n.Animation{Duration: t.Tokens.Duration("motion-base"), Ease: t.Tokens.Easing("easing-exit"), NonMotion: true}
	var hovered, busy bool
	container.Children(func() {
		for _, entry := range s.entries {
			pose, alive := poses[entry]
			k := slices.Index(live, entry)
			if k >= 0 {
				k = len(live) - 1 - k
			}
			way := move
			switch {
			case !alive:
				// Every card leaves past the window's right edge, the nearest.
				if !entry.exiting {
					entry.exiting, entry.exitX = true, entry.x+offscreen(entry.w)
				}
				pose = capturePose{x: entry.exitX, y: entry.y, rotation: entry.r, opacity: 1, w: entry.w, h: entry.h, z: 0}
				way = leave
				way.Delay = entry.delay
				ctx.After(leave.Duration + entry.delay - now.Sub(entry.leaving))
			case s.docked:
				pose.x += offscreen(pose.w)
				way = dock
			}
			entry.w, entry.h = pose.w, pose.h
			interactive := alive && !s.docked && (s.expanded || k == 0)
			card := n.Box(ctx.Key(entry.ID)).Absolute().Right(pad).Bottom(pad).Size(pose.w, pose.h).
				Radius(RadiusLG).Background(t.Tokens.Color("muted")).Border(1, t.Tokens.Color("edge-strong")).Clip().
				TransformOrigin(.5, .5).ZIndex(pose.z).IgnoreInput(!interactive).AccessHidden(!interactive)
			t.Tokens.Elevate(card, "floating")
			if !entry.placed {
				entry.placed = true
				t.captureArrival(card, entry, pose, width, height)
			}
			if entry.flight {
				way = fly
			}
			x, y := card.AnimateTo("x", pose.x, way), card.AnimateTo("y", pose.y, way)
			entry.flight = entry.flight && (abs32(x-pose.x) > .5 || abs32(y-pose.y) > .5)
			entry.x, entry.y = x, y
			scale := card.AnimateTo("scale", 1, fly)
			// Translate last: MyGo applies transforms in call order about the
			// card's center, and a move scaled with the card would start far
			// from what was captured.
			entry.r = card.AnimateTo("rotation", pose.rotation, move)
			card.Scale(scale, scale).Rotate(entry.r).Translate(x, y).
				Opacity(card.AnimateTo("opacity", pose.opacity, fade))
			if !ctx.Preferences().ReduceMotion {
				card.Transition(n.ElementTransition{Size: true, Duration: move.Duration, Ease: move.Ease})
			}
			card.Children(func() {
				if entry.Preview != nil {
					n.Image(ctx, entry.Preview).Size(pose.w, pose.h).AccessHidden(true)
				}
				if entry.Kind == CaptureVideo {
					t.captureVideoMarks(ctx, entry.CaptureItem)
				}
				if !s.expanded && k == 0 && len(live) > 1 {
					n.Box(ctx).Absolute().Top(6).Left(6).Height(18).MinWidth(18).PaddingX(5).Center().Radius(9).
						Background(t.Tokens.Color("popover")).Border(1, t.Tokens.Color("edge-strong")).AccessHidden(true).Children(func() {
						n.Text(ctx, strconv.Itoa(len(live))).FontSize(t.CaptionFontSize()).FontFeatures("tnum").TextColor(t.Tokens.Color("foreground"))
					})
				}
			})
			if !interactive {
				continue
			}
			card.Role(n.RoleButton).Focusable()
			if o.Away != nil && o.Away(entry.CaptureItem, card) {
				card.Opacity(0)
			}
			hovered = hovered || card.Hovered() || card.FocusVisible()
			if card.Dragging() {
				card.Opacity(.5)
				hovered = true
			}
			busy = busy || entry.menu.Open
			if s.expanded {
				card.Label(o.ItemLabel(entry.CaptureItem))
				if entry.Path != "" {
					card.DragDataFrom(func() transfer.Data { return captureFiles(entry.Path) })
					DragCursor(card)
				}
				if o.Actions != nil {
					id := t.SecondaryContextMenuDynamic(ctx, &entry.menu, card, func(opening bool) []ContextMenuAction {
						if opening || entry.captured == nil {
							entry.captured = []CaptureItem{entry.CaptureItem}
						}
						return o.Actions(entry.captured)
					})
					if id != "" && o.OnAction != nil {
						o.OnAction(id, entry.captured)
					}
				}
				if card.Clicked() && o.Open != nil && entry.Path != "" {
					o.Open(entry.CaptureItem)
				}
				continue
			}
			label := o.ItemLabel(entry.CaptureItem)
			if len(live) > 1 {
				label = fmt.Sprintf("%s (%d)", o.Label, len(live))
			}
			card.Label(label).DragDataFrom(func() transfer.Data {
				paths := []string{}
				for _, item := range s.Items() {
					if item.Path != "" {
						paths = append(paths, item.Path)
					}
				}
				return captureFiles(paths...)
			})
			DragCursor(card)
			if o.Actions != nil {
				id := t.SecondaryContextMenuDynamic(ctx, &s.menu, card, func(opening bool) []ContextMenuAction {
					if opening || s.captured == nil {
						s.captured = s.Items()
					}
					return o.Actions(s.captured)
				})
				if id != "" && o.OnAction != nil {
					o.OnAction(id, s.captured)
				}
			}
			if card.Clicked() {
				if len(live) > 1 {
					s.expanded = true
				} else if o.Open != nil && entry.Path != "" {
					o.Open(entry.CaptureItem)
				}
			}
		}
		if len(live) == 0 {
			return
		}
		closeAt := frontH
		if s.expanded {
			closeAt = stackH
		}
		close := t.Button(ctx.Key("capture-close"), ButtonOptions{Label: o.CloseLabel, Variant: ButtonSecondary, Size: "icon-xs", Children: func() {
			n.Icon(ctx, icons.Get("Cancel01Icon", false)).Size(12, 12)
		}}).Absolute().Right(pad-10).Bottom(pad+closeAt-10).Size(20, 20).Radius(10).ZIndex(200)
		t.Tokens.Elevate(close, "whisper")
		visible := !s.docked && (hovered || close.Hovered() || close.FocusVisible() || !ctx.Preferences().Hover())
		hovered = hovered || close.Hovered() || close.FocusVisible()
		opacity := float32(0)
		if visible {
			opacity = 1
		} else {
			close.PassThrough()
		}
		close.Opacity(close.AnimateTo("opacity", opacity, n.Animation{Duration: t.Tokens.Duration("motion-fast"), NonMotion: true}))
		if close.Clicked() && !s.docked {
			s.Clear()
		}
	})
	if len(live) > 0 {
		t.captureDock(ctx, s, o, len(live), width, height-captureTrayMargin-pad-frontH/2)
	}
	// The tray stays while it is used, and docks once left alone.
	if hovered || busy || o.Hold || s.menu.Open || s.expanded || !ctx.WindowActive() || s.touched.IsZero() {
		s.touched = now
	}
	if !s.docked && len(live) > 0 {
		if idle := now.Sub(s.touched); idle >= captureTrayIdle {
			s.docked = true
			ctx.Invalidate()
		} else {
			ctx.After(captureTrayIdle - idle)
		}
	}
	if s.expanded && !o.Hold && (container.PressedOutside() || container.Shortcut(0, n.KeyEscape)) {
		s.expanded = false
		ctx.Invalidate()
	}
}

// captureDock is a docked tray's tab at the window's right edge, around
// centerY: pointing at it or choosing it brings the tray back.
func (t *Theme) captureDock(ctx *n.Context, s *CaptureTrayState, o CaptureTrayOptions, count int, width, centerY float32) {
	tabW, tabH := captureDockPeek+RadiusLG, float32(56)
	shown := float32(0)
	if !s.docked {
		shown = captureDockPeek + 4
	}
	tab := n.Column(ctx.Key("capture-dock")).Absolute().Left(width-captureDockPeek).Top(centerY-tabH/2).Size(tabW, tabH).
		AlignItems(n.Start).Justify(n.Center).Radius(RadiusLG).
		Background(t.Tokens.Color("popover")).Border(1, t.Tokens.Color("edge-strong")).ZIndex(300).
		IgnoreInput(!s.docked).AccessHidden(!s.docked)
	t.Tokens.Elevate(tab, "floating")
	tab.Translate(tab.AnimateTo("x", shown, t.Tokens.Animation("motion-emphasis", "easing-standard")), 0)
	tab.Children(func() {
		n.Text(ctx, strconv.Itoa(count)).Width(captureDockPeek).TextAlign(n.Center).
			FontSize(t.CaptionFontSize()).FontFeatures("tnum").TextColor(t.Tokens.Color("foreground"))
	})
	if !s.docked {
		return
	}
	tab.Role(n.RoleButton).Focusable().Label(fmt.Sprintf("%s (%d)", o.Label, count))
	if tab.Hovered() || tab.Clicked() {
		s.wake()
		ctx.Invalidate()
	}
}

// captureArrival places a new card over what was captured, from where it
// flies into the tray; a capture of nothing on screen rises into place.
func (t *Theme) captureArrival(card n.Element, entry *captureEntry, pose capturePose, width, height float32) {
	origin := entry.Origin
	if origin.W <= 0 || origin.H <= 0 || pose.w <= 0 {
		card.Jump("opacity", 0)
		card.Jump("y", pose.y+16)
		card.Jump("scale", .92)
		return
	}
	right, bottom := width-captureTrayMargin-captureTrayPadding, height-captureTrayMargin-captureTrayPadding
	cx, cy := right-pose.w/2+pose.x, bottom-pose.h/2+pose.y
	card.Jump("x", pose.x+origin.X+origin.W/2-cx)
	card.Jump("y", pose.y+origin.Y+origin.H/2-cy)
	card.Jump("scale", origin.W/pose.w)
	entry.flight = true
}

// captureVideoMarks marks a video's card: a play button over its middle,
// or a spinner while its file is still being written, and its length.
func (t *Theme) captureVideoMarks(ctx *n.Context, item CaptureItem) {
	badge, foreground := t.Tokens.Color("media-badge"), t.Tokens.Color("media-badge-foreground")
	n.Box(ctx).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().PassThrough().AccessHidden(true).Children(func() {
		n.Box(ctx).Size(32, 32).Radius(16).Center().Background(badge).TextColor(foreground).Children(func() {
			if item.Path == "" {
				SpinningIcon(ctx, icons.Get("Loading03Icon", true), time.Second)
				return
			}
			// The triangle's weight sits left of its box: nudge it to look centered.
			n.Icon(ctx, icons.Filled("PlayIcon")).Size(14, 14).Translate(1, 0)
		})
	})
	if item.Duration <= 0 {
		return
	}
	n.Row(ctx).Absolute().Left(6).Bottom(6).Height(18).PaddingX(6).AlignItems(n.Center).Radius(9).
		Background(badge).TextColor(foreground).AccessHidden(true).Children(func() {
		n.Text(ctx, FormatMediaTime(item.Duration)).FontSize(t.CaptionFontSize()).FontFeatures("tnum")
	})
}

// FormatMediaTime shows a length of video as minutes and seconds, or with
// hours past an hour.
func FormatMediaTime(d time.Duration) string {
	seconds := int(max(0, d).Round(time.Second) / time.Second)
	if seconds >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
	}
	return fmt.Sprintf("%d:%02d", seconds/60, seconds%60)
}

// LoadCapturePreview reads a PNG capture into a preview no larger than
// size pixels on either side. Call it off the main thread.
func LoadCapturePreview(path string, size int) (*n.Bitmap, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	img, err := png.Decode(file)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	scale := min(1, float64(size)/float64(max(b.Dx(), b.Dy())))
	w, h := max(1, int(float64(b.Dx())*scale)), max(1, int(float64(b.Dy())*scale))
	small := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(small, small.Bounds(), img, b, draw.Src, nil)
	return n.NewBitmap(small), nil
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// captureFiles offers capture files to Finder, other apps and the Chat
// Composer. Captures are always saved at absolute paths.
func captureFiles(paths ...string) transfer.Data {
	data, _ := transfer.FileData(paths...)
	return data
}
