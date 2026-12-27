package ui

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"math"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	mygo "github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

// ImageLightboxState is a full-window image preview, as a Chat's
// attachments and the capture tray's screenshots open in. It plays a
// video, as a screen recording, too.
type ImageLightboxState struct {
	open   bool
	dialog DialogState
	title  string
	save   func()
	// actions and act are the image's context menu.
	actions func() []ContextMenuAction
	act     func(id string) bool
	menu    ContextMenuState
	image   n.ImageSource
	// video plays the video opened, which image stands for until its
	// first picture comes; videoErr is what stopped it from opening.
	video    *n.VideoPlayer
	videoErr error
	controls VideoControlsState
	// naturalW and naturalH are the full image's size, which a thumbnail
	// fills until it decodes; zero until its header is read.
	naturalW, naturalH float32
	// failed is a full image that will not come: the thumbnail keeps its size.
	failed bool
	// fill lets the thumbnail fill the stage until the full image's size
	// is known, for images known to be larger than the window.
	fill                    bool
	request                 uint64
	zoom, x, y              float32
	dragX, dragY            float32
	dragging, backdropPress bool
	// items are the images to step through, of which index is shown.
	items   []ImageLightboxItem
	index   int
	changed func()
	flight  lightboxFlight
}

// ImageLightboxItem is an image to preview. Its Thumbnail shows at once, and
// the full image from Load once it decodes off the main thread; without a
// Thumbnail the preview waits for it. Save offers the image's download, and
// nil leaves it out.
type ImageLightboxItem struct {
	// Key is the one the picture on screen passes to Source.
	Key       any
	Title     string
	Thumbnail n.ImageSource
	Load      func() ([]byte, error)
	Save      func()
	// Actions builds the image's context menu as it opens; nil leaves it out.
	// OnAction runs the chosen one and reports whether the preview closes.
	Actions  func() []ContextMenuAction
	OnAction func(id string) bool
}

type ImageLightboxOptions struct {
	CloseLabel, DownloadLabel                 string
	PreviousLabel, NextLabel                  string
	ZoomInLabel, ZoomOutLabel, ResetZoomLabel string
	VideoLabels                               VideoLabels
	// Sound is the volume that videos play at.
	Sound *MediaSound
	// SafeTop is the height the window buttons take over the preview.
	SafeTop float32
}

// OpenGallery shows items[index] and steps through the others.
func (p *ImageLightboxState) OpenGallery(items []ImageLightboxItem, index int, changed func()) {
	if index < 0 || index >= len(items) {
		return
	}
	p.Open(items[index], false, changed)
	p.items, p.index, p.changed = items, index, changed
}

// step shows another image of the gallery where the last one is.
func (p *ImageLightboxState) step(by int) {
	if index := p.index + by; index >= 0 && index < len(p.items) {
		items, changed, flight := p.items, p.changed, p.flight
		p.show(items[index], false, changed)
		p.items, p.index, p.changed = items, index, changed
		flight.key, flight.growing, flight.grows = items[index].Key, false, false
		p.flight = flight
	}
}

// Open flies item's image from its picture on screen to the window's center;
// changed asks for the frame that shows the full image. fill lets the
// thumbnail fill the stage until the full image's size is read, for an
// image larger than the window, such as a screenshot: it then keeps its
// size. Otherwise the thumbnail shows no larger than itself.
func (p *ImageLightboxState) Open(item ImageLightboxItem, fill bool, changed func()) {
	p.show(item, fill, changed)
	p.flight.launch(item.Key)
}

