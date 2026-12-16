package main

import (
	"strconv"

	b "github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) browserFindBar(ctx *n.Context, page *browserPage) {
	t, tr := d.theme, d.tr
	label := tr.ShortcutCommand(string(shortcuts.BrowserFind))
	panel := n.Column(ctx.Key("browser-find")).Absolute().Top(8).Right(8).Width(360).MaxWidthPercent(96).MinWidth(0).ZIndex(30).
		Radius(u.RadiusLG).Border(1, t.Tokens.Color("edge-strong")).Background(t.Tokens.Color("popover")).
		TextColor(t.Tokens.Color("popover-foreground")).Role(n.RoleSearch).Label(label)
	t.Tokens.Elevate(panel, "floating")

	button := func(key, label, icon string, disabled bool) bool {
		control := t.Button(ctx.Key(key), u.ButtonOptions{
			Label: label, Variant: u.ButtonGhost, Size: "icon-sm", Disabled: disabled,
			Children: func() { n.Icon(ctx, icons.Get(icon, false)).Size(16, 16) },
		}).KeepFocus()
		return t.Tooltip(ctx, control, label).Clicked()
	}

	panel.Children(func() {
		var input n.Element
		closed := false
		n.Row(ctx.Key("query-row")).FillWidth().MinWidth(0).Padding(6, 8, 6, 0).Gap(4).AlignItems(n.Center).Children(func() {
			searchIcon := n.Box(ctx.Key("search-icon")).Size(32, 32).Shrink(0).Center().AccessHidden(true).
				TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
				n.Icon(ctx, icons.Get("Search01Icon", false)).Size(16, 16)
			})
			input = t.Input(ctx.Key("query"), &page.query, u.FieldOptions{Label: label, Placeholder: tr.EditorFind(), Bare: true}).
				Width(0).Grow(1).Padding(4, 0)
			if page.focusFind {
				input.Focus().SetTextSelection(0, len([]rune(page.query)))
				page.focusFind = false
			} else if searchIcon.Clicked() {
				input.Focus()
			}
			closed = button("close", tr.CommonClose(), "Cancel01Icon", false)
		})

		if closed || input.Focused() && !input.Composing() && ctx.Shortcut(0, n.KeyEscape) {
			page.closeFind()
			page.focusPage = page.page != nil
			return
		}

		page.query = truncateBrowserText(page.query, 2048)
		if page.page != nil && page.searched != page.query && !input.Composing() {
			page.findCount, page.findIndex = 0, 0
			page.searched = page.query
			page.selectFirstMatch = page.query != ""
			page.findPending = page.selectFirstMatch
			if page.query == "" {
				page.page.Send(b.StopFind, "", 0)
			} else {
				page.page.Send(b.Find, page.query, 0)
			}
		}
		if page.query == "" {
			return
		}

		n.Box(ctx.Key("divider")).FillWidth().Height(1).Background(t.Tokens.Color("edge"))
		n.Row(ctx.Key("results-row")).FillWidth().MinWidth(0).Padding(4, 8, 4, 0).Gap(4).AlignItems(n.Center).Children(func() {
			pending := page.findPending || page.query != page.searched
			disabled := page.page == nil || pending || page.findCount == 0 || input.Composing()
			previous := button("previous", tr.EditorPreviousMatch(), "ArrowUp01Icon", disabled)
			next := button("next", tr.EditorNextMatch(), "ArrowDown01Icon", disabled)
			if !disabled {
				switch {
				case previous || input.Focused() && ctx.Shortcut(n.Shift, n.KeyEnter):
					page.page.Send(b.Find, page.query, -1)
				case next || input.Submitted():
					page.page.Send(b.Find, page.query, 1)
				}
			}

			if pending {
				return
			}
			status := tr.EditorNoResults()
			if page.findCount > 0 {
				status = tr.BrowserFindMatches(strconv.Itoa(page.findIndex), strconv.Itoa(page.findCount))
			}
			n.Row(ctx.Key("results-status")).MinWidth(0).Grow(1).Justify(n.End).Padding(0, 4, 0, 0).Children(func() {
				n.Text(ctx, status).MinWidth(0).Wrap().Role(n.RoleStatus).FontFeatures("tnum").
					FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
			})
		})
	})
}
