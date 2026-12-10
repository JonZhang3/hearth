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
)

// ImageLightboxState is a full-window image preview, as a Chat's
// attachments and the capture tray's screenshots open in.
type ImageLightboxState struct {
	open   bool
	dialog DialogState
	title  string
	save   func()
	image  n.ImageSource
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
}

// Open shows thumbnail at once and the full image from load once it
// decodes off the main thread; changed asks for the frame that shows it.
// save offers the image's download, and nil leaves it out. fill lets the
// thumbnail fill the stage until the full image's size is read, for an
// image larger than the window, such as a screenshot: it then keeps its
// size. Otherwise the thumbnail shows no larger than itself.
func (p *ImageLightboxState) Open(title string, thumbnail n.ImageSource, load func() ([]byte, error), save func(), fill bool, changed func()) {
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

// ImageLightbox shows the image p opened over the window, to zoom and pan.
func (t *Theme) ImageLightbox(ctx *n.Context, p *ImageLightboxState, o ImageLightboxOptions) {
	if !p.open {
		p.image = nil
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
		panel.Fill().Clip().Background(n.RGBA(10, 10, 10, .9))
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
			}}).Radius(32 / 2.0).TextColor(n.Hex("#171717"))
		}
		n.Row(ctx).Absolute().Top(16).Right(16).Gap(8).Children(func() {
			if p.save != nil && iconButton(o.DownloadLabel, "Download01Icon", false).Background(n.Hex("#fafafa")).Clicked() {
				p.save()
			}
			if iconButton(o.CloseLabel, "Cancel01Icon", false).Background(n.Hex("#fafafa")).Clicked() {
				p.open = false
			}
		})
		n.Row(ctx).Absolute().Bottom(24).LeftPercent(50).TranslatePercent(-50, 0).Padding(4).Gap(4).Radius(RadiusXL).Background(n.Hex("#fafafa")).Children(func() {
			if iconButton(o.ZoomOutLabel, "ZoomOutAreaIcon", p.zoom <= .25).Clicked() {
				adjust(.8, 0, 0)
			}
			percentage := fmt.Sprintf("%.0f%%", math.Round(float64(p.zoom)*100))
			if t.Button(ctx, ButtonOptions{Label: o.ResetZoomLabel + " " + percentage, Variant: ButtonGhost, Children: func() {
				n.Text(ctx, percentage).FontFeatures("tnum")
			}}).MinWidth(64).Radius(RadiusLG).TextColor(n.Hex("#171717")).Clicked() {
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
