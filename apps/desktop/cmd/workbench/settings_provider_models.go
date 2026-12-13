package main

import (
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

// Keep discovered neighbors together while retaining custom order for known IDs.
func orderedProviderModels(models []c.ProviderModel, preference app.ProviderModelPreference, showHidden bool) []c.ProviderModel {
	ranks := make(map[string]int, len(preference.Ordered))
	for i, id := range preference.Ordered {
		ranks[id] = i
	}
	available, ordered := []c.ProviderModel{}, []c.ProviderModel{}
	for _, model := range models {
		if model.Availability != "unavailable" && (showHidden || !slices.Contains(preference.Hidden, model.ID)) {
			available = append(available, model)
			if _, known := ranks[model.ID]; known {
				ordered = append(ordered, model)
			}
		}
	}
	slices.SortStableFunc(ordered, func(a, b c.ProviderModel) int { return ranks[a.ID] - ranks[b.ID] })
	for i, model := range available {
		if _, exists := ranks[model.ID]; exists {
			continue
		}
		index := len(ordered)
		for _, candidate := range available[i+1:] {
			if rank := slices.IndexFunc(ordered, func(m c.ProviderModel) bool { return m.ID == candidate.ID }); rank >= 0 {
				index = rank
				break
			}
		}
		ordered = slices.Insert(ordered, index, model)
	}
	return ordered
}

func (d *desktop) updateModelPreference(instance string, update func(*app.ProviderModelPreference)) {
	d.preferences.Update(func(p *app.Preferences) {
		if p.ProviderModels == nil {
			p.ProviderModels = make(map[string]app.ProviderModelPreference)
		}
		value := p.ProviderModels[instance]
		update(&value)
		p.ProviderModels[instance] = value
	})
	d.window.Invalidate()
}

func (d *desktop) reorderProviderModel(instance string, visible []c.ProviderModel, moved string, target int) {
	order := make([]string, 0, len(visible))
	for _, model := range visible {
		order = append(order, model.ID)
	}
	before := slices.Clone(order)
	i := slices.Index(order, moved)
	if i < 0 || target < 0 || target >= len(order) || i == target {
		return
	}
	order = slices.Insert(slices.Delete(order, i, i+1), target, moved)
	d.updateModelPreference(instance, func(p *app.ProviderModelPreference) {
		for _, id := range p.Ordered {
			if !slices.Contains(before, id) {
				order = append(order, id)
			}
		}
		p.Ordered = order
	})
}

type providerModelDrag struct{ instance, model string }

func (d *desktop) settingsProviderModels(ctx *n.Context, entry c.ProviderSettingsEntry, card *providerSettingsCard, width float32) {
	instance, tr, t := entry.Config.InstanceID, d.tr, d.theme
	preference := d.preferences.Current.ProviderModels[instance]
	var catalog []c.ProviderModel
	if entry.Snapshot != nil {
		catalog = entry.Snapshot.Models
	}
	available := orderedProviderModels(catalog, preference, true)
	visible := orderedProviderModels(catalog, preference, false)
	hidden := make([]c.ProviderModel, 0, len(available)-len(visible))
	for _, model := range available {
		if slices.Contains(preference.Hidden, model.ID) {
			hidden = append(hidden, model)
		}
	}
	count := tr.ProviderModelsAvailable(len(available))
	if entry.Snapshot != nil && entry.Snapshot.ModelsStale != nil && *entry.Snapshot.ModelsStale && len(available) > 0 {
		count = tr.ProviderModelsCachedCount(len(available))
	}
	section := d.providerSettingsDescribedSection(ctx.Key("catalog"), tr.SettingsProvidersModels(), count, func() {
		if len(available) == 0 {
			n.Text(ctx, tr.SettingsProvidersNoModels()).Padding(14, 16).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
			return
		}
		rows := len(visible)
		if len(hidden) > 0 {
			rows++
		}
		if card.showHiddenModels {
			rows += len(hidden)
		}
		const rowHeight = 44
		// Rows span the panel and keep their own padding, divided like the
		// Agent list.
		n.List(ctx, &card.modelsList, rows).FillWidth().Height(float32(min(rows, 8) * rowHeight)).Role(n.RoleList).Label(tr.SettingsProvidersModels()).
			ItemKey(func(i int) any {
				switch {
				case i < len(visible):
					return visible[i].ID
				case i == len(visible):
					return struct{}{}
				default:
					return hidden[i-len(visible)-1].ID
				}
			}).Rows(func(item n.ListRow) {
			i := item.Index
			n.Column(ctx).FillWidth().Height(rowHeight).MinWidth(0).Children(func() {
				if i > 0 {
					d.providerSettingsDivider(ctx)
				}
				row := n.Row(ctx).FillWidth().Grow(1).MinWidth(0).PaddingX(16).Gap(6).AlignItems(n.Center)
				if i == len(visible) {
					label := tr.ProviderModelsHidden(len(hidden))
					row.Role(n.RoleButton).Label(label).Focusable().Expanded(card.showHiddenModels).Cursor(t.ActionCursor(false))
					if row.Hovered() {
						row.Background(t.Tokens.Color("state-hover"))
					}
					row.Children(func() {
						n.Text(ctx, label).Grow(1).MinWidth(0).SingleLine()
						glyph := n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("muted-foreground")).AccessHidden(true)
						var angle float32
						if card.showHiddenModels {
							angle = 180
						}
						glyph.Rotate(glyph.AnimateTo("angle", angle, t.Tokens.Animation("motion-base", "easing-standard")))
					})
					if row.Clicked() || row.Focused() && (row.Shortcut(0, n.KeyEnter) || row.Shortcut(0, n.KeySpace)) {
						card.showHiddenModels = !card.showHiddenModels
					}
					return
				}
				isHidden := i > len(visible)
				var model c.ProviderModel
				if isHidden {
					model = hidden[i-len(visible)-1]
					row.Background(t.Tokens.Color("well"))
				} else {
					model = visible[i]
				}
				if row.Hovered() {
					row.Background(t.Tokens.Color("state-hover"))
				}
				if !isHidden {
					if data, over := n.DragOver[providerModelDrag](row); over && data.instance == instance && data.model != model.ID {
						row.Background(t.Tokens.Color("state-selected"))
					}
					if data, drop := n.Drop[providerModelDrag](row); drop && data.instance == instance {
						d.reorderProviderModel(instance, visible, data.model, i)
					}
				}
				row.Children(func() {
					n.Row(ctx).Grow(1).MinWidth(0).AlignItems(n.Center).Gap(4).Children(func() {
						n.Text(ctx, model.Name).MinWidth(0).SingleLine()
						information := d.settingButton(ctx, u.ButtonOptions{Label: tr.ProviderModelsDetails(), Variant: u.ButtonGhost, Size: "icon", Children: func() {
							n.Icon(ctx, icons.Get("InformationCircleIcon", false)).Size(14, 14).AccessHidden(true)
						}}).TextColor(t.Tokens.Color("muted-foreground"))
						d.providerModelTooltip(ctx, information, model)
					})
					if !isHidden {
						label := tr.ProviderModelsReorder()
						handle := d.settingButton(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonToggle, Size: "icon", Selected: card.sortModel == model.ID, Children: func() {
							n.Icon(ctx, icons.Get("DragDropVerticalIcon", false)).Size(16, 16).AccessHidden(true)
						}}).Drag(providerModelDrag{instance, model.ID})
						bounds := row.Bounds()
						handle.DragPreview(bounds, func(p *n.Painter, preview n.Rect) {
							// Reordering is vertical, so the preview stays aligned with the list.
							preview.X = bounds.X
							d.drawProviderModelDragPreview(p, preview, model.Name)
						})
						if handle.Clicked() || handle.Focused() && handle.Shortcut(0, n.KeySpace) {
							if card.sortModel == model.ID {
								card.sortModel = ""
							} else {
								card.sortModel = model.ID
								handle.Focus()
							}
						}
						t.Tooltip(ctx, handle, label)
						if card.sortModel == model.ID && handle.Focused() {
							switch {
							case handle.Shortcut(0, n.KeyEscape), handle.Shortcut(0, n.KeyEnter):
								card.sortModel = ""
							case handle.Shortcut(0, n.KeyUp):
								d.reorderProviderModel(instance, visible, model.ID, i-1)
							case handle.Shortcut(0, n.KeyDown):
								d.reorderProviderModel(instance, visible, model.ID, i+1)
							}
						}
					}
					label, icon := tr.SettingsProvidersHide(), "ViewOffIcon"
					if isHidden {
						label, icon = tr.ProviderModelsShow(), "ViewIcon"
					}
					button := d.settingButton(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon", Children: func() {
						n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).AccessHidden(true)
					}})
					if t.Tooltip(ctx, button, label).Clicked() {
						d.updateModelPreference(instance, func(p *app.ProviderModelPreference) {
							if !isHidden {
								p.Hidden = append(p.Hidden, model.ID)
								return
							}
							p.Hidden = slices.DeleteFunc(slices.Clone(p.Hidden), func(id string) bool { return id == model.ID })
							ordered := make([]string, 0, len(p.Ordered)+1)
							for _, m := range visible {
								ordered = append(ordered, m.ID)
							}
							ordered = append(ordered, model.ID)
							for _, id := range p.Ordered {
								if !slices.Contains(ordered, id) {
									ordered = append(ordered, id)
								}
							}
							p.Ordered = ordered
						})
					}
				})
			})
		})
	}).TabStop(false)
	if d.settings.reveal == "provider-"+instance+"-models" {
		section.Focus().ScrollIntoView(n.ScrollIntoViewOptions{Block: n.ScrollCenter})
		d.settings.reveal = ""
	}
}