func (p *ImageLightboxState) show(item ImageLightboxItem, fill bool, changed func()) {
	p.closeVideo()
	load := item.Load
	p.open, p.title, p.image, p.save, p.fill = true, item.Title, item.Thumbnail, item.Save, fill
	p.actions, p.act, p.menu = item.Actions, item.OnAction, ContextMenuState{}
	p.items, p.index, p.changed = nil, 0, nil
	p.naturalW, p.naturalH, p.failed = 0, 0, false
	p.zoom, p.x, p.y = 1, 0, 0
	p.dragging, p.backdropPress = false, false
	p.request++
	request := p.request
	fail := func() {
		mygo.RunOnMain(func() {
			if p.open && p.request == request {
				// A size whose image will not decode no longer applies.
				p.failed, p.naturalW, p.naturalH = true, 0, 0
				p.flight.growing = true
				if changed != nil {
					changed()
				}
			}
		})
	}
	go func() {
		data, err := load()
		if err != nil {
			fail()
			return
		}
		size, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || int64(size.Width)*int64(size.Height) > 24_000_000 {
			fail()
			return
		}
		// DecodeBitmap shows a photo upright, as its EXIF orientation says.
		if ExifOrientation(data) >= 5 {
			size.Width, size.Height = size.Height, size.Width
		}
		// The header gives the size the preview takes, long before the
		// image decodes: the thumbnail grows to it at once.
		mygo.RunOnMain(func() {
			if p.open && p.request == request {
				p.naturalW, p.naturalH = float32(size.Width), float32(size.Height)
				p.flight.growing = true
				if changed != nil {
					changed()
				}
			}
		})
		bitmap, err := n.DecodeBitmap(data)
		if err != nil {
			fail()
			return
		}
		mygo.RunOnMain(func() {
			if !p.open || p.request != request {
				return
			}
			p.image = bitmap
			if changed != nil {
				changed()
			}
		})
	}()
}

// OpenVideo plays the video file at path, which poster, a picture of it,
// stands for until its first picture comes, filling the stage as a
// screen's does.
func (p *ImageLightboxState) OpenVideo(title string, poster n.ImageSource, path string) {
	p.closeVideo()
	p.open, p.title, p.image, p.save, p.fill = true, title, poster, nil, true
	p.flight.launch(nil)
	p.items, p.index, p.changed = nil, 0, nil
	p.naturalW, p.naturalH, p.failed = 0, 0, false
	p.zoom, p.x, p.y = 1, 0, 0
	p.dragging, p.backdropPress = false, false
	// A load on its way for an image shown before no longer applies.
	p.request++
	// The system opens the file in the background: the player reports
	// its first picture, or what stopped it, with a frame of the window.
	p.video, p.videoErr = video.Open(path)
}

func (p *ImageLightboxState) closeVideo() {
	if p.video != nil {
		p.video.Close()
	}
	p.video, p.videoErr, p.controls = nil, nil, VideoControlsState{}
}

