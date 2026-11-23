package main

import (
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/design"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type fontDrag struct {
	Code bool
	Name string
}
type fontPickerState struct {
	open, loading bool
	query         string
	fonts         []string
	generation    uint64
	command       u.CommandState
	grabbed       string
	target        int
}

// Font discovery is demand-driven and ordered fallbacks remain a single owned
// preference. Late discoveries cannot replace a newer refresh result.
func (d *desktop) loadSettingFonts(state *fontPickerState) {
	state.generation++
	generation := state.generation
	state.loading = true
	go func() {
		fonts := n.FontFamilies()
		names := make([]string, 0, len(fonts))
		for _, font := range fonts {
			names = append(names, font.Name)
		}
		mygo.RunOnMain(func() {
			if state.generation != generation {
				return
			}
			state.fonts = names
			state.loading = false
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}

func (d *desktop) settingFontFamily(ctx *n.Context, code bool, label string) {
	t, tr := d.theme, d.tr
	families := slices.Clone(d.preferences.Current.Typography.UIFamilies)
	fallback := design.DefaultUIFontFamily
	if code {
		families = slices.Clone(d.preferences.Current.Typography.CodeFamilies)
		fallback = design.DefaultCodeFontFamily
	}
	change := func(next []string) {
		d.preferences.Update(func(p *app.Preferences) {
			if code {
				p.Typography.CodeFamilies = next
			} else {
				p.Typography.UIFamilies = next
			}
		})
		ctx.Invalidate()
	}
	root := n.Row(ctx).Width(320).MinHeight(36).MinWidth(0).Padding(4).Gap(4).AlignItems(n.Start).Radius(u.RadiusLG).Border(1, t.Tokens.Color("border")).Background(t.Tokens.Color("background"))
	state := n.Local(root, "picker", func() fontPickerState { return fontPickerState{} })
	root.Children(func() {
		n.Row(ctx).Wrap().AlignContent(n.Center).Grow(1).MinWidth(0).Gap(4).MinHeight(28).Role(n.RoleList).Label(label).Children(func() {
			if len(families) == 0 {
				// Name the empty state instead of printing the raw CSS fallback stack;
				// the stack stays available to assistive technology.
				n.Text(ctx, tr.SettingsFontFamiliesDefault()).MinWidth(0).Grow(1).SingleLine().PaddingX(8).TextColor(t.Tokens.Color("muted-foreground")).Description(fallback)
			}
			for index, family := range families {
				chip := n.Row(ctx.Key(family)).MinWidth(0).MaxWidth(268).Gap(2).Padding(2, 4).Radius(u.RadiusMD).Background(t.Tokens.Color("well")).Role(n.RoleListItem).Label(family)
				if drag, ok := n.Drop[fontDrag](chip); ok && drag.Code == code {
					if from := slices.Index(families, drag.Name); from >= 0 && from != index {
						change(moveFont(families, from, index))
					}
				}
				if drag, over := n.DragOver[fontDrag](chip); over && drag.Code == code {
					chip.Background(t.Tokens.Color("state-hover"))
				}
				chip.Children(func() {
					handle := t.Button(ctx, u.ButtonOptions{Label: tr.SettingsFontFamiliesReorder(family), Variant: u.ButtonGhost, Size: "icon-sm", Children: func() { n.Icon(ctx, icons.Get("DragDropVerticalIcon", false)).Size(12, 12) }}).Size(20, 24).Drag(fontDrag{code, family}).Description(tr.SettingsFontFamiliesKeyboardInstructions())
					if handle.Shortcut(0, n.KeySpace) || handle.Shortcut(0, n.KeyEnter) {
						if state.grabbed == family {
							change(moveFont(families, index, state.target))
							state.grabbed = ""
							ctx.Announce(tr.SettingsFontFamiliesDragEnd(family))
						} else {
							state.grabbed = family
							state.target = index
							ctx.Announce(tr.SettingsFontFamiliesDragStart(family))
						}
					}
					if state.grabbed == family {
						handle.Background(t.Tokens.Color("state-selected"))
						if handle.Shortcut(0, n.KeyEscape) {
							state.grabbed = ""
							ctx.Announce(tr.SettingsFontFamiliesDragCancel())
						}
						if handle.Shortcut(0, n.KeyLeft) || handle.Shortcut(0, n.KeyUp) {
							state.target = max(0, state.target-1)
						}
						if handle.Shortcut(0, n.KeyRight) || handle.Shortcut(0, n.KeyDown) {
							state.target = min(len(families)-1, state.target+1)
						}
					}
					n.Text(ctx, family).MinWidth(0).SingleLine().Unselectable()
					if d.settingButton(ctx, u.ButtonOptions{Label: tr.SettingsFontFamiliesRemove(family), Variant: u.ButtonGhost, Size: "icon-sm", Children: func() { n.Icon(ctx, icons.Get("Cancel01Icon", false)).Size(12, 12) }}).Size(20, 24).Clicked() {
						change(slices.Delete(slices.Clone(families), index, index+1))
					}
				})
			}
		})
		anchor := t.Button(ctx, u.ButtonOptions{Label: tr.SettingsFontFamiliesAddTo(label), Variant: u.ButtonGhost, Size: "icon-sm", Expanded: state.open, Popup: n.PopupDialog, Children: func() { n.Icon(ctx, icons.Get("Add01Icon", false)).Size(16, 16) }}).Size(28, 28)
		if anchor.Clicked() {
			state.open = !state.open
			if state.open {
				anchor.Focus()
				state.query = ""
				d.loadSettingFonts(state)
			}
		}
		n.PopoverBase(ctx, anchor, &state.open, func(panel n.Element) {
			width, _ := ctx.Size()
			panel.Width(min(float32(320), width-32)).Padding(0).Radius(u.RadiusXL).Background(t.Tokens.Color("popover")).Border(1, t.Tokens.Color("edge"))
			t.Tokens.Elevate(panel, "overlay")
			selected := map[string]bool{}
			for _, name := range families {
				selected[strings.ToLower(name)] = true
			}
			items := []u.CommandItem{}
			manual := design.NormalizeFontFamilies([]string{state.query})
			known := false
			for _, name := range state.fonts {
				if strings.EqualFold(name, state.query) {
					known = true
				}
			}
			if len(manual) > 0 && !known && !selected[strings.ToLower(manual[0])] {
				items = append(items, u.CommandItem{ID: manual[0], Value: manual[0], Label: tr.SettingsFontFamiliesAddName(manual[0])})
			}
			for _, name := range state.fonts {
				items = append(items, u.CommandItem{ID: name, Value: name, Label: name, Disabled: selected[strings.ToLower(name)]})
			}
			choice := t.Command(ctx, &state.command, &state.query, items, u.CommandOptions{Label: tr.SettingsFontFamiliesSearch(), Placeholder: tr.SettingsFontFamiliesSearch(), Empty: tr.SettingsFontFamiliesEmpty(), BeforeList: func() {
				n.Row(ctx).FillWidth().Padding(8, 12).Gap(8).AlignItems(n.Center).Children(func() {
					text := tr.SettingsFontFamiliesSystemFonts()
					if state.loading {
						text = tr.SettingsFontFamiliesLoading()
					}
					n.Text(ctx, text).Grow(1).TextColor(t.Tokens.Color("muted-foreground"))
					label := tr.SettingsFontFamiliesRefresh()
					refresh := d.settingButton(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-sm", Disabled: state.loading, Children: func() {
						n.Icon(ctx, icons.Get("Refresh01Icon", false)).Size(16, 16).AccessHidden(true)
					}})
					if t.Tooltip(ctx, refresh, label).Clicked() {
						d.loadSettingFonts(state)
					}
				})
			}})
			if choice != "" {
				change(design.NormalizeFontFamilies(append(families, choice)))
				state.open = false
				state.query = ""
				anchor.Focus()
			}
		})
		if len(families) > 0 {
			if d.settingButton(ctx, u.ButtonOptions{Label: tr.SettingsFontFamiliesReset(), Variant: u.ButtonGhost, Size: "icon-sm", Children: func() { n.Icon(ctx, icons.Get("ReloadIcon", false)).Size(16, 16) }}).Size(28, 28).Clicked() {
				change([]string{})
			}
		}
	})
}

func moveFont(families []string, from, to int) []string {
	next := slices.Clone(families)
	value := next[from]
	next = slices.Delete(next, from, from+1)
	return slices.Insert(next, to, value)
}
