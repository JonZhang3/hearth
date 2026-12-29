package ui

import (
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	n "github.com/egoist/mygo/ui"
)

// ContextMenuAction is a product command, not a callback owned by the widget.
// Empty IDs without headings or icon actions render as separators.
type ContextMenuAction struct {
	ID, Label, Icon, Hint string
	Description           string
	Heading               bool
	OmitIconPlaceholder   bool
	// Value is the current setting shown on the trailing side of a menu item.
	Value string
	// RenderValue draws Value in its own way. Value stays what is measured and read out.
	RenderValue           func(*n.Context)
	HintKeys              []string
	Checked               *bool
	Children              []ContextMenuAction
	Inline                []ContextMenuAction
	InlineTrailing        *ContextMenuAction
	IconActions           []ContextMenuAction
	RenderIcon            func(*n.Context)
	Disabled, Destructive bool
}

const (
	// submenuMaxWidth keeps a submenu of long labels readable; they are cut there.
	submenuMaxWidth = 420
	// A submenu with more items than this scrolls within submenuMaxHeight.
	submenuScrollItems = 12
	submenuMaxHeight   = 420
)

// ContextMenuState retains the closing surface without retaining input ownership.
type ContextMenuState struct {
	Width      float32
	AlignEnd   bool
	Above      bool
	MinWidth   float32
	FitContent bool
	// MatchTriggerWidth makes the menu at least as wide as its trigger and
	// reveals it from the middle of its own edge, not the trigger's middle.
	MatchTriggerWidth bool
	ListMaxHeight     float32
	Open              bool
	popupMotion
	livePopup n.Element
	// exitBuilt records that the menu's own trigger built its closing surface.
	exitBuilt           bool
	originX, originY    float32
	actions             []ContextMenuAction
	footer              []ContextMenuAction
	listScroll          n.ScrollState
	triggerOpened       bool
	keyboardInvocation  bool
	closeOnTriggerClick bool
	pointerOpen         bool
	pointerAnchored     bool
	pointerX, pointerY  float32
}

// OpenFromKeyboard opens the menu at its trigger as a keyboard invocation
// does, for commands that open it programmatically.
func (s *ContextMenuState) OpenFromKeyboard() {
	s.keyboardInvocation, s.Open = true, true
}

// OpenAt opens on the next frame at a point local to the menu trigger.
func (s *ContextMenuState) OpenAt(x, y float32) {
	s.pointerOpen, s.pointerX, s.pointerY = true, x, y
}

type menuHighlight struct {
	bounds      n.Rect
	destructive bool
}

func (h *menuHighlight) follow(c *n.Context, panel, item n.Element, destructive bool) {
	if !item.Valid() {
		return
	}
	row, surface := item.Bounds(), panel.Bounds()
	next := menuHighlight{
		bounds:      n.Rect{X: row.X - surface.X, Y: row.Y - surface.Y, W: row.W, H: row.H},
		destructive: destructive,
	}
	if next.bounds.W > 0 && next != *h {
		*h = next
		c.AnimationFrame()
	}
}

// Draw the highlight before the rows so it stays behind their icons and text.
func (t *Theme) drawMenuHighlight(layer n.Element, h menuHighlight) {
	if h.bounds.W <= 0 {
		return
	}
	spring := n.Animation{Spring: n.SpringOptions{Stiffness: 360, Damping: 32, Mass: .6}}
	x := layer.AnimateTo("x", h.bounds.X, spring)
	y := layer.AnimateTo("y", h.bounds.Y, spring)
	fill := t.Tokens.Color("state-hover")
	if h.destructive {
		fill = t.Tokens.Color("destructive").Alpha(.1)
	}
	layer.Left(x).Top(y).Size(h.bounds.W, h.bounds.H).Radius(RadiusLG).Background(fill)
}

// Menus share the Select's panel inset and row rhythm.
const (
	contextMenuInset = 4
	contextMenuGap   = 4
)

