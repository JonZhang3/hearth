package main

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/pdfviewer"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// A reserved origin lets WebView2 serve large generated documents as resource responses.
const filePreviewBaseURL = "https://hearth-preview.invalid/"

type filePDFState struct {
	result        *c.FileReadResult
	view          *mygo.WebView
	commands      []string
	evaluating    bool
	query         string
	failed, ready bool
	cancel        context.CancelFunc
}

func (v *fileView) closeFilePDF() {
	if v == nil {
		return
	}
	if v.pdf.cancel != nil {
		v.pdf.cancel()
	}
	if v.pdf.view != nil {
		v.pdf.view.Destroy()
	}
	v.pdf = filePDFState{}
}

// Apply toolbar actions to their original document in click order.
func (d *desktop) pdfCommand(state *filePDFState, script string) {
	state.commands = append(state.commands, script)
	if state.evaluating {
		return
	}
	state.evaluating = true
	view := state.view
	page := view.Page()
	go func() {
		for {
			var command string
			mygo.RunOnMain(func() {
				if state.view != view {
					return
				}
				if len(state.commands) == 0 {
					state.evaluating = false
					return
				}
				command, state.commands = state.commands[0], state.commands[1:]
			})
			if command == "" {
				return
			}
			_, _ = page.Eval(command)
		}
	}()
}

func (d *desktop) filePDF(ctx *n.Context, tab *c.FileTab, v *fileView) {
	state := &v.pdf
	if state.result != v.result {
		v.closeFilePDF()
		result := v.result
		state.result = result
		file := *tab
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		state.cancel = cancel
		message := d.tr.UserErrorsPreview()
		go func() {
			defer cancel()
			var data []byte
			var err error
			if file.ExternalPath != nil {
				err = d.client.Request(ctx, "nativeTerminal.link.preview", terminalFileRequest(&file), &data)
			} else {
				data, err = d.readWorkspacePreview(ctx, file.WorkspaceID, file.RelativePath, "application/pdf", 50<<20)
			}
			html := ""
			if err == nil {
				html = pdfviewer.Document(data, message)
			}
			mygo.RunOnMain(func() {
				if d.explorer.files[file.ID] != v || state.result != result {
					return
				}
				if err == nil {
					state.view, err = d.window.NewWebView(mygo.WebViewOptions{Page: mygo.PageOptions{Untrusted: true, Session: mygo.NewEphemeralSession()}})
					if err == nil {
						view := state.view
						view.Page().OnPageTitleUpdated(func(e *mygo.TitleEvent) {
							e.PreventDefault()
							if state.view != view {
								return
							}
							switch e.Title {
							case "hearth-pdf-ready":
								state.ready = true
							case "hearth-pdf-failed":
								state.failed = true
							default:
								return
							}
							d.window.Invalidate()
						})
						state.view.Page().LoadHTML(html, filePreviewBaseURL)
					}
				}
				state.failed = err != nil
				d.window.Invalidate()
			})
		}()
	}
	if state.failed {
		n.Text(ctx, d.tr.UserErrorsPreview())
		return
	}
	if state.view == nil {
		d.theme.Skeleton(ctx).Height(32).FillWidth()
		return
	}
	run := func(script string) { d.pdfCommand(state, script) }
	t := d.theme
	button := func(icon, label string) bool {
		control := t.Button(ctx.Key(icon), u.ButtonOptions{Label: label, Size: "icon-sm", Disabled: !state.ready, Variant: u.ButtonGhost, MutedForeground: true, Children: func() {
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
		if find && state.ready {
			query, _ := json.Marshal(state.query)
			run("window.reader?.find(" + string(query) + ")")
		}
		n.Box(ctx).Grow(1)
		if button("MinusSignIcon", d.tr.BrowserZoomOut()) {
			run("window.reader?.zoom(0.8)")
		}
		if button("Add01Icon", d.tr.BrowserZoomIn()) {
			run("window.reader?.zoom(1.25)")
		}
		n.Box(ctx).Width(1).Height(16).Margin(0, 5).Background(t.Tokens.Color("edge")).Shrink(0)
		widthLabel := "Fit width"
		if strings.HasPrefix(d.tr.Locale, "zh") {
			widthLabel = "适应宽度"
		}
		if button("ArrowLeftRightIcon", widthLabel) {
			run("window.reader?.width()")
		}
		if button("ShrinkIcon", d.tr.SimulatorFit()) {
			run("window.reader?.fit()")
		}
	})
	n.WebView(ctx.Key(tab.ID), state.view).Fill().MinWidth(0).MinHeight(0)
}