// ImageLightbox shows the image p opened over the window, to zoom and pan,
// or plays its video.
func (t *Theme) ImageLightbox(ctx *n.Context, p *ImageLightboxState, o ImageLightboxOptions) {
	// Every frame offers its pictures again: one may have scrolled away.
	defer func() { clear(p.flight.sources) }()
	p.flight.advance(ctx, p.open)
	if !p.flight.present {
		p.image, p.items, p.changed = nil, nil, nil
		p.closeVideo()
		return
	}
	if p.video != nil || p.videoErr != nil {
		t.videoLightbox(ctx, p, o)
		return
	}
	windowW, windowH := ctx.Size()
	w, h := n.ImageSize(p.image)
	stageW, stageH := max(1, windowW-96), max(1, windowH-160)
	// The full image's size decides the preview's, so the thumbnail shown
	// first does not jump as the image replaces it. Until its size is
	// read, the thumbnail fills the stage, as a capture larger than the
	// window does.
	limit := float32(1)
	if p.naturalW > 0 && p.naturalH > 0 {
		w, h = p.naturalW, p.naturalH
	} else if p.fill && !p.failed {
		limit = float32(math.Inf(1))
	}
	scale := min(limit, min(stageW/max(1, w), stageH/max(1, h)))
	w, h = p.flight.grow(ctx, w*scale, h*scale)
	clamp := func() {
		x, y := max(0, (w*p.zoom-stageW)/2), max(0, (h*p.zoom-stageH)/2)
		p.x, p.y = max(-x, min(x, p.x)), max(-y, min(y, p.y))
	}
	adjust := func(by, anchorX, anchorY float32) {
		zoom := max(.25, min(8, p.zoom*by))
		ratio := zoom / p.zoom
		p.x = anchorX - (anchorX-p.x)*ratio
		p.y = anchorY - (anchorY-p.y)*ratio
		p.zoom = zoom
		clamp()
	}
	clamp()
	by := 0
	t.lightboxSurface(ctx, p, func(back n.Element) {
		if len(p.items) < 2 {
			return
		}
		if back.OverlayShortcut(0, n.KeyLeft) {
			by = -1
		} else if back.OverlayShortcut(0, n.KeyRight) {
			by = 1
		}
	}, func(panel n.Element) {
		stage := n.Box(ctx.Key("image-stage")).Fill().Center()
		stage.HandleInput(func(event n.InputEvent) bool {
			if !p.open {
				return true
			}
			x, y := event.X-windowW/2, event.Y-windowH/2
			onImage := x >= p.x-w*p.zoom/2 && x <= p.x+w*p.zoom/2 && y >= p.y-h*p.zoom/2 && y <= p.y+h*p.zoom/2
			switch event.Kind {
			case n.InputPointerDown:
				if event.Button != 0 {
					return false
				}
				p.backdropPress = !onImage
				if onImage && p.zoom > 1 {
					p.dragX, p.dragY, p.dragging = event.X, event.Y, true
				}
				return true
			case n.InputPointerMove:
				if p.dragging {
					dx, dy := event.X-p.dragX, event.Y-p.dragY
					p.x, p.y = p.x+dx, p.y+dy
					p.dragX, p.dragY = event.X, event.Y
					clamp()
					return true
				}
			case n.InputPointerUp:
				if event.Button == 0 {
					if p.backdropPress && !onImage && !event.Canceled {
						p.open = false
					}
					p.dragging, p.backdropPress = false, false
					return true
				}
			case n.InputZoom:
				adjust(event.Scale, x, y)
				return true
			case n.InputScroll:
				if event.Mods&n.Ctrl != 0 {
					adjust(float32(math.Exp(-float64(event.DY)*.01)), x, y)
				} else {
					p.x, p.y = p.x-event.DX, p.y-event.DY
					clamp()
				}
				return true
			}
			return false
		})
		if p.dragging {
			stage.Cursor(n.CursorGrabbing)
		}
		stage.Children(func() {
			if p.image == nil {
				waiting := n.Box(ctx).TextColor(t.Tokens.Color("media-control"))
				waiting.Children(func() {
					if p.failed {
						n.Icon(ctx, icons.Get("AlertCircleIcon", false)).Size(24, 24)
					} else {
						t.Spinner(ctx, "")
					}
				})
				return
			}
			if p.flight.progress < 1 && !p.flight.reduce {
				to := n.Rect{X: windowW/2 + p.x - w*p.zoom/2, Y: windowH/2 + p.y - h*p.zoom/2, W: w * p.zoom, H: h * p.zoom}
				at, radius := p.flight.place(to, RadiusLG*p.zoom)
				// Cover shows as much of the image as its picture did, and all
				// of it once the box has the image's own shape.
				n.Image(ctx.Key("image"), p.image).Absolute().Left(at.X).Top(at.Y).Size(at.W, at.H).Fit(n.Cover).Radius(radius).Opacity(p.flight.opacity()).AccessHidden(true)
				return
			}
			picture := n.Image(ctx.Key("image"), p.image).Size(w, h).Shrink(0).Radius(RadiusLG).Translate(p.x, p.y).Scale(p.zoom, p.zoom).Opacity(p.flight.opacity()).AccessHidden(true)
			if p.zoom > 1 {
				picture.Cursor(n.CursorGrab)
			}
			if p.actions != nil {
				if action := t.SecondaryContextMenuDynamic(ctx, &p.menu, picture, func(bool) []ContextMenuAction { return p.actions() }); action != "" && p.act(action) {
					p.open = false
				}
			}
		})
		controls := p.flight.controls()
		iconButton := func(label, icon string, disabled bool) n.Element {
			return t.Button(ctx, ButtonOptions{Label: label, Variant: ButtonGhost, Size: "icon", Disabled: disabled, Children: func() {
				n.Icon(ctx, icons.Get(icon, false)).Size(16, 16)
			}}).Radius(32 / 2.0).TextColor(t.Tokens.Color("media-control-foreground"))
		}
		if len(p.items) > 1 {
			n.Row(ctx).Opacity(controls).Absolute().Top(o.SafeTop+16).Left(16).Height(32).Padding(0, 12).AlignItems(n.Center).Radius(16).
				Background(t.Tokens.Color("media-control")).TextColor(t.Tokens.Color("media-control-foreground")).Children(func() {
				n.Text(ctx, fmt.Sprintf("%d / %d", p.index+1, len(p.items))).FontSize(t.UIFontSize).FontFeatures("tnum").Role(n.RoleStatus)
			})
			top := (windowH - 32) / 2
			if iconButton(o.PreviousLabel, "ArrowLeft01Icon", p.index == 0).Opacity(controls * lightboxEnabled(p.index > 0)).Absolute().Left(8).Top(top).Background(t.Tokens.Color("media-control")).Clicked() {
				by = -1
			}
			if iconButton(o.NextLabel, "ArrowRight01Icon", p.index == len(p.items)-1).Opacity(controls * lightboxEnabled(p.index < len(p.items)-1)).Absolute().Right(8).Top(top).Background(t.Tokens.Color("media-control")).Clicked() {
				by = 1
			}
		}
		n.Row(ctx).Opacity(controls).Absolute().Top(o.SafeTop + 16).Right(16).Gap(8).Children(func() {
			if p.save != nil && iconButton(o.DownloadLabel, "Download01Icon", false).Background(t.Tokens.Color("media-control")).Clicked() {
				p.save()
			}
			if iconButton(o.CloseLabel, "Cancel01Icon", false).Background(t.Tokens.Color("media-control")).Clicked() {
				p.open = false
			}
		})
		n.Row(ctx).Opacity(controls).Absolute().Bottom(24).LeftPercent(50).TranslatePercent(-50, 0).Padding(4).Gap(4).Radius(RadiusXL).Background(t.Tokens.Color("media-control")).Children(func() {
			if iconButton(o.ZoomOutLabel, "ZoomOutAreaIcon", p.zoom <= .25).Clicked() {
				adjust(.8, 0, 0)
			}
			percentage := fmt.Sprintf("%.0f%%", math.Round(float64(p.zoom)*100))
			if t.Button(ctx, ButtonOptions{Label: o.ResetZoomLabel + " " + percentage, Variant: ButtonGhost, Children: func() {
				n.Text(ctx, percentage).FontFeatures("tnum")
			}}).MinWidth(64).Radius(RadiusLG).TextColor(t.Tokens.Color("media-control-foreground")).Clicked() {
				p.zoom, p.x, p.y = 1, 0, 0
			}
			if iconButton(o.ZoomInLabel, "ZoomInAreaIcon", p.zoom >= 8).Clicked() {
				adjust(1.25, 0, 0)
			}
		})
	})
	if by != 0 && p.open {
		p.step(by)
		ctx.Invalidate()
	}
}