func (t *Theme) contextSurface(c *n.Context, panel n.Element, s *ContextMenuState) {
	t.PopoverSurface(c, panel, RadiusXL)
	panel.Width(max(224, s.Width)).Padding(contextMenuInset).Gap(contextMenuGap).FontSize(t.UIFontSize).FontWeight(400).AttachEdgeMargin(8)
	if s.ListMaxHeight > 0 {
		panel.PaddingX(0)
	}
}

func (t *Theme) contextMenuContentWidth(c *n.Context, actions []ContextMenuAction, minimum float32) float32 {
	size := t.UIFontSize
	width := minimum
	if width <= 0 {
		width = 224
	}
	for _, action := range actions {
		label, _ := c.MeasureText(10000, n.Span{Text: action.Label, Font: t.UIFont, Size: size, Weight: 400})
		// Surface padding, border, row insets, the leading glyph and a pixel
		// on each side for rounding the measured label.
		rowWidth := label + 56
		// Room for the check whether or not it shows, so that the menu keeps
		// its width as a row is checked.
		if action.Checked != nil && !action.OmitIconPlaceholder {
			rowWidth += 24
		}
		if action.OmitIconPlaceholder {
			// Device rows need room for the scroll gutter and only the active check.
			gutter := (n.ScrollbarStyle{}).Resolve(c.Theme()).TrackWidth
			rowWidth = label + 2 + contextMenuInset + 20 + gutter + 8
			if action.Checked != nil && *action.Checked {
				rowWidth += 24
			}
		}
		if action.Hint != "" {
			hint, _ := c.MeasureText(10000, n.Span{Text: action.Hint, Font: t.UIFont, Size: size, Weight: 400})
			rowWidth += hint + 14
		}
		if action.Value != "" {
			value, _ := c.MeasureText(10000, n.Span{Text: action.Value, Font: t.UIFont, Size: size, Weight: 400})
			rowWidth += value + 8
		}
		if len(action.Children) > 0 {
			rowWidth += 22
		}
		if len(action.HintKeys) > 0 {
			rowWidth += 4
		}
		for _, key := range action.HintKeys {
			hint, _ := c.MeasureText(10000, n.Span{Text: key, Font: t.UIFont, Size: t.UIFontSize - 2, Weight: 500})
			rowWidth += max(20, hint+10) + 4
		}
		width = max(width, rowWidth)
	}
	available, _ := c.Size()
	return min(width, max(0, available-16))
}

