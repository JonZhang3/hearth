package main

import (
	"fmt"
	"path/filepath"

	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"

	"github.com/JonZhang3/hearth/apps/desktop/internal/editorappearance"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func (d *desktop) fileEditorTheme() *editor.Theme {
	p := d.theme.Tokens
	theme := &editor.Theme{
		Background: p.Color("background"), Text: p.Color("foreground"),
		LineNumber: p.Color("faint-foreground"), ActiveLineNumber: p.Color("foreground"),
		ActiveLine: p.Color("state-hover"), Selection: p.Color("selection"),
		InactiveSelection: p.Color("selection-inactive"), Cursor: p.Color("foreground"),
		Match:        p.Color("background").Mix(p.Color("warning"), .32),
		CurrentMatch: p.Color("background").Mix(p.Color("primary"), .48),
		Occurrence:   p.Color("state-selected"), MatchingBracket: p.Color("ring"),
		IndentGuide: p.Color("edge"), ActiveIndentGuide: p.Color("muted-foreground"),
		WrapGuide: p.Color("edge"), Whitespace: p.Color("faint-foreground"),
		Error: p.Color("destructive"), Warning: p.Color("warning"), Info: p.Color("primary"), Hint: p.Color("muted-foreground"),
		Added: p.Color("git-added"), Deleted: p.Color("git-deleted"), Modified: p.Color("git-modified"),
	}
	editorappearance.ApplySyntax(theme, d.theme.SyntaxTheme)
	return theme
}

// readOnlyEditorTheme is the file editor's theme for text that is only shown.
// The editor outlines the brackets around the caret even while no caret shows,
// which draws boxes in a text nobody can edit.
func (d *desktop) readOnlyEditorTheme() *editor.Theme {
	theme := d.fileEditorTheme()
	// The editor replaces the zero color with its default, so this one is
	// transparent without being zero.
	theme.MatchingBracket = n.RGBA(255, 255, 255, 0)
	return theme
}

func (d *desktop) fileFindBar(ctx *n.Context, bar n.Element, f *editor.FindBar, available float32) {
	t, tr := d.theme, d.tr
	width := float32(448)
	if available > 0 {
		width = max(120, min(width, available-42))
	}
	const actionsWidth = 180
	wide := width >= 360
	inlineOptions := width >= 220
	bar.Width(width).Padding(6).Background(t.Tokens.Color("popover")).Border(1, t.Tokens.Color("edge-strong")).Radius(u.RadiusLG)
	t.Tokens.Elevate(bar, "floating")
	button := func(key, label, glyph, icon string, checked *bool, disabled bool) bool {
		opt := u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-xs", Disabled: disabled, Children: func() {
			if icon != "" {
				n.Icon(ctx, icons.Get(icon, false)).Size(14, 14)
			} else {
				n.Text(ctx, glyph).FontSize(t.UIFontSize)
			}
		}}
		if checked != nil {
			opt.Variant, opt.Selected = u.ButtonToggle, *checked
		}
		control := t.Button(ctx.Key(key), opt).KeepFocus()
		clicked := t.Tooltip(ctx, control, label).Clicked()
		if clicked && checked != nil {
			*checked = !*checked
		}
		return clicked
	}
	options := func() {
		button("case", tr.EditorMatchCase(), "Aa", "", f.CaseSensitive(), false)
		button("word", tr.EditorWholeWord(), "ab", "", f.WholeWord(), false)
		button("regex", tr.EditorRegex(), ".*", "", f.Regexp(), false)
	}
	count, current := f.Matches()
	status := f.Status()
	if count > 0 && !f.MatchLimitReached() {
		status = tr.EditorMatches(fmt.Sprint(max(current+1, 1)), fmt.Sprint(count))
	} else if f.Err() != nil {
		status = "RE2 · " + status
	} else if *f.Query() != "" {
		status = tr.EditorNoResults()
	}
	statusText := func() n.Element {
		return n.Text(ctx.Key("status"), status).MinWidth(0).MaxLines(1).Ellipsis("…").
			FontSize(t.SmallFontSize()).FontFeatures("tnum").
			TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
	}
	preserveCase := func() {
		button("preserve-case", tr.EditorPreserveCase(), "AB", "", f.PreserveCase(), false)
	}
	replaceActions := func() {
		if button("replace", tr.EditorReplaceOne(), "↪", "", nil, count == 0) {
			f.Replace()
		}
		if button("replace-all", tr.EditorReplaceAll(), "", "ReplaceAllIcon", nil, count == 0 || f.MatchLimitReached()) {
			f.ReplaceAll()
		}
	}

	bar.Children(func() {
		grid := n.Grid(ctx).FillWidth().MinWidth(0).Gap(4).AlignItems(n.Center)
		if wide {
			grid.ColumnTracks(n.Fixed(24), n.Fr(1), n.Fixed(actionsWidth))
		} else {
			grid.ColumnTracks(n.Fixed(24), n.Fr(1))
		}
		grid.Children(func() {
			replacing := f.Replacing()
			disclosure, label, rows := "ArrowRight01Icon", tr.EditorShowReplace(), 1
			if replacing {
				disclosure, label, rows = "ArrowDown01Icon", tr.EditorHideReplace(), 2
			}
			n.Box(ctx.Key("disclosure")).ColumnStart(1).RowStart(1).RowSpan(rows).Children(func() {
				if button("expand", label, "", disclosure, nil, !f.CanReplace()) {
					f.SetReplacing(!replacing)
				}
			})

			// Both field frames occupy the same grid track. Options live inside
			// their frame so they cannot change the width of either field.
			invalid := f.Err() != nil
			t.InputGroup(ctx.Key("query"), u.InputGroupOptions{Label: tr.EditorFind(), Invalid: invalid}, func(g *u.InputGroupContent) {
				f.QueryInput(g.Input(f.Query(), u.FieldOptions{Label: tr.EditorFind(), Placeholder: tr.EditorFind()}))
				if inlineOptions {
					g.Addon(u.InlineEnd, options).Padding(0, 3).Gap(0)
				}
			}).ColumnStart(2).RowStart(1)
			if replacing {
				t.InputGroup(ctx.Key("replacement"), u.InputGroupOptions{Label: tr.EditorReplace()}, func(g *u.InputGroupContent) {
					f.ReplacementInput(g.Input(f.Replacement(), u.FieldOptions{Label: tr.EditorReplace(), Placeholder: tr.EditorReplace()}))
					if inlineOptions {
						g.Addon(u.InlineEnd, preserveCase).Padding(0, 3)
					}
				}).ColumnStart(2).RowStart(2)
			}

			actionsRow, actionsColumn := 1, 3
			if !wide {
				actionsRow, actionsColumn = rows+1, 1
			}
			if !inlineOptions {
				n.Row(ctx.Key("search-options")).ColumnStart(1).ColumnSpan(2).RowStart(actionsRow).
					AlignItems(n.Center).Children(options)
				actionsRow++
				if status != "" {
					statusText().ColumnStart(1).ColumnSpan(2).RowStart(actionsRow)
					actionsRow++
				}
			}
			actions := n.Row(ctx.Key("search-actions")).ColumnStart(actionsColumn).RowStart(actionsRow).
				MinWidth(0).AlignItems(n.Center).Justify(n.End)
			if !wide {
				actions.ColumnSpan(2)
			}
			actions.Children(func() {
				if inlineOptions {
					statusText().Width(0).Grow(1)
				}
				if button("prev", tr.EditorPreviousMatch(), "", "ArrowUp01Icon", nil, count == 0) {
					f.Previous()
				}
				if button("next", tr.EditorNextMatch(), "", "ArrowDown01Icon", nil, count == 0) {
					f.Next()
				}
				button("selection", tr.EditorFindInSelection(), "[ ]", "", f.InSelection(), false)
				if button("close", tr.EditorCloseFind(), "", "Cancel01Icon", nil, false) {
					f.Close()
				}
			})
			if replacing {
				replaceRow := 2
				if !wide {
					replaceRow = actionsRow + 1
				}
				row := n.Row(ctx.Key("replace-actions")).ColumnStart(actionsColumn).RowStart(replaceRow).AlignItems(n.Center)
				if !wide {
					row.ColumnSpan(2).Justify(n.End)
				}
				row.Children(func() {
					if !inlineOptions {
						preserveCase()
					}
					replaceActions()
				})
			}
		})
	})
}