// lightboxEnabled is how visible a control is while it can or cannot act.
func lightboxEnabled(enabled bool) float32 {
	if enabled {
		return 1
	}
	return .5
}

// lightboxSurface holds the window until the image is back at its picture,
// though the preview closes at once for its owner.
func (t *Theme) lightboxSurface(ctx *n.Context, p *ImageLightboxState, overlay, content func(n.Element)) {
	held := true
	t.DialogSurface(ctx, &p.dialog, &held, DialogOptions{Title: p.title}, overlay, func(panel n.Element) {
		panel.Fill().Clip().Background(t.Tokens.Color("media-scrim").Alpha(p.flight.progress))
		content(panel)
	})
	p.open = p.open && held
	if p.open != p.flight.target {
		ctx.AnimationFrame()
	}
}

// Showing reports whether the preview covers the window, also as it closes.
func (p *ImageLightboxState) Showing() bool { return p.flight.present }

// ExifOrientation returns the orientation of a JPEG's EXIF data, 1 to 8,
// or 0 without one. It reads as MyGo's DecodeBitmap does, which keeps its
// reader private.
func ExifOrientation(jpg []byte) int {
	if len(jpg) < 4 || jpg[0] != 0xff || jpg[1] != 0xd8 {
		return 0
	}
	for i := 2; i+4 <= len(jpg); {
		if jpg[i] != 0xff {
			return 0
		}
		marker, size := jpg[i+1], int(binary.BigEndian.Uint16(jpg[i+2:]))
		if marker == 0xda || size < 2 || i+2+size > len(jpg) { // the image data starts
			return 0
		}
		seg := jpg[i+4 : i+2+size]
		if marker == 0xe1 && len(seg) > 14 && string(seg[:6]) == "Exif\x00\x00" {
			return tiffOrientation(seg[6:])
		}
		i += 2 + size
	}
	return 0
}

// tiffOrientation reads the Orientation tag of the first IFD of TIFF data.
func tiffOrientation(t []byte) int {
	var bo binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 0
	}
	ifd := int(bo.Uint32(t[4:]))
	if ifd < 8 || ifd+2 > len(t) {
		return 0
	}
	n := int(bo.Uint16(t[ifd:]))
	for e := ifd + 2; e+12 <= len(t) && n > 0; e, n = e+12, n-1 {
		if bo.Uint16(t[e:]) == 0x0112 && bo.Uint16(t[e+2:]) == 3 { // Orientation, a SHORT
			if o := int(bo.Uint16(t[e+8:])); o >= 1 && o <= 8 {
				return o
			}
			return 0
		}
	}
	return 0
}

