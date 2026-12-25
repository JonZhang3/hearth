package main

import (
	"encoding/json"
	"net/url"

	b "github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	n "github.com/egoist/mygo/ui"
)

// browserDialog is the JavaScript dialog a page waits on.
type browserDialog struct {
	b.Dialog
	// input is the text entered into a prompt.
	input string
	// takeFocus moves the keyboard from the page or its toolbar to the dialog
	// once.
	takeFocus, focused bool
}

// newBrowserDialog reads a DialogChanged event, which is empty once the page no
// longer waits.
func newBrowserDialog(raw string) *browserDialog {
	var dialog browserDialog
	if raw == "" || json.Unmarshal([]byte(raw), &dialog.Dialog) != nil {
		return nil
	}
	dialog.input = dialog.Value
	return &dialog
}

// answerBrowserDialog lets the page continue and gives it the keyboard that the
// dialog took.
func (page *browserPage) answerBrowserDialog(accept bool) {
	dialog := page.dialog
	page.dialog = nil
	page.page.AnswerDialog(dialog.ID, accept, dialog.input)
	page.focusPage = dialog.focused
}

// browserDialogView covers the page alone. The rest of the window stays usable,
// so a page that keeps opening dialogs can always be closed.
func (d *desktop) browserDialogView(ctx *n.Context, page *browserPage) {
	t, tr, dialog := d.theme, d.tr, page.dialog
	title, message, accept, cancel := tr.BrowserDialogPageSays(), dialog.Message, tr.CommonConfirm(), tr.CommonCancel()
	if origin, err := url.Parse(dialog.Origin); err == nil && origin.Host != "" {
		title = tr.BrowserDialogSiteSays(origin.Host)
	}
	if dialog.Type == "beforeunload" {
		title, message, accept, cancel = tr.BrowserDialogLeaveTitle(), tr.BrowserDialogLeaveDescription(), tr.BrowserDialogLeave(), tr.BrowserDialogStay()
	}

	n.Column(ctx).Absolute().Fill().ZIndex(40).Padding(16).AlignItems(n.Center).Background(n.RGB(0, 0, 0).Alpha(.3)).Children(func() {
		card := n.Column(ctx.Key(dialog.ID)).FillWidth().MaxWidth(384).MinHeight(0).Padding(16).Gap(12).
			Radius(u.RadiusLG).Border(1, t.Tokens.Color("edge-strong")).Background(t.Tokens.Color("popover")).
			TextColor(t.Tokens.Color("popover-foreground")).Role(n.RoleAlertDialog).Label(title).Description(message)
		t.Tokens.Elevate(card, "floating")
		card.Children(func() {
			n.Text(ctx, title).FillWidth().Wrap().FontSize(t.UIFontSize).FontWeight(600)
			if message != "" {
				n.Scroll(ctx.Key("message")).FillWidth().MinHeight(0).MaxHeight(240).Children(func() {
					n.Text(ctx, message).FillWidth().Wrap().Selectable().FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground"))
				})
			}
			var focused, accepted, canceled bool
			var first n.Element
			if dialog.Type == "prompt" {
				first = t.Input(ctx.Key("input"), &dialog.input, u.FieldOptions{Label: title})
				focused, accepted = first.Focused(), first.Submitted()
			}
			n.Row(ctx.Key("actions")).FillWidth().Gap(8).Justify(n.End).Children(func() {
				if dialog.Type != "alert" {
					button := t.Button(ctx.Key("cancel"), u.ButtonOptions{Label: cancel, Variant: u.ButtonOutline})
					focused, canceled = focused || button.Focused(), button.Clicked()
				}
				button := t.Button(ctx.Key("accept"), u.ButtonOptions{Label: accept})
				focused, accepted = focused || button.Focused(), accepted || button.Clicked()
				if dialog.Type != "prompt" {
					first = button
				}
			})
			if dialog.takeFocus && !dialog.focused {
				dialog.focused = true
				first.Focus()
			}
			if focused && ctx.Shortcut(0, n.KeyEscape) {
				canceled = true
			}
			if accepted || canceled {
				page.answerBrowserDialog(accepted)
				d.window.Invalidate()
			}
		})
	})
}