func (d *desktop) fileSource(ctx *n.Context, tab *c.FileTab, v *fileView) {
	if tab.ExternalPath == nil {
		v.code.ContextMenu = func(menu *n.Menu) {
			menu.Separator()
			if menu.Item(d.tr.ChatComposerAddContext()).Chosen() {
				sel := v.code.Selection()
				b := v.code.Buffer
				line := b.Pos(sel.Start()).Line + 1
				name := tab.RelativePath
				if tab.Checkout != "" {
					// The agent works in the view's own Worktree.
					name = filepath.Join(d.chatWorktreePath(tab.Checkout), filepath.FromSlash(name))
				}
				d.requestChatContext(tab.WorktreeID, c.ChatFileContext{Kind: "file", Label: fmt.Sprintf("%s:%d", tab.RelativePath, line), Text: fmt.Sprintf("File: %s:%d-%d\n\n%s", name, line, b.Pos(sel.End()).Line+1, b.Slice(sel.Start(), sel.End()))})
			}
		}
	}
	input := editor.View(ctx.Key(tab.ID), v.code).Fill().MinWidth(0).MinHeight(0)
	if d.keymap.switcher.focusFile == tab.ID && !d.keymap.switcher.open {
		d.keymap.switcher.focusFile = ""
		input.Focus()
	}
	if bounds := input.Bounds(); bounds.W > 0 {
		v.editorWidth = bounds.W
	}
	if tab.ExternalPath != nil {
		return
	}
	if input.Focused() && !v.code.ReadOnly {
		d.keymap.editorFocusSeen = true
	}
	if input.Focused() && !d.settings.open {
		d.explorer.autoSave.rendered = v
	}
	d.captureFileEditorDraft(tab, v)
	if d.elementShortcut(input, shortcuts.FileSave) {
		d.saveFile(tab, v)
	}
}

// Capture the editor buffer before deciding whether a file can be closed.
func (d *desktop) captureFileEditorDraft(tab *c.FileTab, v *fileView) {
	if v == nil || v.code == nil || tab.ExternalPath != nil || v.code.Buffer.Version() == v.codeVersion {
		return
	}
	v.codeVersion = v.code.Buffer.Version()
	v.content = v.code.Buffer.String()
	d.persistFileDraft(tab, v)
	d.scheduleFileAutoSave(v)
}
