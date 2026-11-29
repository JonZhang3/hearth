package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type filePictureState struct {
	result                 *c.FileReadResult
	view                   *mygo.WebView
	width, height          float32
	bitmap                 n.ImageSource
	ready, expanded        bool
	zoom                   float32
	scroll, expandedScroll n.ScrollState
	dialog                 u.DialogState
}

// Animated formats and ICO use the system image renderer inside an isolated,
// network-free document. The native scroll view remains responsible for zoom and pan.
// A reserved origin lets WebView2 serve large generated documents as resource responses.
const filePreviewBaseURL = "https://hearth-preview.invalid/"

func pictureDocument(mime string, data []byte) string {
	switch mime {
	case "image/gif", "image/apng", "image/vnd.microsoft.icon", "image/x-icon":
	case "image/webp":
		if !bytes.Contains(data, []byte("ANIM")) {
			return ""
		}
	case "image/png":
		if !bytes.Contains(data, []byte("acTL")) {
			return ""
		}
	default:
		return ""
	}
	return `<!doctype html><meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:; style-src 'unsafe-inline'; script-src 'unsafe-inline'"><style>html,body,img{width:100%;height:100%;margin:0;overflow:hidden}img{display:block;object-fit:contain}</style><img onload="document.title=this.naturalWidth+'x'+this.naturalHeight" onerror="document.title='0x0'" src="data:` + mime + ";base64," + base64.StdEncoding.EncodeToString(data) + `">`
}

func decodePreviewBitmap(data []byte) n.ImageSource {
	size, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || size.Height <= 0 || size.Width <= 0 || size.Width > 24_000_000/size.Height {
		return nil
	}
	bitmap, err := n.DecodeBitmap(data)
	if err != nil {
		return nil
	}
	return bitmap
}

func (s *filePictureState) closeView() {
	if s.view != nil {
		s.view.Destroy()
		s.view = nil
	}
}

func (d *desktop) filePicture(ctx *n.Context, tab *c.FileTab, v *fileView) {
	state := &v.picture
	if state.result != v.result {
		state.closeView()
		state.width, state.height = 0, 0
		result := v.result
		state.result, state.ready, state.bitmap = result, false, nil
		if state.zoom == 0 {
			state.zoom = 1
		}
		file := *tab
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			var data []byte
			var err error
			if file.ExternalPath != nil {
				err = d.client.Request(ctx, "nativeTerminal.link.preview", terminalFileRequest(&file), &data)
			} else {
				data, err = d.readWorktreePreview(ctx, file.WorktreeID, file.RelativePath, "image/", 50<<20)
			}
			var bitmap n.ImageSource
			var document string
			if err == nil {
				document = pictureDocument(result.MimeType, data)
				if document == "" {
					if result.MimeType == "image/svg+xml" {
						svg, e := n.ParseSVG(data)
						if e == nil {
							bitmap = svg
						}
					} else {
						bitmap = decodePreviewBitmap(data)
					}
				}
			}
			mygo.RunOnMain(func() {
				if d.explorer.files[file.ID] != v || state.result != result {
					return
				}
				state.ready, state.bitmap = true, bitmap
				state.width, state.height = n.ImageSize(bitmap)
				if document != "" {
					view, err := d.window.NewWebView(mygo.WebViewOptions{Transparent: true, ScrollToContainer: true, Page: mygo.PageOptions{Untrusted: true, Session: mygo.NewEphemeralSession()}})
					if err == nil {
						state.view, state.ready = view, false
						view.Page().OnPageTitleUpdated(func(e *mygo.TitleEvent) {
							e.PreventDefault()
							if state.view != view {
								return
							}
							var w, h int
							if _, err := fmt.Sscanf(e.Title, "%dx%d", &w, &h); err != nil {
								return
							}
							state.width, state.height, state.ready = float32(w), float32(h), true
							d.window.Invalidate()
						})
						view.Page().LoadHTML(document, filePreviewBaseURL)
					}
				}
				d.window.Invalidate()
			})
		}()
	}
	panel := func(ctx *n.Context, modal bool) {
		w, h := state.width, state.height
		n.Row(ctx).FillWidth().AlignItems(n.Center).Padding(4, 8).Gap(4).Children(func() {
			n.Text(ctx, tab.Title).Grow(1).MinWidth(0).Ellipsis("…").NoWrap()
			if w > 0 {
				n.Text(ctx, fmt.Sprintf("%.0f × %.0f", w, h)).FontFeatures("tnum").TextColor(d.theme.Tokens.Color("muted-foreground"))
			}
			button := func(label string, disabled bool) bool {
				return d.theme.Button(ctx.Key(label), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "sm", Disabled: disabled}).Clicked()
			}
			if button(d.tr.BrowserZoomOut(), w == 0 || state.zoom <= .25) {
				state.zoom = max(.25, state.zoom/1.25)
			}
			n.Text(ctx, fmt.Sprintf("%.0f%%", 100*state.zoom)).FontFeatures("tnum")
			if button(d.tr.BrowserZoomIn(), w == 0 || state.zoom >= 8) {
				state.zoom = min(8, state.zoom*1.25)
			}
			if button(d.tr.BrowserResetZoom(), w == 0) {
				state.zoom = 1
			}
			if modal {
				if button(d.tr.CommonClose(), false) {
					state.expanded = false
				}
			} else if button(d.tr.ChatFileLinkOpen(), w == 0) {
				state.expanded = true
			}
		})
		if !state.ready {
			d.theme.Skeleton(ctx).FillWidth().Height(32)
			return
		}
		if w == 0 {
			n.Text(ctx, d.tr.ChatResponseImageUnavailable())
			return
		}
		scroll := &state.scroll
		if modal {
			scroll = &state.expandedScroll
		}
		viewport := n.ScrollBoth(ctx).Fill().MinWidth(0).MinHeight(0).TrackScroll(scroll)
		rect := viewport.Bounds()
		scale := min(max(1, rect.W-16)/w, max(1, rect.H-16)/h) * state.zoom
		viewport.Children(func() {
			n.Box(ctx).MinWidth(max(1, rect.W)).MinHeight(max(1, rect.H)).Center().Children(func() {
				if state.view != nil {
					if modal == state.expanded {
						n.WebView(ctx, state.view).Size(w*scale, h*scale).Shrink(0).Label(tab.Title)
					}
				} else {
					n.Image(ctx, state.bitmap).Size(w*scale, h*scale).Shrink(0).Label(tab.Title)
				}
			})
		})
	}
	n.Column(ctx.Key("inline-image")).Fill().MinWidth(0).MinHeight(0).Children(func() { panel(ctx, false) })
	w, h := ctx.Size()
	d.theme.DialogContent(ctx, &state.dialog, &state.expanded, u.DialogOptions{Title: tab.Title, Width: w * .95, CloseLabel: d.tr.CommonClose()}, func(box n.Element) {
		box.Height(h * .93)
		panel(ctx.Key("expanded-image"), true)
	})
}
