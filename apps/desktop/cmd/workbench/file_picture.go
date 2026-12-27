package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"path"
	"path/filepath"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type filePictureState struct {
	result        *c.FileReadResult
	view          *mygo.WebView
	width, height float32
	bitmap        n.ImageSource
	ready         bool
	zoom          float32
	scroll        n.ScrollState
	menu          u.ContextMenuState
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

func (d *desktop) readFilePicture(tab *c.FileTab) (data []byte, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if tab.ExternalPath != nil {
		err = d.client.Request(ctx, "terminal.link.preview", terminalFileRequest(tab), &data)
		return data, err
	}
	return d.readWorktreePreview(ctx, tab.WorktreeID, tab.RelativePath, "image/", 50<<20)
}

func (d *desktop) filePictureSource(tab *c.FileTab) pictureSource {
	file := *tab
	source := pictureSource{name: path.Base(file.RelativePath), chat: d.captureChat, load: func() ([]byte, error) { return d.readFilePicture(&file) }}
	if file.ExternalPath == nil {
		source.locate = d.worktreePicture(file.WorktreeID, file.RelativePath)
		return source
	}
	source.name = filepath.Base(*file.ExternalPath)
	if d.chatWorktreeIsLocal(file.WorktreeID) {
		source.locate = func() (pictureFile, error) { return pictureFile{path: *file.ExternalPath}, nil }
	}
	return source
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
			data, err := d.readFilePicture(&file)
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
						view.Page().OnContextMenu(func(e *mygo.ContextMenuEvent) { e.Menu = d.nativePictureMenu(d.filePictureSource(&file)) })
						view.Page().LoadHTML(document, filePreviewBaseURL)
					}
				}
				d.window.Invalidate()
			})
		}()
	}
	t := d.theme
	n.Column(ctx.Key("inline-image")).Fill().MinWidth(0).MinHeight(0).Children(func() {
		w, h := state.width, state.height
		n.Row(ctx).FillWidth().AlignItems(n.Center).Justify(n.End).Padding(4, 8).Gap(2).Children(func() {
			if w > 0 {
				n.Text(ctx, fmt.Sprintf("%.0f × %.0f", w, h)).Margin(0, 6, 0, 0).MinWidth(0).NoWrap().Ellipsis("…").FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
			}
			button := func(icon, label string, disabled bool) bool {
				control := t.Button(ctx.Key(icon), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-sm", MutedForeground: true, Disabled: disabled, Children: func() {
					n.Icon(ctx, icons.Get(icon, false)).Size(16, 16)
				}}).Shrink(0)
				return t.Tooltip(ctx, control, label).Clicked()
			}
			if button("ZoomOutAreaIcon", d.tr.BrowserZoomOut(), w == 0 || state.zoom <= .25) {
				state.zoom = max(.25, state.zoom/1.25)
			}
			// A fixed width keeps the buttons still as the digits change.
			n.Text(ctx, fmt.Sprintf("%.0f%%", 100*state.zoom)).Width(t.UIFontSize * 3.25).Shrink(0).TextAlign(n.Center).FontFeatures("tnum")
			if button("ZoomInAreaIcon", d.tr.BrowserZoomIn(), w == 0 || state.zoom >= 8) {
				state.zoom = min(8, state.zoom*1.25)
			}
			if button("FitToScreenIcon", d.tr.BrowserResetZoom(), w == 0) {
				state.zoom = 1
			}
		})
		if !state.ready {
			t.Skeleton(ctx).FillWidth().Height(32)
			return
		}
		if w == 0 {
			n.Text(ctx, d.tr.ChatResponseImageUnavailable())
			return
		}
		viewport := n.ScrollBoth(ctx).Fill().MinWidth(0).MinHeight(0).TrackScroll(&state.scroll)
		rect := viewport.Bounds()
		scale := min(max(1, rect.W-16)/w, max(1, rect.H-16)/h) * state.zoom
		viewport.Children(func() {
			n.Box(ctx).MinWidth(max(1, rect.W)).MinHeight(max(1, rect.H)).Center().Children(func() {
				if state.view != nil {
					n.WebView(ctx, state.view).Size(w*scale, h*scale).Shrink(0).Label(tab.Title)
				} else {
					picture := n.Image(ctx, state.bitmap).Size(w*scale, h*scale).Shrink(0).Label(tab.Title)
					d.pictureMenu(ctx, &state.menu, picture, func() pictureSource { return d.filePictureSource(tab) })
				}
			})
		})
	})
}
