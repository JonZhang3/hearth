package ui

import (
	"slices"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	n "github.com/egoist/mygo/ui"
)

type toastMessageLayer struct {
	record        ToastRecord
	born, leaving time.Time
	initial       bool
}
type toastCard struct {
	record   ToastRecord
	exiting  time.Time
	size     n.Rect
	initial  bool
	messages []toastMessageLayer
}
type ToasterState struct {
	cards                map[string]*toastCard
	order                []string
	expanded, wasFocused bool
	previous             n.FocusBookmark
}
type ToasterOptions struct {
	Label, CloseLabel string
	SafeTop           float32
}

// Toaster follows the active presenting window without restarting the store's
// lifetimes. Call after ordinary application content and its modal portals.
func (t *Theme) Toaster(ctx *n.Context, store *ToastStore, state *ToasterState, o ToasterOptions) {
	if store == nil || !store.present(state, ctx.WindowActive()) {
		return
	}
	if o.Label == "" {
		o.Label = "Notifications"
	}
	if o.CloseLabel == "" {
		o.CloseLabel = "Dismiss notification"
	}
	if state.cards == nil {
		state.cards = map[string]*toastCard{}
	}
	records := store.Snapshot()
	visible := records[:min(3, len(records))]
	for _, card := range state.cards {
		if card.exiting.IsZero() && !slices.ContainsFunc(visible, func(r ToastRecord) bool { return r.ID == card.record.ID }) {
			card.exiting = ctx.Now()
		}
	}
	order := []string{}
	for _, record := range visible {
		card := state.cards[record.ID]
		if card == nil {
			card = &toastCard{record: record}
			state.cards[record.ID] = card
		}
		card.record, card.exiting = record, time.Time{}
		order = append(order, record.ID)
	}
	for _, id := range state.order {
		card := state.cards[id]
		if card == nil || card.exiting.IsZero() {
			continue
		}
		if ctx.Preferences().ReduceMotion || ctx.Now().Sub(card.exiting) >= 100*time.Millisecond {
			delete(state.cards, id)
		} else {
			order = append(order, id)
		}
	}
	state.order = order
	if len(order) == 0 {
		store.SetPaused(false)
		if state.wasFocused && !ctx.SaveFocus().Live(ctx) {
			state.previous.Restore(ctx)
		}
		if ctx.SaveFocus().Live(ctx) {
			state.previous = ctx.SaveFocus()
		}
		state.wasFocused, state.expanded = false, false
		return
	}
	n.Overlay(ctx, func() {
		// Keep queued announcements outside the inert, collapsed card copies.
		for _, record := range records {
			role := n.RoleStatus
			if record.Type == ToastError {
				role = n.RoleAlert
			}
			n.Box(ctx.Key("announcement-"+record.ID)).Absolute().Left(-10000).Size(1, 1).Clip().Role(role).Label(record.Title + " " + record.Description)
		}
		viewport := n.Box(ctx.Key(state)).Absolute().Left(16).Right(16).Top(o.SafeTop + 8).Role(n.RoleRegion).Label(o.Label).PassThrough().FontSize(t.UIFontSize).LineHeight(1.5)
		t.observeTransientInput(viewport)
		var stack n.Element
		var first n.Element
		viewport.Children(func() {
			stack = n.Column(ctx).MaxWidth(440).WidthPercent(100).AlignSelf(n.Center).Role(n.RoleList)
			width, _ := ctx.Size()
			stack.Width(min(440, max(0, width-32)))
			stack.Children(func() {
				expanded := state.expanded
				offset := float32(0)
				front := n.Rect{}
				if len(visible) > 0 {
					front = state.cards[visible[0].ID].size
				}
				for index, id := range order {
					card := state.cards[id]
					record := card.record
					leaving := !card.exiting.IsZero()
					hidden := index > 0 && !expanded
					y := float32(index) * 8
					if expanded {
						y = offset
					}
					offset += max(48, card.size.H) + 8
					root := n.Column(ctx.Key(id)).Absolute().Top(0).LeftPercent(50).TranslatePercent(-50, 0).MaxWidthPercent(100).Radius(RadiusLG).Background(t.Tokens.Color("foreground")).TextColor(t.Tokens.Color("background")).Role(n.RoleListItem).IgnoreInput(hidden || leaving).AccessHidden(hidden || leaving).ZIndex(3-index).TransformOrigin(.5, 0)
					if hidden && front.W > 0 {
						root.Width(front.W).Height(front.H).Clip()
					}
					t.Tokens.Elevate(root, "overlay")
					animation := n.Animation{Duration: 200 * time.Millisecond, Ease: n.CubicBezier(.16, 1, .3, 1)}
					if !card.initial {
						root.Jump("opacity", 0)
						root.Jump("y", -6)
						root.Jump("scale", .98)
						card.initial = true
					}
					alpha, scale := float32(1), float32(1)
					if !expanded {
						scale = 1 - float32(index)*.04
					}
					if leaving {
						alpha = 0
						y -= 4
						animation.Duration = 100 * time.Millisecond
						ctx.AnimationFrame()
					}
					if ctx.Preferences().ReduceMotion {
						root.Opacity(alpha).Translate(0, y)
					} else {
						root.Opacity(root.AnimateTo("opacity", alpha, animation)).Translate(0, root.AnimateTo("y", y, animation))
						v := root.AnimateTo("scale", scale, animation)
						root.Scale(v, v)
					}
					root.Children(func() {
						n.Box(ctx).Absolute().Left(0).Right(0).Top(-4).Bottom(-4).AccessHidden(true).PassThrough()
						font := t.UIFontSize
						messageLimit := max(48, func() float32 {
							_, h := ctx.Size()
							if expanded {
								return (h-o.SafeTop-64)/float32(max(1, len(visible))) - 48
							}
							return h - o.SafeTop - 96
						}())
						messageWidth, _ := ctx.MeasureText(100000, n.Span{Text: record.Title, Size: font, Font: t.UIFont, Weight: 500})
						detailed := record.Description != "" || record.DescriptionContent != nil || messageWidth > max(1, min(440, width-32)-102)
						padding := float32(8)
						if detailed {
							padding = 12
						}
						row := n.Row(ctx).Padding(padding, 8, padding, 14).Gap(12).AlignItems(n.Center)
						if hidden {
							row.Opacity(0)
						}
						if detailed {
							row.AlignItems(n.Start)
						}
						row.Children(func() {
							icon, color := t.toastIcon(record.Type)
							glyph := n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).Shrink(0).TextColor(color).AccessHidden(true)
							if detailed {
								glyph.Margin(max(0, (font*1.5-16)/2), 0, 0, 0)
							}
							n.Scroll(ctx).Column().MinWidth(0).MaxHeight(messageLimit).Grow(1).Scrollbars(false).Children(func() { t.toastMessage(ctx, card) })
							if record.Action != nil {
								action := t.toastButton(ctx, ButtonOptions{Label: record.Action.Label, Variant: ButtonSecondary, Size: "sm", Children: func() { n.Text(ctx, record.Action.Label) }}).MaxWidthPercent(30).MinHeight(28).NaturalHeight()
								if !first.Valid() && !hidden && !leaving {
									first = action
								}
								if action.Clicked() {
									store.RunAction(record.ID, record.Revision)
								}
							}
							close := t.toastButton(ctx, ButtonOptions{Label: o.CloseLabel, Variant: ButtonGhost, Size: "icon-sm", Children: func() { n.Icon(ctx, icons.Get("Cancel01Icon", false)).Size(16, 16) }})
							if !first.Valid() && !hidden && !leaving {
								first = close
							}
							if detailed {
								close.Margin((font*1.5-28)/2, 0, 0, 0)
							}
							quiet := record.Type == ToastSuccess && !detailed && record.Action == nil && (record.Duration == nil || *record.Duration > 0)
							if quiet && ctx.Preferences().Hover() && !root.Hovered() && !root.FocusWithin() {
								close.Opacity(0).PassThrough()
							}
							if close.Clicked() {
								store.Dismiss(record.ID)
							}
						})
					})
					if root.Shortcut(0, n.KeyEscape) && !hidden && !leaving {
						store.Dismiss(record.ID)
					}
					if !hidden && !leaving {
						if bounds := root.LayoutBounds(); bounds.W > 0 && bounds.H > 0 {
							card.size = bounds
						}
					}
				}
				if expanded {
					stack.Height(offset)
				} else {
					stack.Height(max(48, front.H) + float32(max(0, len(visible)-1))*8)
				}
			})
		})
		focused := stack.FocusWithin()
		if state.wasFocused && !focused && !ctx.SaveFocus().Live(ctx) {
			if first.Valid() {
				first.Focus()
				focused = true
			} else {
				state.previous.Restore(ctx)
			}
		}
		if ctx.Shortcut(n.Alt, n.KeyT) && first.Valid() {
			if !focused {
				state.previous = ctx.SaveFocus()
			}
			first.Focus()
			focused = true
		}
		if !focused && ctx.SaveFocus().Live(ctx) {
			state.previous = ctx.SaveFocus()
		}
		state.wasFocused = focused
		expanded := stack.Hovered() || focused
		if expanded != state.expanded {
			state.expanded = expanded
			ctx.AnimationFrame()
		}
		store.SetPaused(expanded)
	})
}

