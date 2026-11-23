package main

import (
	"fmt"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	n "github.com/egoist/mygo/ui"
)

// findBarAction is what the user asked a content find bar to do this frame.
type findBarAction int

const (
	findNone findBarAction = iota
	findPrevious
	findNext
	findClose
)

// contentFindBar is the original ContentFindBar shared by Browser and
// Terminal: each surface owns its search engine. update runs once the query
// field exists, so it can wait out an input method's composition, and
// returns the match counter text and whether stepping is unavailable.
func (d *desktop) contentFindBar(ctx *n.Context, key string, query *string, focus *bool, update func(input n.Element) (count string, disabled bool)) findBarAction {
	t, tr := d.theme, d.tr
	panel := n.Row(ctx.Key(key)).Absolute().Top(8).Right(8).Width(448).MaxWidthPercent(98).ZIndex(30).
		Padding(6).Gap(4).AlignItems(n.Center).Radius(u.RadiusLG).Border(1, t.Tokens.Color("edge")).
		Background(t.Tokens.Color("popover")).TextColor(t.Tokens.Color("popover-foreground")).Role(n.RoleSearch).Label(tr.EditorFind())
	t.Tokens.Elevate(panel, "overlay")
	action := findNone
	panel.Children(func() {
		var input n.Element
		t.InputGroup(ctx.Key("field"), u.InputGroupOptions{Label: tr.EditorFind()}, func(group *u.InputGroupContent) {
			input = group.Input(query, u.FieldOptions{Label: tr.EditorFind(), Placeholder: tr.EditorFind()})
			if *focus {
				input.Focus().SetTextSelection(0, len([]rune(*query)))
				*focus = false
			}
		}).Width(0).Grow(1)
		*query = truncateBrowserText(*query, 2048)
		count, disabled := update(input)
		n.Text(ctx, count).Width(56).TextAlign(n.Center).FontFeatures("tnum").FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
		previous := input.Focused() && ctx.Shortcut(n.Shift, n.KeyEnter)
		if (d.browserButton(ctx, tr.EditorPreviousMatch(), "ArrowUp01Icon", disabled) || previous) && !disabled {
			action = findPrevious
		}
		if (d.browserButton(ctx, tr.EditorNextMatch(), "ArrowDown01Icon", disabled) || input.Submitted() && !previous) && !disabled {
			action = findNext
		}
		if d.browserButton(ctx, tr.CommonClose(), "Cancel01Icon", false) || input.Focused() && ctx.Shortcut(0, n.KeyEscape) {
			action = findClose
		}
	})
	return action
}

// terminalFindBar drives the terminal's own search: Enter and Shift+Enter
// step, and closing ends the search and returns the focus to the shell.
func (d *desktop) terminalFindBar(ctx *n.Context, view *desktopTerminal) {
	action := d.contentFindBar(ctx, "terminal-find", &view.query, &view.focusFind, func(input n.Element) (string, bool) {
		if view.term != nil && view.searched != view.query && !input.Composing() {
			view.searched = view.query
			view.term.Search(view.query)
		}
		status := view.term.SearchStatus()
		if status.Searching {
			// The terminal searches its scrollback across frames; refresh the counter.
			ctx.After(100 * time.Millisecond)
		}
		if view.query == "" {
			return "", true
		}
		return fmt.Sprintf("%d/%d", status.Selected, status.Total), status.Total == 0
	})
	switch action {
	case findPrevious:
		view.term.SearchPrevious()
	case findNext:
		view.term.SearchNext()
	case findClose:
		view.find, view.query, view.searched, view.refocus = false, "", "", true
		view.term.EndSearch()
	}
}