func (d *desktop) providerModelTooltip(ctx *n.Context, anchor n.Element, model c.ProviderModel) {
	t, tr := d.theme, d.tr
	fields := [][2]string{
		{tr.SettingsProvidersModelId(), model.ID},
		{tr.ProviderModelsReasoningEfforts(), strings.Join(model.ReasoningEfforts, ", ")},
		{tr.ProviderModelsDefaultEffort(), model.DefaultReasoningEffort},
		{tr.ProviderModelsServiceTiers(), strings.Join(model.ServiceTiers, ", ")},
		{tr.ProviderModelsDefaultTier(), model.DefaultServiceTier},
	}
	if model.IsDefault {
		fields = slices.Insert(fields, 1, [2]string{tr.ProviderModelsDefaultModel(), tr.ProviderModelsYes()})
	}
	fields = slices.DeleteFunc(fields, func(field [2]string) bool { return field[1] == "" })
	description := make([]string, 0, len(fields))
	for _, field := range fields {
		description = append(description, field[0]+": "+field[1])
	}
	const maxWidth = 288
	options := u.TooltipOptions{Side: n.AnchorTop, MaxWidth: maxWidth}
	if len(fields) == 0 {
		description = append(description, tr.ProviderModelsNoMetadata())
	}
	t.TooltipContent(ctx, anchor, strings.Join(description, "\n"), options, func() {
		// Each field sizes its label independently, like the original definition list.
		const gap = 8
		const maxContentWidth = maxWidth - 24 // shared tooltip border and horizontal padding
		measure := func(value string) float32 {
			w, _ := ctx.MeasureText(0, n.Span{Text: value, Font: t.UIFont, Size: t.UIFontSize, Weight: 400})
			return w
		}
		var contentWidth float32
		for _, field := range fields {
			contentWidth = max(contentWidth, measure(field[0])+gap+measure(field[1]))
		}
		n.Column(ctx).FontSize(t.UIFontSize).FontWeight(400).FixedLineHeight(t.UIFontSize * 1.5).Gap(4).Children(func() {
			if len(fields) == 0 {
				n.Text(ctx, description[0])
				return
			}
			labelColor := t.Tokens.Color("muted-foreground")
			for _, field := range fields {
				n.Row(ctx).Width(min(contentWidth, maxContentWidth)).MaxWidthPercent(100).Gap(gap).AlignItems(n.Start).Children(func() {
					n.Text(ctx, field[0]).MaxWidthPercent(55).TextColor(labelColor)
					n.Text(ctx, field[1]).Grow(1).MinWidth(0).TextAlign(n.End)
				})
			}
		})
	})
}

func (d *desktop) drawProviderModelDragPreview(p *n.Painter, bounds n.Rect, name string) {
	t := d.theme
	p.Fill(bounds, t.Tokens.Color("popover"), 8)
	p.Stroke(bounds, t.Tokens.Color("edge"), 8, 1)

	const iconSize = 16
	const inset = 8
	iconX := bounds.X + bounds.W - inset - iconSize
	iconY := bounds.Y + (bounds.H-iconSize)/2
	p.Icon(icons.Get("DragDropVerticalIcon", false), n.Rect{X: iconX, Y: iconY, W: iconSize, H: iconSize}, t.Tokens.Color("muted-foreground"))

	textX := bounds.X + inset
	textWidth := iconX - inset - textX
	if textWidth <= 0 {
		return
	}
	label := n.Span{Text: name, Font: t.UIFont, Size: t.UIFontSize, Color: t.Tokens.Color("popover-foreground")}
	_, height := p.MeasureText(0, label)
	p.Clip(n.Rect{X: textX, Y: bounds.Y, W: textWidth, H: bounds.H}, 0, func() {
		p.RichText(textX, bounds.Y+(bounds.H-height)/2, 0, label)
	})
}