func (t *Theme) contextItem(c *n.Context, item n.Element, action ContextMenuAction) {
	submenu := len(action.Children) > 0
	label := action.Label
	if action.Value != "" {
		label += ", " + action.Value
	}
	if action.Description != "" {
		label += ". " + action.Description
	}
	item.Cursor(t.ActionCursor(action.Disabled)).Label(label).FillWidth().MinHeight(0).Padding(6, 10).Gap(8).Radius(RadiusLG).Row().AlignItems(n.Center).Justify(n.Start).FontSize(t.UIFontSize).LineHeight(1.5).FontWeight(400).Disabled(action.Disabled).DimDisabled(false)
	if action.Disabled {
		item.Opacity(.4)
	}
	if action.Destructive {
		item.TextColor(t.Tokens.Color("destructive"))
	}
	fill := n.Transparent
	if !action.Disabled && item.Highlighted() {
		fill = t.Tokens.Color("state-hover")
		if action.Destructive {
			fill = t.Tokens.Color("destructive").Alpha(.1)
		}
	}
	item.Background(t.color(item, "fill", fill, false))
	// The check takes room at the end of the row only while it shows.
	checkProgress := float32(0)
	if action.Checked != nil {
		item.Role(n.RoleMenuItemCheckBox).Checked(*action.Checked)
		if *action.Checked {
			checkProgress = 1
		}
		if !c.Preferences().ReduceMotion {
			checkProgress = item.AnimateTo("checked", checkProgress, n.Animation{Spring: n.SpringOptions{Stiffness: 360, Damping: 32, Mass: .6}})
		}
	}
	item.Children(func() {
		if action.RenderIcon != nil {
			action.RenderIcon(c)
		} else if action.Icon != "" {
			n.Icon(c, icons.Get(action.Icon, false)).Size(16, 16)
		} else if action.Checked == nil && !action.OmitIconPlaceholder {
			n.Box(c).Size(16, 16).Shrink(0)
		}
		if action.Description == "" {
			n.Text(c, action.Label).Grow(1).MinWidth(0).SingleLine()
		} else {
			n.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				n.Text(c, action.Label)
				n.Text(c, action.Description).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
			})
		}
		if len(action.HintKeys) > 0 {
			KbdGroup(c, func() {
				for _, key := range action.HintKeys {
					t.Kbd(c, key, false)
				}
			}).Shrink(0).AccessHidden(true).IgnoreInput(true)
		} else if action.Hint != "" {
			hint := n.Text(c, action.Hint).SingleLine().MinWidth(0).MaxWidthPercent(56).Shrink(0).
				TextColor(t.Tokens.Color("faint-foreground")).AccessHidden(true)
			if !submenu {
				hint.Margin(0, 0, 0, 6)
			}
		}
		if action.Value != "" || submenu {
			n.Row(c).MinWidth(0).MaxWidthPercent(56).Shrink(0).Gap(8).AlignItems(n.Center).AccessHidden(true).Children(func() {
				if action.RenderValue != nil {
					action.RenderValue(c)
				} else if action.Value != "" {
					n.Text(c, action.Value).SingleLine().MinWidth(0).Shrink(1).TextColor(t.Tokens.Color("muted-foreground"))
				}
				if submenu {
					n.Icon(c, icons.Get("ArrowRight01Icon", false)).Size(14, 14).Shrink(0)
				}
			})
		}
		if checkProgress > 0 {
			n.Icon(c, icons.Get("Tick02Icon", true)).Size(16, 16).Shrink(0).Opacity(checkProgress).Scale(.75+.25*checkProgress, .75+.25*checkProgress).AccessHidden(true).IgnoreInput(true)
		}
	})
}

// contextIconActions builds the same row for the live menu and its exit surface.
func (t *Theme) contextIconActions(c *n.Context, menu *n.MenuParts, actions []ContextMenuAction) string {
	chosen := ""
	build := func(row n.Element) {
		const buttonSize = 28
		row.FillWidth().Padding(2, 4).Gap(4).AlignItems(n.Center).Justify(n.Start)
		for _, action := range actions {
			anchor := n.Box(c).Size(buttonSize, buttonSize)
			anchor.Children(func() {
				var item n.Element
				if menu != nil {
					if action.Checked != nil {
						item = menu.CheckItem(*action.Checked)
					} else {
						item = menu.Item()
					}
					item.Cursor(t.ActionCursor(action.Disabled)).Label(action.Label).Disabled(action.Disabled).DimDisabled(false)
				} else {
					item = n.Box(c)
				}
				item.Fill().Center().Radius(RadiusLG)
				highlighted := menu != nil && !action.Disabled && item.Highlighted()
				fill, foreground := t.toggleButtonColors(action.Checked != nil && *action.Checked, highlighted)
				if action.Destructive {
					foreground = t.Tokens.Color("destructive")
					if highlighted {
						fill = foreground.Alpha(.1)
					}
				}
				item.Background(fill).TextColor(foreground)
				if action.Disabled {
					item.Opacity(.5)
				}
				item.Children(func() { n.Icon(c, icons.Get(action.Icon, false)).Size(16, 16).AccessHidden(true) })
				if menu != nil && !action.Disabled {
					t.Tooltip(c, item, action.Label)
					if item.Clicked() {
						chosen = action.ID
					}
				}
			})
			if menu != nil && action.Disabled {
				// Disabled menu items cannot be hovered in MyGo.
				t.Tooltip(c, anchor, action.Label)
			}
		}
	}
	if menu != nil {
		menu.Group(build)
	} else {
		row := n.Row(c)
		row.Children(func() { build(row) })
	}
	return chosen
}

