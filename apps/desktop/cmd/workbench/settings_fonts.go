package main

import (
	"math"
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
	widths        map[string]float32
}

const (
	fontChipHeight float32 = 24
	fontChipGap    float32 = 4
	fontListInset  float32 = 4
)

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
	// Only the buttons inside act on a click, so hover changes the edge alone:
	// the hover fill would also hide the chips, whose fill is nearly the same.
	t.SelectTrigger(ctx, root, u.SelectChoiceOptions{Label: label, HoverFill: t.Tokens.Color("raised")}, state.open)
	root.Role(n.RoleGroup).Width(controlWidth).NaturalHeight().MinHeight(32).Padding(1, 6, 1, 10).Gap(4).AlignItems(n.Start)
	if state.widths == nil {
		state.widths = make(map[string]float32)
	}
	root.Children(func() {
		// The inset centers the first line of chips on the 32px buttons beside
		// the list, however many lines the chips wrap onto.
		list := n.Row(ctx).Wrap().AlignContent(n.Center).Grow(1).MinWidth(0).Gap(fontChipGap).MinHeight(32).Padding(fontListInset, 0).Role(n.RoleList).Label(label)
		arranged, dropped := arrangeFonts(root, list, state.widths, families, code)
		if dropped {
			change(arranged)
		}
		families = arranged
		slide := t.Tokens.Animation("motion-slow", "easing-standard")
		list.Children(func() {
			if len(families) == 0 {
				n.Text(ctx, tr.SettingsFontFamiliesDefault()).Grow(1).MinWidth(0).SingleLine().PaddingStart(4).TextColor(t.Tokens.Color("muted-foreground")).Description(fallback)
			}
			for index, family := range families {
				chip := n.Row(ctx.Key(family)).MinWidth(0).MaxWidth(268).Height(fontChipHeight).Radius(u.RadiusSM).Background(t.Tokens.Color("well")).Role(n.RoleListItem).Label(family)
				// Chips slide to their new places as one is dragged past them.
				chip.Transition(n.ElementTransition{Position: true, Animation: &slide})
				bounds := chip.Bounds()
				state.widths[family] = bounds.W
				chip.Children(func() {
					handle := t.Button(ctx, u.ButtonOptions{Label: tr.SettingsFontFamiliesReorder(family), Variant: u.ButtonGhost, Size: "icon-xs", Children: func() { n.Icon(ctx, icons.Get("DragDropVerticalIcon", false)).Size(12, 12) }}).Radius(u.RadiusSM).Drag(fontDrag{code, family}).Description(tr.SettingsFontFamiliesKeyboardInstructions())
					u.DragCursor(handle)
					handle.DragPreview(bounds, func(p *n.Painter, preview n.Rect) { d.drawFontDragPreview(p, preview, family) })
					if handle.Dragging() {
						chip.Opacity(.4)
					}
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
					n.Text(ctx, family).MinWidth(0).SingleLine().FontSize(t.UIFontSize - 1.2).Unselectable()
					if d.settingButton(ctx, u.ButtonOptions{Label: tr.SettingsFontFamiliesRemove(family), Variant: u.ButtonGhost, Size: "icon-xs", Children: func() { n.Icon(ctx, icons.Get("Cancel01Icon", false)).Size(12, 12) }}).Radius(u.RadiusSM).Clicked() {
						change(slices.Delete(slices.Clone(families), index, index+1))
					}
				})
			}
		})
		triggerCtx := ctx.Key("font-picker-trigger")
		triggerLabel := tr.SettingsFontFamiliesAddTo(label)
		anchor := t.Button(triggerCtx, u.ButtonOptions{Label: triggerLabel, Variant: u.ButtonGhost, Size: "icon", Expanded: state.open, Popup: n.PopupDialog, Children: func() {
			n.Icon(triggerCtx, icons.Get("Add01Icon", false)).Size(16, 16)
		}})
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
					refresh := d.settingButton(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon", Disabled: !state.open || state.loading, Children: func() {
						t.RefreshIcon(ctx, state.loading)
					}}).Busy(state.loading).Shrink(0)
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
			if d.settingButton(ctx, u.ButtonOptions{Label: tr.SettingsFontFamiliesReset(), Variant: u.ButtonGhost, Size: "icon", Children: func() { n.Icon(ctx, icons.Get("ReloadIcon", false)).Size(16, 16) }}).Clicked() {
				change([]string{})
			}
		}
	})
}

