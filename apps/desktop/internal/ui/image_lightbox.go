package ui

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"math"
	"time"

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
	image  n.ImageSource
	// video plays the video opened, which image stands for until its
	// first picture comes; videoErr is what stopped it from opening.
	video    *n.VideoPlayer
	videoErr error
	// scrubbing holds a video paused while its position is dragged, and
	// resume whether it played before.
	scrubbing, resume bool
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
}

type ImageLightboxOptions struct {
	CloseLabel, DownloadLabel                 string
	ZoomInLabel, ZoomOutLabel, ResetZoomLabel string
	PlayLabel, PauseLabel, PositionLabel      string
}

// Open shows thumbnail at once and the full image from load once it
// decodes off the main thread; changed asks for the frame that shows it.
// save offers the image's download, and nil leaves it out. fill lets the
// thumbnail fill the stage until the full image's size is read, for an
// image larger than the window, such as a screenshot: it then keeps its
// size. Otherwise the thumbnail shows no larger than itself.
func (p *ImageLightboxState) Open(title string, thumbnail n.ImageSource, load func() ([]byte, error), save func(), fill bool, changed func()) {
	p.closeVideo()
	p.open, p.title, p.image, p.save, p.fill = true, title, thumbnail, save, fill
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
		if exifOrientation(data) >= 5 {
			size.Width, size.Height = size.Height, size.Width
		}
		// The header gives the size the preview takes, long before the
		// image decodes: the thumbnail grows to it at once.
		mygo.RunOnMain(func() {
			if p.open && p.request == request {
				p.naturalW, p.naturalH = float32(size.Width), float32(size.Height)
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
	p.video, p.videoErr, p.scrubbing, p.resume = nil, nil, false, false
}

// ImageLightbox shows the image p opened over the window, to zoom and pan,
// or plays its video.
func (t *Theme) ImageLightbox(ctx *n.Context, p *ImageLightboxState, o ImageLightboxOptions) {
	if !p.open {
		p.image = nil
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
	w, h = w*scale, h*scale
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
	t.DialogSurface(ctx, &p.dialog, &p.open, DialogOptions{Title: p.title}, nil, func(panel n.Element) {
		panel.Fill().Clip().Background(t.Tokens.Color("media-scrim"))
		stage := n.Box(ctx.Key("image-stage")).Fill().Center()
		stage.HandleInput(func(event n.InputEvent) bool {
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
		stage.Children(func() {
			n.Image(ctx, p.image).Size(w, h).Shrink(0).Radius(RadiusLG).Translate(p.x, p.y).Scale(p.zoom, p.zoom).AccessHidden(true)
		})
		iconButton := func(label, icon string, disabled bool) n.Element {
			return t.Button(ctx, ButtonOptions{Label: label, Variant: ButtonGhost, Size: "icon", Disabled: disabled, Children: func() {
				n.Icon(ctx, icons.Get(icon, false)).Size(16, 16)
			}}).Radius(32 / 2.0).TextColor(t.Tokens.Color("media-control-foreground"))
		}
		n.Row(ctx).Absolute().Top(16).Right(16).Gap(8).Children(func() {
			if p.save != nil && iconButton(o.DownloadLabel, "Download01Icon", false).Background(t.Tokens.Color("media-control")).Clicked() {
				p.save()
			}
			if iconButton(o.CloseLabel, "Cancel01Icon", false).Background(t.Tokens.Color("media-control")).Clicked() {
				p.open = false
			}
		})
		n.Row(ctx).Absolute().Bottom(24).LeftPercent(50).TranslatePercent(-50, 0).Padding(4).Gap(4).Radius(RadiusXL).Background(t.Tokens.Color("media-control")).Children(func() {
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
}

// Showing reports whether the preview is open.
func (p *ImageLightboxState) Showing() bool { return p.open }

// exifOrientation returns the orientation of a JPEG's EXIF data, 1 to 8,
// or 0 without one. It reads as MyGo's DecodeBitmap does, which keeps its
// reader private.
func exifOrientation(jpg []byte) int {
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
	toggle := func() {
		switch {
		case player == nil:
		case player.Playing():
			player.Pause()
		default:
			player.Play()
		}
	}
	dark := t.Tokens.Color("media-control-foreground")
	t.DialogSurface(ctx, &p.dialog, &p.open, DialogOptions{Title: p.title}, nil, func(panel n.Element) {
		panel.Fill().Clip().Background(t.Tokens.Color("media-scrim"))
		stage := n.Box(ctx.Key("video-stage")).Fill().Center()
		stage.HandleInput(func(event n.InputEvent) bool {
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
					} else if !p.backdropPress && onVideo {
						toggle()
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
		iconButton := func(label, icon string, disabled bool) n.Element {
			return t.Button(ctx, ButtonOptions{Label: label, Variant: ButtonGhost, Size: "icon", Disabled: disabled, Children: func() {
				n.Icon(ctx, icons.Filled(icon)).Size(14, 14)
			}}).Radius(32 / 2.0).TextColor(dark)
		}
		n.Row(ctx).Absolute().Top(16).Right(16).Children(func() {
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
		duration, position := player.Duration(), player.Position()
		n.Row(ctx).Absolute().Bottom(24).LeftPercent(50).TranslatePercent(-50, 0).Width(min(480, windowW-48)).
			Padding(4).PaddingEnd(14).Gap(10).AlignItems(n.Center).Radius(RadiusXL).Background(t.Tokens.Color("media-control")).Children(func() {
			label, icon := o.PauseLabel, "PauseIcon"
			if !player.Playing() {
				label, icon = o.PlayLabel, "PlayIcon"
			}
			if iconButton(label, icon, !ready).Shrink(0).Clicked() {
				toggle()
			}
			n.Box(ctx).Grow(1).MinWidth(0).Children(func() {
				t.videoScrubber(ctx, p, player, position, duration, o.PositionLabel, !ready || duration <= 0)
			})
			n.Text(ctx, FormatMediaTime(position)+" / "+FormatMediaTime(duration)).Shrink(0).
				FontSize(t.CaptionFontSize()).FontFeatures("tnum").TextColor(dark)
		})
	})
}

// videoScrubber shows how far the video played, and seeks it where it is
// pressed or dragged to, holding it paused while dragged.
func (t *Theme) videoScrubber(ctx *n.Context, p *ImageLightboxState, player *n.VideoPlayer, position, duration time.Duration, label string, disabled bool) {
	values := []float64{position.Seconds()}
	seek := func(values []float64) {
		if len(values) > 0 {
			player.Seek(time.Duration(values[0] * float64(time.Second)))
		}
	}
	parts := n.MultiSliderBase(ctx, &values, n.MultiSliderOptions{
		Min: 0, Max: max(duration.Seconds(), .001), Step: .1, Disabled: disabled, Controlled: true, Label: label,
		OnValueChange: func(values []float64) {
			if !p.scrubbing {
				p.scrubbing, p.resume = true, player.Playing()
				player.Pause()
			}
			seek(values)
		},
		OnValueCommit: func(values []float64) {
			seek(values)
			if p.scrubbing && p.resume {
				player.Play()
			}
			p.scrubbing, p.resume = false, false
		},
	})
	dark := t.Tokens.Color("media-control-foreground")
	parts.Root.FillWidth().PaddingX(0).DimDisabled(false).Draw(func(painter *n.Painter, r n.Rect) {
		played := float32(0)
		if duration > 0 {
			played = max(0, min(1, float32(position.Seconds()/duration.Seconds())))
		}
		track := n.Rect{X: r.X, Y: r.Y + (r.H-4)/2, W: r.W, H: 4}
		painter.Fill(track, t.Tokens.Color("media-control-track"), 2)
		painter.Fill(n.Rect{X: track.X, Y: track.Y, W: track.W * played, H: track.H}, dark, 2)
	})
	// MultiSliderBase places a 16-point thumb over the track's middle: the
	// dot is drawn smaller inside it, so it stays centered at every point.
	for _, thumb := range parts.Thumbs {
		thumb.Radius(8).FocusRing(true).Center().Children(func() {
			n.Box(ctx).Size(12, 12).Radius(6).Background(dark)
		})
	}
}