// contextInlineActions keeps the segmented controls in the menu's keyboard group.
func (t *Theme) contextInlineActions(c *n.Context, menu *n.MenuParts, action ContextMenuAction) string {
	chosen := ""
	control := func(entry ContextMenuAction) n.Element {
		disabled := action.Disabled || entry.Disabled
		var item n.Element
		if menu == nil {
			item = n.Box(c)
		} else {
			item = menu.Item().KeepOpen().Label(entry.Label).Disabled(disabled).
				DimDisabled(false).Cursor(t.ActionCursor(disabled))
			if !disabled && item.Highlighted() {
				item.Background(t.Tokens.Color("state-hover"))
			}
			if item.Clicked() {
				chosen = entry.ID
			}
		}
		item.Size(24, 24).Shrink(0).Center().TextColor(t.Tokens.Color("muted-foreground"))
		if disabled {
			item.Opacity(.45)
		}
		item.Children(func() { n.Icon(c, icons.Get(entry.Icon, false)).Size(14, 14).AccessHidden(true) })
		return item
	}
	build := func(row n.Element) {
		row.Label(action.Label).FillWidth().Gap(6).Padding(2, 10).AlignItems(n.Center)
		n.Text(c, action.Label).Grow(1).MinWidth(0).SingleLine()
		n.Row(c).Shrink(0).AlignItems(n.Center).Radius(RadiusMD).Clip().
			Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("raised")).Children(func() {
			for i, entry := range action.Inline {
				if i > 0 {
					t.ButtonGroupSeparator(c, true).Height(22)
				}
				if entry.ID == "" {
					n.Text(c, entry.Label).MinWidth(42).PaddingX(4).TextAlign(n.Center).FontFeatures("tnum").SingleLine()
				} else {
					control(entry)
				}
			}
		})
		if action.InlineTrailing != nil {
			control(*action.InlineTrailing).Radius(RadiusMD)
		}
	}
	if menu != nil {
		menu.Group(build)
	} else {
		row := n.Row(c)
		row.Children(func() { build(row) })
	}
	return chosen
}

// ContextMenu binds secondary-click and keyboard invocation to the real trigger.
// MyGo supplies menu navigation/typeahead and dismissal, while Hearth paints all
// surfaces, item highlights and the retained pointer-invocation clip animation.
func (t *Theme) ContextMenu(c *n.Context, s *ContextMenuState, trigger n.Element, actions []ContextMenuAction) string {
	return t.contextMenu(c, s, trigger, func(bool) []ContextMenuAction { return actions }, true, nil, nil)
}

// ContextMenuDynamic is ContextMenu with commands built only while the popup
// is open, for a menu whose entries cost something to prepare.
func (t *Theme) ContextMenuDynamic(c *n.Context, s *ContextMenuState, trigger n.Element, actions func(opening bool) []ContextMenuAction) string {
	return t.contextMenu(c, s, trigger, actions, true, nil, nil)
}

// ContextMenuDynamicWithFooter keeps footer commands outside the scrollable list.
func (t *Theme) ContextMenuDynamicWithFooter(c *n.Context, s *ContextMenuState, trigger n.Element, actions func(opening bool) []ContextMenuAction, footer func() []ContextMenuAction) string {
	return t.contextMenu(c, s, trigger, actions, true, nil, footer)
}

// SecondaryContextMenu opens only for secondary-click or keyboard context actions.
// Primary activation stays owned by the file or directory row.
func (t *Theme) SecondaryContextMenu(c *n.Context, s *ContextMenuState, trigger n.Element, actions []ContextMenuAction) string {
	return t.contextMenu(c, s, trigger, func(bool) []ContextMenuAction { return actions }, false, nil, nil)
}