// videoLightbox plays p's video over the window: a click on it plays or
// pauses it, and the bar under it seeks.
func (t *Theme) videoLightbox(ctx *n.Context, p *ImageLightboxState, o ImageLightboxOptions) {
	windowW, windowH := ctx.Size()
	player := p.video
	ready := player != nil && player.Ready()
	if ready {
		if w, h := player.Size(); w > 0 && h > 0 {
			p.naturalW, p.naturalH = float32(w), float32(h)
		}
	}
	// The poster fills the stage until the video's size is known, as a
	// screen larger than the window does, and the video then keeps it.
	w, h := n.ImageSize(p.image)
	limit := float32(math.Inf(1))
	if p.naturalW > 0 && p.naturalH > 0 {
		w, h, limit = p.naturalW, p.naturalH, 1
	}
	stageW, stageH := max(1, windowW-96), max(1, windowH-160)
	if w > 0 && h > 0 {
		scale := min(limit, min(stageW/w, stageH/h))
		w, h = w*scale, h*scale
	}
	failure := p.videoErr
	if failure == nil && player != nil {
		failure = player.Err()
	}
	dark := t.Tokens.Color("media-control-foreground")
	if !p.open && player != nil && player.Playing() {
		player.Pause()
	}
	t.lightboxSurface(ctx, p, nil, func(panel n.Element) {
		stage := n.Box(ctx.Key("video-stage")).Fill().Center().Opacity(p.flight.progress)
		stage.HandleInput(func(event n.InputEvent) bool {
			if !p.open {
				return true
			}
			x, y := event.X-windowW/2, event.Y-windowH/2
			// Until a poster or the video gives its size, the whole stage
			// stands for the video, so a click there never closes it.
			onVideo := w <= 0 || h <= 0 || x >= -w/2 && x <= w/2 && y >= -h/2 && y <= h/2
			switch event.Kind {
			case n.InputPointerDown:
				if event.Button != 0 {
					return false
				}
				p.backdropPress = !onVideo
				return true
			case n.InputPointerUp:
				if event.Button != 0 {
					return false
				}
				if !event.Canceled {
					if p.backdropPress && !onVideo {
						p.open = false
					} else if !p.backdropPress && onVideo && player != nil {
						ToggleMedia(VideoMedia{player})
					}
				}
				p.backdropPress = false
				return true
			}
			return false
		})
		stage.Children(func() {
			// The player takes its first picture as a Video builds it: the
			// poster covers it until then.
			if player != nil {
				n.Video(ctx, player).Size(w, h).Shrink(0).Fit(n.Contain).Radius(RadiusLG).AccessHidden(true)
			}
			if !ready && p.image != nil {
				n.Image(ctx, p.image).Absolute().Size(w, h).Radius(RadiusLG).AccessHidden(true)
			}
			if failure != nil {
				n.Text(ctx, failure.Error()).Absolute().MaxWidth(stageW).TextAlign(n.Center).TextColor(t.Tokens.Color("media-control"))
			}
		})
		n.Row(ctx).Opacity(p.flight.progress).Absolute().Top(o.SafeTop + 16).Right(16).Children(func() {
			close := t.Button(ctx, ButtonOptions{Label: o.CloseLabel, Variant: ButtonGhost, Size: "icon", Children: func() {
				n.Icon(ctx, icons.Get("Cancel01Icon", false)).Size(16, 16)
			}}).Radius(32 / 2.0).TextColor(dark).Background(t.Tokens.Color("media-control"))
			if close.Clicked() {
				p.open = false
			}
		})
		if player == nil {
			return
		}
		media, controls := VideoMedia{player}, VideoControlsOptions{Labels: o.VideoLabels, Colors: OverlayVideoControls, Sound: o.Sound}
		MediaKeys(ctx, func(key n.Key) bool { return panel.OverlayShortcut(0, key) && p.open }, media, controls, true)
		t.VideoControls(ctx, &p.controls, media, controls).Opacity(p.flight.progress).Absolute().Bottom(24).LeftPercent(50).TranslatePercent(-50, 0).Width(min(VideoControlsWidth, windowW-48))
	})
}
