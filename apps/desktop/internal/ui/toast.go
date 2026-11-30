package ui

import (
	"slices"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	n "github.com/egoist/mygo/ui"
)

type toastCard struct {
	record             ToastRecord
	exiting            time.Time
	size               n.Rect
	initial, multiline bool
	// Keep the last live placement while the other cards close the gap.
	index         int
	offset, scale float32
	hidden        bool
}
type ToasterState struct {
	cards                map[string]*toastCard
	order                []string
	expanded, wasFocused bool
	previous             n.FocusBookmark
}

// Unmount releases this window's toast controls after the rest of its view is built.
// Restore the opener only when removing the toast left no live focus owner.
func (s *ToasterState) Unmount(ctx *n.Context) {
	if s.wasFocused && !ctx.SaveFocus().Live(ctx) {
		s.previous.Restore(ctx)
	}
	*s = ToasterState{}
}

type ToasterOptions struct {
	Label, CloseLabel string
	SafeTop           float32
}

// Toaster draws the shared store in its presenting window, above ordinary content and modals.
func (t *Theme) Toaster(ctx *n.Context, store *ToastStore, state *ToasterState, o ToasterOptions) {
	if store == nil {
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
			card = &toastCard{}
			state.cards[record.ID] = card
		}
		if card.record.Revision != record.Revision {
			// Read the new title's measured height on the next frame, even with reduced motion.
			ctx.AnimationFrame()
		}
		card.record, card.exiting = record, time.Time{}
		order = append(order, record.ID)
	}
	for _, id := range state.order {
		card := state.cards[id]
		if card == nil || card.exiting.IsZero() {
			continue
		}
		if ctx.Preferences().ReduceMotion || ctx.Now().Sub(card.exiting) >= t.Tokens.Duration("motion-fast") {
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
					if !leaving {
						card.index = index
						card.hidden = index > 0 && !expanded
						card.offset = float32(index) * 8
						card.scale = 1 - float32(index)*.04
						if expanded {
							card.offset = offset
							card.scale = 1
						}
						offset += toastHeight(card.size.H) + 8
					}
					hidden, y := card.hidden, card.offset
					z := (3 - card.index) * 2
					if leaving {
						z++
					}
					root := n.Column(ctx.Key(id)).Absolute().Top(0).LeftPercent(50).TranslatePercent(-50, 0).MaxWidthPercent(100).Radius(RadiusLG).Clip().Background(t.Tokens.Color("foreground")).TextColor(t.Tokens.Color("background")).Role(n.RoleListItem).IgnoreInput(hidden).AccessHidden(hidden || leaving).ZIndex(z).TransformOrigin(.5, 0)
					if leaving && card.size.W > 0 {
						root.Size(card.size.W, card.size.H)
					} else if hidden && front.W > 0 {
						root.Size(front.W, front.H)
					}
					t.Tokens.Elevate(root, "overlay")
					animation := n.Animation{Duration: t.Tokens.Duration("motion-slow"), Ease: t.Tokens.Easing("easing-emphasized")}
					if !ctx.Preferences().ReduceMotion {
						root.Transition(n.ElementTransition{Size: true, Duration: animation.Duration, Ease: animation.Ease})
					}
					if !card.initial {
						root.Jump("opacity", 0)
						root.Jump("y", -6)
						root.Jump("scale", .98)
						card.initial = true
					}
					alpha, scale := float32(1), card.scale
					if leaving {
						alpha = 0
						y -= 4
						animation.Duration = t.Tokens.Duration("motion-fast")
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
						detailed := record.Description != "" || record.DescriptionContent != nil || card.multiline
						padding := float32(8)
						if detailed {
							padding = 12
						}
						// A visible exit owns its hit area until the fade ends. Its controls
						// are inert so a click cannot activate either card's action.
						row := n.Row(ctx).IgnoreInput(leaving).Padding(padding, 8, padding, 14).Gap(12).AlignItems(n.Center)
						if !ctx.Preferences().ReduceMotion {
							row.Transition(n.ElementTransition{Position: true, Duration: t.Tokens.Duration("motion-slow"), Ease: animation.Ease})
						}
						if hidden {
							row.Opacity(0)
						}
						if detailed {
							row.AlignItems(n.Start)
						}
						row.Children(func() {
							icon, color := t.toastIcon(record.Type)
							glyph := n.Box(ctx).Size(16, 16).Shrink(0).AccessHidden(true)
							glyph.Children(func() {
								e := n.Icon(ctx.Key(record.Type), icons.Get(icon, false)).Size(16, 16).TextColor(color)
								t.toastSwap(ctx, e, 0, 0)
							})
							if detailed {
								glyph.Margin(max(0, (font*1.5-16)/2), 0, 0, 0)
							}
							n.Scroll(ctx).Column().MinWidth(0).MaxHeight(messageLimit).Grow(1).Scrollbars(false).Children(func() { t.toastMessage(ctx, card) })
							if record.Action != nil {
								action := t.toastButton(ctx, ButtonOptions{Label: record.Action.Label, Variant: ButtonSecondary, Size: "sm", Children: func() { n.Text(ctx, record.Action.Label) }}).MaxWidthPercent(30).MinHeight(28).NaturalHeight()
								if !first.Valid() && !hidden && !leaving {
									first = action
								}
								if !hidden && !leaving && action.Clicked() {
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
							opacity := float32(1)
							if quiet && ctx.Preferences().Hover() && !root.Hovered() && !root.FocusWithin() {
								opacity = 0
								close.PassThrough()
							}
							close.Opacity(close.AnimateTo("toast-close-opacity", opacity, n.Animation{Duration: t.Tokens.Duration("motion-base")}))
							if !hidden && !leaving && close.Clicked() {
								store.Dismiss(record.ID)
							}
						})
					})
					if root.Shortcut(0, n.KeyEscape) && !hidden && !leaving {
						store.Dismiss(record.ID)
					}
					if !leaving {
						if bounds := root.LayoutBounds(); bounds.W > 0 && bounds.H > 0 {
							if bounds.W != card.size.W || bounds.H != card.size.H {
								ctx.AnimationFrame()
							}
							card.size = bounds
						}
					}
				}
				if expanded {
					stack.Height(offset)
				} else {
					stack.Height(toastHeight(front.H) + float32(max(0, len(visible)-1))*8)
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
		if ctx.Shortcut(n.Alt, n.KeyT) && !ctx.ShortcutRepeated() && first.Valid() {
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
func toastHeight(measured float32) float32 {
	if measured > 0 {
		return measured
	}
	return 48
}

// Let MyGo retain a paint-only exit copy. Replaced content immediately loses input and focus.
func (t *Theme) toastSwap(ctx *n.Context, e n.Element, dy, blur float32) {
	duration := t.Tokens.Duration("motion-base")
	if ctx.Preferences().ReduceMotion {
		duration = -1
	}
	e.Transition(n.ElementTransition{Duration: duration, Ease: t.Tokens.Easing("easing-emphasized"), Position: true,
		Enter: &n.Motion{Y: dy, Blur: blur}, Exit: &n.Motion{Y: -dy, Blur: blur}})
}

func (t *Theme) toastMessage(ctx *n.Context, card *toastCard) {
	record := card.record
	part := n.Column(ctx.Key(record.Revision)).MinWidth(0)
	t.toastSwap(ctx, part, 4, 2)
	part.Children(func() {
		var title n.Element
		if record.TitleContent != nil {
			title = n.Column(ctx).FontWeight(500).Children(func() { record.TitleContent(ctx) })
		} else {
			title = n.Text(ctx, record.Title).FontWeight(500).Wrap()
		}
		if height := title.LayoutBounds().H; height > 0 {
			multiline := height > t.UIFontSize*1.5*1.5
			if multiline != card.multiline {
				card.multiline = multiline
				ctx.AnimationFrame()
			}
		}
		if record.Description != "" || record.DescriptionContent != nil {
			n.Column(ctx).Margin(4, 0, 0, 0).TextColor(t.Tokens.Color("foreground").MixOklab(t.Tokens.Color("background"), .78)).Children(func() {
				if record.DescriptionContent != nil {
					record.DescriptionContent(ctx)
				} else {
					n.Text(ctx, record.Description).Wrap()
				}
			})
		}
	})
}