// SecondaryContextMenuDynamic builds commands only while the popup is open.
// The callback receives true on opening so it can capture the invocation target.
func (t *Theme) SecondaryContextMenuDynamic(c *n.Context, s *ContextMenuState, trigger n.Element, actions func(opening bool) []ContextMenuAction) string {
	return t.contextMenu(c, s, trigger, actions, false, nil, nil)
}

// SecondaryContextMenuWithHeader adds a non-interactive summary before the commands.
func (t *Theme) SecondaryContextMenuWithHeader(c *n.Context, s *ContextMenuState, trigger n.Element, actions []ContextMenuAction, header func()) string {
	return t.contextMenu(c, s, trigger, func(bool) []ContextMenuAction { return actions }, false, header, nil)
}

func (t *Theme) contextMenu(c *n.Context, s *ContextMenuState, trigger n.Element, buildActions func(bool) []ContextMenuAction, primary bool, header func(), buildFooter func() []ContextMenuAction) string {
	trigger.ObserveInput(func(event n.InputEvent) {
		switch event.Kind {
		case n.InputPointerDown:
			s.keyboardInvocation = false
			s.closeOnTriggerClick = primary && event.Button == 0 && s.Open
		case n.InputPointerUp:
			if event.Canceled {
				s.closeOnTriggerClick = false
			}
		case n.InputKeyDown:
			s.keyboardInvocation = true
			s.closeOnTriggerClick = false
		}
	})
	wasOpen := s.Open
	clicked := primary && trigger.Clicked()
	if clicked {
		// MyGo may dismiss on pointer-down because the menu has a fixed anchor.
		// The click on pointer-up must still close the menu that was open then.
		s.Open = !wasOpen && !s.closeOnTriggerClick
		s.closeOnTriggerClick = false
	}
	pointerOpen := s.pointerOpen
	s.pointerOpen = false
	if pointerOpen {
		s.Open = true
	}
	m := n.ContextMenuBase(c, trigger, &s.Open)
	opening := s.Open && (!wasOpen || !s.target || pointerOpen)
	if opening {
		s.listScroll = n.ScrollState{}
		s.triggerOpened = !pointerOpen && (clicked || primary && s.keyboardInvocation)
		s.pointerAnchored = pointerOpen
		b := trigger.Bounds()
		x, y, over := trigger.PointerPosition()
		s.originX, s.originY = b.X+b.W, b.Y+b.H
		if over {
			s.originX, s.originY = trigger.LocalToWindow(x, y)
		}
		if pointerOpen {
			s.originX, s.originY = trigger.LocalToWindow(s.pointerX, s.pointerY)
		}
		s.start(c)
	}
	var anchor, shadow n.Element
	if s.Open {
		n.Overlay(c, func() {
			if s.pointerAnchored {
				anchor = n.Box(c).Key(&s.originX).Absolute().Left(s.originX).Top(s.originY).Size(0, 0).IgnoreInput(true).AccessHidden(true)
			}
			shadow = n.Box(c).Key(&s.collapsed).Absolute().Size(0, 0).IgnoreInput(true).AccessHidden(true)
		})
	}
	chosen := ""
	popup := m.Popup(func(panel n.Element) {
		actions := buildActions(opening)
		var footer []ContextMenuAction
		if buildFooter != nil {
			footer = buildFooter()
		}
		t.observeTransientInput(panel)
		t.contextSurface(c, panel, s)
		if s.FitContent || s.MatchTriggerWidth {
			minimum := s.MinWidth
			if s.MatchTriggerWidth {
				minimum = max(minimum, trigger.Bounds().W)
			}
			width := t.contextMenuContentWidth(c, actions, minimum)
			panel.Width(t.contextMenuContentWidth(c, footer, width))
		}
		if s.Above && s.triggerOpened {
			panel.AttachTo(trigger, n.AnchorTop, n.AnchorBottom).Margin(0, 0, PopupTriggerGap, 0)
		} else if s.triggerOpened {
			at, edge := n.AnchorBottomLeft, n.AnchorTopLeft
			if s.AlignEnd {
				at, edge = n.AnchorBottomRight, n.AnchorTopRight
			}
			panel.AttachTo(trigger, at, edge).Margin(PopupTriggerGap, 0, 0, 0)
		} else if anchor.Valid() {
			edge := n.AnchorTopLeft
			if s.AlignEnd {
				edge = n.AnchorTopRight
			}
			panel.AttachTo(anchor, n.AnchorTopLeft, edge)
		}
		if s.triggerOpened {
			bounds, from := panel.Bounds(), trigger.Bounds()
			if s.MatchTriggerWidth {
				from.X, from.W = bounds.X, bounds.W
			}
			s.measureFromTrigger(c, bounds, from)
		} else {
			s.measure(c, panel.Bounds(), s.originX, s.originY)
		}
		s.actions = append(s.actions[:0], actions...)
		s.footer = append(s.footer[:0], footer...)
		if header != nil {
			header()
			t.contextSeparator(c)
		}
		t.contextMenuSections(c, s, actions, footer, func(actions []ContextMenuAction) {
			for _, action := range actions {
				if action.Heading {
					t.contextMenuHeading(c, action.Label)
					continue
				}
				if len(action.IconActions) > 0 {
					if selected := t.contextIconActions(c, &m, action.IconActions); selected != "" {
						chosen = selected
					}
					continue
				}
				if action.ID == "" {
					t.contextSeparator(c)
					continue
				}
				if len(action.Inline) > 0 {
					if selected := t.contextInlineActions(c, &m, action); selected != "" {
						chosen = selected
					}
					continue
				}
				if len(action.Children) > 0 {
					item := m.SubmenuItem()
					t.contextItem(c, item, action)
					m.Submenu(item, func(panel n.Element) {
						width := float32(224)
						for _, child := range action.Children {
							if child.Description != "" || child.Hint != "" {
								width = min(submenuMaxWidth, t.contextMenuContentWidth(c, action.Children, 312))
								break
							}
						}
						t.PopoverSurface(c, panel, RadiusXL)
						panel.Width(width).Padding(contextMenuInset).Gap(contextMenuGap)
						t.Tokens.Elevate(panel, "floating")
						items := func() {
							for _, child := range action.Children {
								if child.ID == "" {
									t.contextSeparator(c)
									continue
								}
								entry := m.Item()
								t.contextItem(c, entry, child)
								if entry.Clicked() {
									chosen = child.ID
								}
							}
						}
						if len(action.Children) <= submenuScrollItems {
							items()
							return
						}
						// Keep the rows clear of the scrollbar.
						gutter := (n.ScrollbarStyle{}).Resolve(c.Theme()).TrackWidth
						_, height := c.Size()
						n.Scroll(c).Column().Gap(contextMenuGap).FillWidth().PaddingEnd(gutter).MaxHeight(max(0, min(submenuMaxHeight, height-24))).Children(items)
					})
					continue
				}
				c.Key(action.ID)
				item := m.Item()
				t.contextItem(c, item, action)
				if item.Clicked() {
					chosen = action.ID
				}
			}
		})
	})
	s.livePopup = popup
	// Popup can dismiss on this frame. Sample only the resulting direction,
	// so the live surface never grows again before the exit takes over.
	if !s.Open && !s.measured {
		s.present, s.target = false, false
	}
	t.advancePopupMotion(c, &s.popupMotion, s.Open)
	if popup.Valid() {
		t.paintPopupMotion(c, popup, shadow, &s.popupMotion, RadiusXL, "floating")
	} else {
		s.exitBuilt = t.contextMenuExit(c, s)
	}
	return chosen
}