// arrangeFonts is the order the chips show in: with the font being dragged
// over field where letting go would put it. It reports whether it was let go.
func arrangeFonts(field, list n.Element, widths map[string]float32, families []string, code bool) ([]string, bool) {
	drag, over := n.DragOver[fontDrag](field)
	dropped, drop := n.Drop[fontDrag](field)
	if drop {
		drag = dropped
	}
	from := slices.Index(families, drag.Name)
	if !over && !drop || drag.Code != code || from < 0 {
		return families, false
	}
	sizes := make([]float32, len(families))
	for i, family := range families {
		sizes[i] = widths[family]
	}
	bounds := list.Bounds()
	x, y, _ := field.PointerPosition()
	x, y = field.LocalToWindow(x, y)
	// The pointer holds the chip by the handle at its start.
	x += (sizes[from] - fontChipHeight) / 2
	to := fontSlot(sizes, bounds.W, from, x-bounds.X, y-bounds.Y-fontListInset)
	if to == from {
		return families, false
	}
	return moveFont(families, from, to), drop
}

// fontSlot is the place whose chip would be centered nearest to x, y in a list
// width wide, if the chip at from were there. It does not depend on where the
// chips are now, so making room never changes it.
func fontSlot(widths []float32, width float32, from int, x, y float32) int {
	slot, nearest := from, float32(math.MaxFloat32)
	order := make([]int, len(widths))
	for i := range order {
		order[i] = i
	}
	for to := range widths {
		places := slices.Insert(slices.Delete(slices.Clone(order), from, from+1), to, from)
		var left, top float32
		for _, i := range places {
			if left > 0 && left+widths[i] > width+.5 {
				left, top = 0, top+fontChipHeight+fontChipGap
			}
			if i == from {
				dx, dy := left+widths[i]/2-x, top+fontChipHeight/2-y
				if distance := dx*dx + dy*dy; distance < nearest {
					slot, nearest = to, distance
				}
				break
			}
			left += widths[i] + fontChipGap
		}
	}
	return slot
}

// drawFontDragPreview draws the chip being dragged, lifted off the field.
func (d *desktop) drawFontDragPreview(p *n.Painter, bounds n.Rect, family string) {
	t := d.theme
	p.Shadow(bounds, u.RadiusSM, 0, 4, 12, 0, n.RGBA(0, 0, 0, 0.2))
	p.Fill(bounds, t.Tokens.Color("popover"), u.RadiusSM)
	p.Stroke(bounds, t.Tokens.Color("edge-strong"), u.RadiusSM, 1)
	const iconSize = 12
	const inset = (fontChipHeight - iconSize) / 2
	icon := func(name string, x float32) {
		p.Icon(icons.Get(name, false), n.Rect{X: x, Y: bounds.Y + inset, W: iconSize, H: iconSize}, t.Tokens.Color("popover-foreground"))
	}
	icon("DragDropVerticalIcon", bounds.X+inset)
	icon("Cancel01Icon", bounds.X+bounds.W-inset-iconSize)
	label := n.Span{Text: family, Font: t.UIFont, Size: t.UIFontSize - 1.2, Color: t.Tokens.Color("popover-foreground")}
	_, height := p.MeasureText(0, label)
	text := n.Rect{X: bounds.X + fontChipHeight, Y: bounds.Y, W: bounds.W - 2*fontChipHeight, H: bounds.H}
	p.Clip(text, 0, func() {
		p.RichText(text.X, text.Y+(text.H-height)/2, 0, label)
	})
}

func moveFont(families []string, from, to int) []string {
	next := slices.Clone(families)
	value := next[from]
	next = slices.Delete(next, from, from+1)
	return slices.Insert(next, to, value)
}
