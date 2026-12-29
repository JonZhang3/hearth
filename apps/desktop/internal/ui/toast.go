package ui

import (
	"slices"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	n "github.com/egoist/mygo/ui"
)

type toastCard struct {
	record  ToastRecord
	exiting time.Time
	// natural is the outer size of the whole content. size is what the card
	// shows or animates to: a card behind the front one borrows its size.
	natural, size    n.Rect
	shown, multiline bool
	// Keep the last live placement while the other cards close the gap.
	index         int
	offset, scale float32
	hidden        bool
}
type ToasterState struct {
	cards                map[string]*toastCard
	order                []string
	expanded, wasFocused bool
	collapseAt           time.Time
	// hold is the area that keeps the stack expanded. It only grows until the
	// stack collapses, so closing a card never moves it from under the pointer.
	hold     n.Rect
	previous n.FocusBookmark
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
		if ctx.Preferences().ReduceMotion || ctx.Now().Sub(card.exiting) >= t.Tokens.Duration("motion-base") {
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
		state.collapseAt, state.hold = time.Time{}, n.Rect{}
		return
	}
	edge := t.Tokens.Color("edge-strong")
	stackSurface := t.Tokens.Color("secondary")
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
		var hovered, within, keyboardFocused bool
		viewport.Children(func() {
			stack = n.Column(ctx).AlignSelf(n.Center).Role(n.RoleList).PassThrough()
			width, _ := ctx.Size()
			stackWidth := min(420, max(0, width-32))
			stack.Width(stackWidth)
			// One spring moves, resizes and reveals the cards together. It starts
			// gently and keeps its speed when the stack turns around on the way.
			move := n.Animation{Spring: n.SpringOptions{Duration: t.Tokens.Duration("motion-device")}}
			stack.Children(func() {
				expanded := state.expanded
				offset := float32(0)
				front := n.Rect{}
				if len(visible) > 0 {
					front = state.cards[visible[0].ID].natural
				}
				if expanded {
					// Take the pointer in the gaps and where a card just closed, so
					// leaving the area rebuilds the view and starts the collapse.
					area := n.Box(ctx.Key("hold")).Absolute().Top(0).LeftPercent(50).TranslatePercent(-50, 0).Size(state.hold.W, state.hold.H)
					within = ctx.Preferences().Hover() && area.Hovered()
				}
				extent := n.Rect{}
				for index, id := range order {
					card := state.cards[id]
					record := card.record
					leaving := !card.exiting.IsZero()
					if !leaving {
						card.index = index
						card.hidden = index > 0 && !expanded
						card.offset = float32(index) * 6
						card.scale = 1 - float32(index)*.05
						if expanded {
							card.offset = offset
							card.scale = 1
						}
					}
					hidden := card.hidden
					z := (3 - card.index) * 2
					if leaving {
						z++
					}
					root := n.Column(ctx.Key(id)).Absolute().Top(0).LeftPercent(50).TranslatePercent(-50, 0).MaxWidthPercent(100).
						Clip().Role(n.RoleListItem).IgnoreInput(hidden).AccessHidden(hidden || leaving).ZIndex(z).TransformOrigin(.5, 0)
					// Fade the content and the glass over the flat surface of a card behind the front one.
					reveal := float32(1)
					if hidden {
						reveal = 0
					}
					reveal = root.AnimateTo("reveal", reveal, move)
					if reveal == 0 {
						root.Radius(RadiusXL).Background(stackSurface).Border(1, edge).TextColor(t.Tokens.Color("popover-foreground"))
					} else {
						t.popupSurface(ctx, root, RadiusXL, edge)
					}
					interactive := !hidden && !leaving
					over := !hidden && ctx.Preferences().Hover() && root.Hovered()
					cardHovered := over && !leaving
					hovered = hovered || cardHovered
					// The pointer stays in the stack while the card it closed fades under it.
					within = within || over
					t.Tokens.Elevate(root, "floating")
					var row n.Element
					ready, multiline := false, card.multiline
					root.Children(func() {
						if reveal > 0 && reveal < 1 {
							n.Box(ctx.Key("veil")).Absolute().Fill().Background(stackSurface).Opacity(1 - reveal)
						}
						// Lay the content out at its own size whatever the card shows of it,
						// so its text never wraps again while the card resizes.
						content := n.Column(ctx.Key("content")).Absolute().Top(0).Left(0).Width(stackWidth - 2).AlignItems(n.Start).PassThrough()
						content.Children(func() {
							font := t.UIFontSize
							messageLimit := max(48, func() float32 {
								_, h := ctx.Size()
								if expanded {
									return (h-o.SafeTop-64)/float32(max(1, len(visible))) - 48
								}
								return h - o.SafeTop - 96
							}())
							detailed := record.Description != "" || record.DescriptionContent != nil || card.multiline
							padding := float32(6)
							if detailed {
								padding = 10
							}
							// A visible exit owns its hit area until the fade ends. Its controls
							// are inert so a click cannot activate either card's action.
							row = n.Row(ctx).MaxWidthPercent(100).Opacity(reveal).IgnoreInput(leaving).Padding(padding, 7, padding, 10).Gap(8).AlignItems(n.Center)
							if detailed {
								row.AlignItems(n.Start)
							}
							row.Children(func() {
								icon, color := t.toastIcon(record.Type)
								glyph := n.Box(ctx).Size(22, 22).Center().Radius(RadiusMD).Background(color.Alpha(.09)).Shrink(0).AccessHidden(true)
								glyph.Children(func() {
									e := n.Icon(ctx.Key(record.Type), icons.Get(icon, false)).Size(14, 14).TextColor(color)
									t.toastSwap(ctx, e, 0, 0)
								})
								if detailed {
									// In the middle of the title's first line.
									glyph.Translate(0, (font*1.5-22)/2)
								}
								n.Scroll(ctx).Column().MinWidth(0).MaxHeight(messageLimit).Grow(1).Scrollbars(ctx.Preferences().ScrollbarMode != n.ScrollbarDefault).Children(func() { t.toastMessage(ctx, card) })
								if record.Action != nil {
									action := t.Button(ctx, ButtonOptions{Label: record.Action.Label, Variant: ButtonSecondary, Size: "sm", Children: func() { n.Text(ctx, record.Action.Label) }}).MaxWidthPercent(30).MinHeight(28).NaturalHeight()
									keyboardFocused = keyboardFocused || interactive && action.FocusVisible()
									if !first.Valid() && !hidden && !leaving {
										first = action
									}
									if !hidden && !leaving && action.Clicked() {
										store.RunAction(record.ID, record.Revision)
									}
								}
								close := t.Button(ctx, ButtonOptions{Label: o.CloseLabel, Variant: ButtonGhost, MutedForeground: true, Size: "icon-xs", Children: func() { n.Icon(ctx, icons.Get("Cancel01Icon", false)).Size(14, 14) }})
								keyboardFocused = keyboardFocused || interactive && close.FocusVisible()
								if !first.Valid() && !hidden && !leaving {
									first = close
								}
								if detailed {
									close.Margin(max(0, (font*1.5-24)/2), 0, 0, 0)
								}
								quiet := record.Type == ToastSuccess && !detailed && record.Action == nil && (record.Duration == nil || *record.Duration > 0)
								opacity := float32(1)
								if quiet && ctx.Preferences().Hover() && !cardHovered && !root.FocusWithin() {
									opacity = 0
									close.PassThrough()
								}
								close.Opacity(close.AnimateTo("toast-close-opacity", opacity, n.Animation{Duration: t.Tokens.Duration("motion-base")}))
								if !hidden && !leaving && close.Clicked() {
									store.Dismiss(record.ID)
								}
							})
						})
					})
					if root.Shortcut(0, n.KeyEscape) && !hidden && !leaving {
						store.Dismiss(record.ID)
					}
					if !leaving {
						// The row was measured without the card's border.
						if b := row.LayoutBounds(); b.W > 0 && b.H > 0 {
							if natural := (n.Rect{W: b.W + 2, H: b.H + 2}); natural != card.natural {
								card.natural = natural
								ctx.AnimationFrame()
							}
							// A title that turned out to wrap still changes the padding.
							ready = card.multiline == multiline
						}
						card.size = card.natural
						if hidden && front.W > 0 {
							card.size = front
						}
						extent.W = max(extent.W, card.natural.W)
						extent.H = offset + toastHeight(card.natural.H)
						offset = extent.H + 8
					}
					if !card.shown && !ready {
						// Its size is not known yet.
						root.Opacity(0)
						ctx.AnimationFrame()
						continue
					}
					alpha, y, scale := float32(1), card.offset, card.scale
					if !card.shown {
						root.Jump("opacity", 0)
						root.Jump("y", y-8)
						root.Jump("scale", scale*.96)
						card.shown = true
					}
					fade := t.Tokens.Animation("motion-base", "easing-emphasized")
					motion := move
					if leaving {
						alpha, y, scale = 0, y-6, scale*.97
						// Start fading at once: the cards closing the gap already move here.
						fade = t.Tokens.Animation("motion-base", "easing-device")
						motion = fade
						ctx.AnimationFrame()
					}
					// AnimateTo shows the target at once while the desktop asks for less motion.
					root.Size(root.AnimateTo("width", card.size.W, move), root.AnimateTo("height", card.size.H, move))
					root.Opacity(root.AnimateTo("opacity", alpha, fade)).Translate(0, root.AnimateTo("y", y, motion))
					v := root.AnimateTo("scale", scale, motion)
					root.Scale(v, v)
				}
				if expanded {
					state.hold.W, state.hold.H = max(state.hold.W, extent.W), max(state.hold.H, extent.H)
					stack.Height(offset)
				} else {
					stack.Height(toastHeight(front.H) + float32(max(0, len(visible)-1))*6)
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
			keyboardFocused = true
		}
		if !focused && ctx.SaveFocus().Live(ctx) {
			state.previous = ctx.SaveFocus()
		}
		state.wasFocused = focused
		paused := ctx.WindowActive() && (hovered || keyboardFocused)
		store.SetPaused(paused)
		// Inside the area the stack stays open, but only a card or the keyboard
		// pauses the timers.
		held := state.expanded && len(visible) > 1 && ctx.WindowActive()
		expanded := paused || held && within
		if !expanded && held {
			// Allow a brief slip out of the area.
			if state.collapseAt.IsZero() {
				state.collapseAt = ctx.Now().Add(t.Tokens.Duration("motion-fast"))
			}
			if remaining := state.collapseAt.Sub(ctx.Now()); remaining > 0 {
				ctx.After(remaining)
				expanded = true
			}
		} else {
			state.collapseAt = time.Time{}
		}
		if expanded != state.expanded {
			state.expanded, state.hold = expanded, n.Rect{}
			ctx.AnimationFrame()
		}
	})
}

func (t *Theme) toastIcon(kind ToastType) (string, n.Color) {
	name, key := "InformationCircleIcon", "muted-foreground"
	switch kind {
	case ToastSuccess:
		name, key = "CheckmarkCircle02Icon", "success"
	case ToastError:
		name, key = "MultiplicationSignCircleIcon", "destructive"
	case ToastWarning:
		name, key = "Alert02Icon", "warning-foreground"
	case ToastInfo:
		key = "info"
	}
	return name, t.Tokens.Color(key)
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
	t.toastSwap(ctx, part, 4, 1)
	part.Children(func() {
		var title n.Element
		if record.TitleContent != nil {
			title = n.Column(ctx).FontWeight(400).Children(func() { record.TitleContent(ctx) })
		} else {
			title = n.Text(ctx, record.Title).FontWeight(400).Wrap()
		}
		if height := title.LayoutBounds().H; height > 0 {
			multiline := height > t.UIFontSize*1.5*1.5
			if multiline != card.multiline {
				card.multiline = multiline
				ctx.AnimationFrame()
			}
		}
		if record.Description != "" || record.DescriptionContent != nil {
			n.Column(ctx).Margin(4, 0, 0, 0).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
				if record.DescriptionContent != nil {
					record.DescriptionContent(ctx)
				} else {
					n.Text(ctx, record.Description).Wrap()
				}
			})
		}
	})
}