func (t *Theme) contextMenuSections(c *n.Context, s *ContextMenuState, actions, footer []ContextMenuAction, render func([]ContextMenuAction)) {
	if s.ListMaxHeight > 0 {
		_, windowHeight := c.Size()
		reserved := float32(24)
		if len(footer) > 0 {
			reserved += 1 + contextMenuGap + float32(len(footer))*(12+contextMenuGap+1.5*t.UIFontSize)
		}
		height := min(s.ListMaxHeight, max(0, windowHeight-reserved))
		// Extend the viewport to the panel edge while keeping rows clear of the scrollbar.
		gutter := (n.ScrollbarStyle{}).Resolve(c.Theme()).TrackWidth
		list := n.Scroll(c).Column().Gap(contextMenuGap).TrackScroll(&s.listScroll).FillWidth().Shrink(0).MaxHeight(height).
			PaddingStart(contextMenuInset).PaddingEnd(gutter)
		background := t.Tokens.Color("popover")
		list.DrawOver(func(p *n.Painter, rect n.Rect) {
			paintDialogScrollEdges(p, rect, &s.listScroll, background)
		}).Children(func() {
			render(actions)
		})
	} else {
		render(actions)
	}
	if len(footer) > 0 {
		if s.ListMaxHeight > 0 {
			// The list already ends at its viewport edge, so the separator sits directly below it.
			n.Column(c).FillWidth().Shrink(0).PaddingX(contextMenuInset).Gap(contextMenuGap).Children(func() {
				t.contextSeparator(c)
				render(footer)
			})
		} else {
			t.contextSeparator(c)
			render(footer)
		}
	}
}

