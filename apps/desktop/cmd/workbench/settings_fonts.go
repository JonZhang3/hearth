package main

import (
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/design"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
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
	popover       u.MorphPopoverState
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
	const controlWidth float32 = 320
	root := n.Row(ctx).Width(controlWidth).MaxWidthPercent(100).MinWidth(0)
	state := n.Local(root, "picker", func() fontPickerState { return fontPickerState{} })
	t.SelectTrigger(ctx, root, u.SelectChoiceOptions{Label: label}, state.open)
	root.Role(n.RoleGroup).Width(controlWidth).NaturalHeight().MinHeight(32).Padding(1, 6, 1, 10).Gap(4).AlignItems(n.Start)
	root.Children(func() {
		n.Row(ctx).Wrap().AlignContent(n.Center).Grow(1).MinWidth(0).Gap(4).MinHeight(28).Role(n.RoleList).Label(label).Children(func() {
			if len(families) == 0 {
				n.Text(ctx, tr.SettingsFontFamiliesDefault()).Grow(1).MinWidth(0).SingleLine().PaddingStart(4).TextColor(t.Tokens.Color("muted-foreground")).Description(fallback)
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
		triggerCtx := ctx.Key("font-picker-trigger")
		triggerLabel := tr.SettingsFontFamiliesAddTo(label)
		anchor := t.Button(triggerCtx, u.ButtonOptions{Label: triggerLabel, Variant: u.ButtonGhost, Size: "icon-sm", Expanded: state.open, Popup: n.PopupDialog, Children: func() {
			n.Icon(triggerCtx, icons.Get("Add01Icon", false)).Size(16, 16)
		}}).Size(28, 28)
		if anchor.Clicked() {
			state.open = !state.open
			if state.open {
				anchor.Focus()
				state.query = ""
				d.loadSettingFonts(state)
			}
		}
		width, _ := ctx.Size()
		t.MorphPopover(ctx, &state.popover, anchor, &state.open, min(controlWidth, max(1, width-32)), triggerLabel, func() {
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
			choice := t.Command(ctx, &state.command, &state.query, items, u.CommandOptions{
				Label: tr.SettingsFontFamiliesSearch(), Placeholder: tr.SettingsFontFamiliesSearch(), Empty: tr.SettingsFontFamiliesEmpty(),
				Disabled: !state.open, PreserveFocus: !state.open, ListAtEdge: true, HideEmpty: state.loading, Transparent: true,
				EndContent: func() {
					label := tr.SettingsFontFamiliesRefresh()
					if state.loading {
						label = tr.SettingsFontFamiliesLoading()
					}
					refresh := d.settingButton(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-sm", Disabled: !state.open || state.loading, Children: func() {
						if state.loading {
							t.Spinner(ctx, label).Size(14, 14).AccessHidden(true)
							return
						}
						n.Icon(ctx, icons.Get("Refresh01Icon", false)).Size(16, 16).AccessHidden(true)
					}}).Size(28, 28).Shrink(0)
					if t.Tooltip(ctx, refresh, label).Clicked() {
						d.loadSettingFonts(state)
					}
				},
			})
			if state.open && choice != "" {
				change(design.NormalizeFontFamilies(append(families, choice)))
				state.open = false
				state.query = ""
				anchor.Focus()
			}
		}, u.MorphPopoverOptions{Radius: u.RadiusXL, CollisionPadding: 8, Unpadded: true})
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