func (t *Theme) toastButton(ctx *n.Context, o ButtonOptions) n.Element {
	e := t.Button(ctx, o)
	surface, fg := t.Tokens.Color("foreground"), t.Tokens.Color("background")
	fill := n.Transparent
	if o.Variant == ButtonSecondary {
		fill = surface.MixOklab(fg, .14)
	}
	if e.Hovered() {
		fill = surface.MixOklab(fg, .10)
	}
	if e.Pressed() {
		fill = surface.MixOklab(fg, .18)
	}
	color := fg
	if o.Variant == ButtonGhost {
		color = surface.MixOklab(fg, .65)
	}
	return e.Background(t.color(e, "toast-fill", fill, false)).TextColor(color).FocusRingColor(fg.Alpha(.7))
}
func (t *Theme) toastIcon(kind ToastType) (string, n.Color) {
	color := t.Tokens.Color("background")
	name := "InformationCircleIcon"
	key := ""
	switch kind {
	case ToastSuccess:
		name = "CheckmarkCircle02Icon"
		key = "emerald-400"
		if t.Tokens.Dark {
			key = "emerald-600"
		}
	case ToastError:
		name = "MultiplicationSignCircleIcon"
		color = n.Oklch(.78, .14, 25)
		if t.Tokens.Dark {
			color = n.Oklch(.52, .2, 27)
		}
	case ToastWarning:
		name = "Alert02Icon"
		color = n.Oklch(.837, .128, 66.29)
		if t.Tokens.Dark {
			color = n.Oklch(.47, .157, 37.304)
		}
	case ToastInfo:
		color = n.Oklch(.78, .12, 250)
		if t.Tokens.Dark {
			color = n.Oklch(.48, .15, 250)
		}
	}
	if key != "" {
		color = t.Tokens.Color(key)
	}
	return name, color
}
func (t *Theme) toastMessage(ctx *n.Context, card *toastCard) {
	current := card.record
	if len(card.messages) == 0 {
		card.messages = []toastMessageLayer{{record: current, initial: true}}
	} else if card.messages[len(card.messages)-1].record.Revision != current.Revision {
		for i := range card.messages {
			if card.messages[i].leaving.IsZero() {
				card.messages[i].leaving = ctx.Now()
			}
		}
		card.messages = append(card.messages, toastMessageLayer{record: current, born: ctx.Now()})
	}
	n.Column(ctx).MinWidth(0).Children(func() {
		live := card.messages[:0]
		for _, layer := range card.messages {
			leaving := !layer.leaving.IsZero()
			if leaving && ctx.Now().Sub(layer.leaving) >= 150*time.Millisecond {
				continue
			}
			live = append(live, layer)
			part := n.Column(ctx.Key(layer.record.Revision)).MinWidth(0)
			if leaving {
				part.Absolute().Left(0).Right(0).Top(0).IgnoreInput(true).AccessHidden(true)
			}
			if (!layer.initial || leaving) && !ctx.Preferences().ReduceMotion {
				p := float32(ctx.Now().Sub(layer.born)) / float32(150*time.Millisecond)
				if leaving {
					p = 1 - float32(ctx.Now().Sub(layer.leaving))/float32(150*time.Millisecond)
				}
				p = max(0, min(1, p))
				e := n.CubicBezier(.16, 1, .3, 1)(p)
				y := 4 * (1 - e)
				if leaving {
					y = -y
				}
				part.Opacity(e).Translate(0, y).Blur(2 * (1 - e))
				if p < 1 {
					ctx.AnimationFrame()
				}
			}
			part.Children(func() {
				if layer.record.TitleContent != nil {
					n.Column(ctx).FontWeight(500).Children(func() { layer.record.TitleContent(ctx) })
				} else {
					n.Text(ctx, layer.record.Title).FontWeight(500)
				}
				if layer.record.Description != "" || layer.record.DescriptionContent != nil {
					n.Column(ctx).Margin(4, 0, 0, 0).TextColor(t.Tokens.Color("foreground").MixOklab(t.Tokens.Color("background"), .78)).Children(func() {
						if layer.record.DescriptionContent != nil {
							layer.record.DescriptionContent(ctx)
						} else {
							n.Text(ctx, layer.record.Description)
						}
					})
				}
			})
		}
		card.messages = live
	})
}