// ContextMenuExit finishes closing a menu whose trigger may be gone, such as
// the row of an archived Chat. Build it at the application overlay root. It
// leaves the exit to the trigger while that is still built.
func (t *Theme) ContextMenuExit(c *n.Context, s *ContextMenuState) {
	if s.exitBuilt {
		s.exitBuilt = false
		return
	}
	t.contextMenuExit(c, s)
}

// contextMenuExit paints the closing surface and reports whether it did. It
// never holds focus or catches pointer events.
func (t *Theme) contextMenuExit(c *n.Context, s *ContextMenuState) bool {
	// MyGo can dismiss after building the live popup. Its handle is only
	// valid for that build pass, even when consecutive passes share a clock tick.
	if s.Open || !s.present || s.livePopup.Valid() {
		return false
	}
	if !s.measured {
		s.present, s.target = false, false
		return false
	}
	t.advancePopupMotion(c, &s.popupMotion, false)
	if !s.present {
		return false
	}
	n.Overlay(c, func() {
		shadow := n.Box(c).Key(&s.collapsed).Absolute().IgnoreInput(true).AccessHidden(true)
		panel := n.Column(c).Key(s).Absolute().Left(s.bounds.X).Top(s.bounds.Y).IgnoreInput(true).AccessHidden(true)
		t.contextSurface(c, panel, s)
		panel.Size(s.bounds.W, s.bounds.H)
		t.paintPopupMotion(c, panel, shadow, &s.popupMotion, RadiusXL, "floating")
		panel.Children(func() {
			t.contextMenuSections(c, s, s.actions, s.footer, func(actions []ContextMenuAction) {
				for _, action := range actions {
					if action.Heading {
						t.contextMenuHeading(c, action.Label)
						continue
					}
					if len(action.IconActions) > 0 {
						t.contextIconActions(c, nil, action.IconActions)
						continue
					}
					if action.ID == "" {
						t.contextSeparator(c)
						continue
					}
					if len(action.Inline) > 0 {
						t.contextInlineActions(c, nil, action)
						continue
					}
					t.contextItem(c, n.Box(c), action)
				}
			})
		})
	})
	return true
}

func (t *Theme) contextMenuHeading(c *n.Context, label string) {
	n.Text(c, label).Padding(6, 10, 4, 10).Shrink(0).SingleLine().
		FontSize(t.SmallFontSize()).FontWeight(500).TextColor(t.Tokens.Color("muted-foreground")).
		Role(n.RoleHeading).Level(3)
}

func (t *Theme) contextSeparator(c *n.Context) n.Element {
	return t.selectSeparator(c)
}
