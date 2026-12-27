package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"math"
	"strings"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"golang.org/x/net/html"
)

type notebookOutputView struct {
	text, label string
	diagnostic  bool
	image       n.ImageSource
	data        []byte // of image
	menu        u.ContextMenuState
	html        *chatHTMLFragment
}

// Rich output is decoded as data. HTML uses native text elements with active content removed.
func prepareNotebookOutputs(ctx context.Context, raw json.RawMessage) []notebookOutputView {
	var records []struct {
		Text, Traceback, Ename, Evalue json.RawMessage
		Name                           string
		Data                           map[string]json.RawMessage
	}
	_ = json.Unmarshal(raw, &records)
	var out []notebookOutputView
	// Divide the mounted cell's pixel budget among its image outputs.
	imageCount := 0
	for _, r := range records {
		for mime := range r.Data {
			if strings.HasPrefix(mime, "image/") {
				imageCount++
				break
			}
		}
	}
	maxSide := min(1360, int(math.Sqrt(float64(2<<20)/float64(max(1, imageCount)))))
	for _, r := range records {
		if ctx.Err() != nil {
			return nil
		}
		v := notebookOutputView{text: core.NotebookText(r.Text)}
		if r.Name == "stdout" || r.Name == "stderr" {
			v.label = r.Name
			v.diagnostic = r.Name == "stderr"
		}
		if r.Ename != nil {
			v.label, v.diagnostic = core.NotebookText(r.Ename), true
			v.text = core.NotebookText(r.Evalue)
			if trace := core.NotebookText(r.Traceback); trace != "" {
				v.text += "\n" + trace
			}
		}
		for _, mime := range []string{"image/png", "image/jpeg", "image/gif", "image/webp", "image/svg+xml", "text/html", "text/plain", "application/json"} {
			data := r.Data[mime]
			if len(data) == 0 {
				continue
			}
			s := core.NotebookText(data)
			switch mime {
			case "text/html":
				root, err := html.Parse(strings.NewReader(s))
				if err == nil {
					stripNotebookLinks(root)
					v.html = &chatHTMLFragment{roots: rootChildren(root)}
				}
			case "image/svg+xml":
				if len(s) <= 1<<20 {
					v.data = []byte(s)
					v.image, _ = decodeChatMarkdownImage(v.data, maxSide)
				}
			case "text/plain":
				v.text = s
			case "application/json":
				v.text = string(data)
			default:
				if len(s) <= base64.StdEncoding.EncodedLen(10<<20) {
					data, e := base64.StdEncoding.DecodeString(s)
					if e == nil {
						v.data = data
						v.image, _ = decodeChatMarkdownImage(data, maxSide)
					}
				}
			}
			if v.text != "" || v.image != nil || v.html != nil {
				break
			}
		}
		out = append(out, v)
	}
	return out
}
func rootChildren(node *html.Node) []*html.Node {
	var children []*html.Node
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		children = append(children, child)
	}
	return children
}
func stripNotebookLinks(root *html.Node) {
	for item := range root.Descendants() {
		if item.Type == html.ElementNode && (item.Data == "img" || item.Data == "a") {
			item.Data = "span"
			item.Attr = nil
		}
	}
}

// Only mounted virtual rows own decoded output. Limit simultaneous decoder allocations
// when rapid scrolling replaces rows faster than image decoding can finish.
var notebookDecoders = make(chan struct{}, 2)

type notebookOutputState struct {
	raw     json.RawMessage
	outputs []notebookOutputView
	cancel  context.CancelFunc
}

func (d *desktop) notebookOutputs(ctx *n.Context, cell core.NotebookCell) {
	raw := cell["outputs"]
	if len(raw) == 0 || string(raw) == "[]" {
		return
	}
	root := n.Column(ctx.Key("outputs")).FillWidth()
	state := n.Local(root, "outputs", func() notebookOutputState { return notebookOutputState{} })
	root.OnUnmount(func() {
		if state.cancel != nil {
			state.cancel()
		}
		*state = notebookOutputState{}
	})
	// Notebook edits replace raw JSON slices and never mutate them in place.
	if len(state.raw) == 0 || &state.raw[0] != &raw[0] {
		if state.cancel != nil {
			state.cancel()
		}
		job, cancel := context.WithCancel(context.Background())
		*state = notebookOutputState{raw: raw, cancel: cancel}
		go func() {
			select {
			case notebookDecoders <- struct{}{}:
			case <-job.Done():
				return
			}
			var prepared []notebookOutputView
			if job.Err() == nil {
				prepared = prepareNotebookOutputs(job, raw)
			}
			<-notebookDecoders
			mygo.RunOnMain(func() {
				if job.Err() == nil {
					state.outputs = prepared
					d.window.Invalidate()
				}
			})
		}()
	}
	if len(state.outputs) == 0 {
		return
	}
	t := d.theme
	root.Padding(8, 12).Gap(6).Background(t.Tokens.Color("background")).BorderWidth(1, 0, 0, 0).BorderColor(t.Tokens.Color("edge")).Children(func() {
		for i := range state.outputs {
			output := &state.outputs[i]
			n.Row(ctx).FillWidth().MinWidth(0).AlignItems(n.Start).Gap(10).Children(func() {
				if output.label != "" {
					color := t.Tokens.Color("muted-foreground")
					if output.diagnostic {
						color = t.Tokens.Color("destructive")
					}
					n.Text(ctx, output.label).Font(t.CodeFont).FontSize(t.CaptionFontSize()).TextColor(color).SingleLine().MaxWidth(140)
				}
				n.Column(ctx).Grow(1).MinWidth(0).Children(func() {
					if output.image != nil {
						w, h := n.ImageSize(output.image)
						picture := n.Image(ctx, output.image).Width(min(w, 680)).Height(min(h, 400)).Fit(n.Contain)
						d.pictureMenu(ctx, &output.menu, picture, func() pictureSource {
							return pictureSource{name: "output", chat: d.captureChat, load: func() ([]byte, error) { return output.data, nil }}
						})
					} else if output.html != nil {
						d.chatHTML(ctx, nil, chatMarkdownPart{}, output.html, false)
					} else {
						n.Text(ctx, strings.TrimSuffix(output.text, "\n")).Selectable().Wrap().Font(d.theme.CodeFont).FontSize(d.theme.CodeFontSize)
					}
				})
			})
		}
	})
}
