package ui

import (
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	n "github.com/egoist/mygo/ui"
	"slices"
	"strings"
	"time"
)

type SelectOption struct {
	Value, Label string
	Icon         string
	Foreground   n.Color
	Disabled     bool
	Description  string
	// SeparatorBefore draws a divider above the option, setting an action such
	// as "Add…" apart from the choices, as every menu with a footer action does.
	SeparatorBefore bool
	// Render replaces the option body while retaining its action and semantics.
	Render func(*n.Context, n.Element)
}

// SelectChoiceOptions preserves the source trigger variants and caller panel
// width without coupling a shared field to any Composer business state.
type SelectChoiceOptions struct {
	Label                     string
	Disabled, Small, Ghost    bool
	Inline, MatchTriggerWidth bool
	AlignEnd                  bool
	PanelWidth                float32
	ChevronSize               float32
	HoverFill                 n.Color
	RenderValue               func(*n.Context, string)
	Placeholder               string
	Controlled                bool
	OnValueChange             func([]string)
}
type selectMotion struct {
	popupMotion
	open, top                      bool
	contentHeight                  float32
	scroll                         n.ScrollState
	options                        []SelectOption
	selected                       []string
	focusValue, query, pendingText string
	focusPending                   bool
	typedAt                        time.Time
	returnFocus                    n.FocusBookmark
}

// SelectChoice binds the motion Select to native listbox navigation and focus ownership.
// Its exiting copy is inert; closing the popup immediately releases keyboard ownership.
func (t *Theme) SelectChoice(c *n.Context, value *string, label string, disabled bool, options []SelectOption) n.Element {
	return t.SelectChoiceWithOptions(c, value, options, SelectChoiceOptions{Label: label, Disabled: disabled})
}

func (t *Theme) SelectChoiceWithOptions(c *n.Context, value *string, options []SelectOption, o SelectChoiceOptions) n.Element {
	values := []string{}
	if *value != "" {
		values = append(values, *value)
	}
	return t.selectChoice(c, values, options, o, false, func(next []string) {
		if !o.Controlled {
			*value = next[0]
		}
		if o.OnValueChange != nil {
			o.OnValueChange(slices.Clone(next))
		}
	})
}

// SelectChoiceMultiple retains independent selections and leaves the panel open.
// A controlled owner may reject a request without the widget overwriting its value.
func (t *Theme) SelectChoiceMultiple(c *n.Context, values *[]string, options []SelectOption, o SelectChoiceOptions) n.Element {
	return t.selectChoice(c, *values, options, o, true, func(next []string) {
		if !o.Controlled {
			*values = slices.Clone(next)
		}
		if o.OnValueChange != nil {
			o.OnValueChange(slices.Clone(next))
		}
	})
}

func (t *Theme) selectChoice(c *n.Context, values []string, options []SelectOption, o SelectChoiceOptions, multiple bool, change func([]string)) n.Element {
	root := n.Column(c).FillWidth().MinWidth(0)
	if o.Inline {
		root.NaturalWidth().MaxWidth(192).Shrink(0)
	}
	state := n.Local(root, "motion-select", func() selectMotion { return selectMotion{} })
	var trigger n.Element
	root.Children(func() {
		trigger = t.ButtonBase(c, o.Disabled).Role(n.RolePopUpButton).HasPopup(n.PopupListBox).Expanded(state.open)
		intent := "selected"
		opening := false
		if trigger.Clicked() && !o.Disabled {
			state.open = !state.open
			opening = state.open
		}
		if !o.Disabled && (trigger.Shortcut(0, n.KeyDown) || trigger.Shortcut(0, n.KeyUp)) {
			state.open, opening = true, !state.open
			intent = "first"
			if c.KeyDown(n.KeyUp) {
				intent = "last"
			}
		}
		if opening {
			trigger.Focus()
			state.returnFocus = c.SaveFocus()
			enabled := make([]SelectOption, 0, len(options))
			for _, option := range options {
				if !option.Disabled {
					enabled = append(enabled, option)
				}
			}
			if len(enabled) > 0 {
				state.focusValue = enabled[0].Value
				if intent == "last" {
					state.focusValue = enabled[len(enabled)-1].Value
				}
				if intent == "selected" {
					for _, option := range enabled {
						if slices.Contains(values, option.Value) {
							state.focusValue = option.Value
							break
						}
					}
				}
				state.focusPending = true
			}
			state.query, state.pendingText = "", ""
		}
		if trigger.Clicked() {
			trigger.Focus()
		}
		if o.Disabled {
			state.open = false
		}
		t.SelectTrigger(c, trigger, o, state.open)
		labels := make([]string, 0, len(values))
		for _, value := range values {
			label := value
			for _, option := range options {
				if option.Value == value {
					label = option.Label
					break
				}
			}
			labels = append(labels, label)
		}
		text := strings.Join(labels, ", ")
		if text == "" {
			text = o.Placeholder
			if text == "" {
				text = "Select"
			}
		}
		trigger.Children(func() {
			if o.RenderValue != nil {
				o.RenderValue(c, text)
			} else if multiple && len(labels) > 0 {
				n.Row(c).Grow(1).MinWidth(0).Gap(6).Clip().Children(func() {
					for i, label := range labels {
						if i > 0 {
							n.Text(c, ",").AccessHidden(true)
						}
						n.Text(c, label).SingleLine()
					}
				})
			} else {
				label := n.Text(c, text).Grow(1).MinWidth(0).SingleLine()
				if len(values) == 0 {
					label.TextColor(t.Tokens.Color("muted-foreground"))
				}
			}
			t.SelectChevron(c, trigger, state.open, o.ChevronSize)
		})
		if state.open && !state.present {
			state.start(c, false)
			state.scroll = n.ScrollState{}
		}
		if !state.open && !state.measured {
			state.present = false
		}
		t.advancePopupMotion(c, &state.popupMotion, state.open)
		if !state.present {
			return
		}
		var shadow n.Element
		n.Overlay(c, func() {
			shadow = n.Box(c).Key(&state.collapsed).Absolute().Size(0, 0).IgnoreInput(true).AccessHidden(true)
		})
		const gap = 8
		style := func(panel n.Element) {
			viewportWidth, _ := c.Size()
			panel.Column().NaturalWidth().MinWidth(128).MaxWidth(max(float32(0), viewportWidth-32)).Radius(RadiusXL).Clip().Padding(4).Gap(4).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("popover")).TextColor(t.Tokens.Color("popover-foreground"))
			if o.MatchTriggerWidth {
				panel.MinWidth(0).Width(trigger.Bounds().W)
			} else if o.PanelWidth > 0 {
				viewport, _ := c.Size()
				panel.MinWidth(min(float32(128), o.PanelWidth)).Width(min(o.PanelWidth, max(0, viewport-32)))
			}
		}
		attach := func(panel n.Element) {
			if o.AlignEnd {
				if state.top {
					panel.AttachTo(trigger, n.AnchorTopRight, n.AnchorBottomRight).Margin(0, 0, gap, 0)
				} else {
					panel.AttachTo(trigger, n.AnchorBottomRight, n.AnchorTopRight).Margin(gap, 0, 0, 0)
				}
			} else if state.top {
				panel.AttachTo(trigger, n.AnchorTopLeft, n.AnchorBottomLeft).Margin(0, 0, gap, 0)
			} else {
				panel.AttachTo(trigger, n.AnchorBottomLeft, n.AnchorTopLeft).Margin(gap, 0, 0, 0)
			}
		}
		if !state.open {
			n.Overlay(c, func() {
				b := state.bounds
				panel := n.Column(c).Key(state).Absolute().Left(b.X).Top(b.Y).IgnoreInput(true).AccessHidden(true)
				style(panel)
				panel.Size(b.W, b.H).Children(func() {
					n.Scroll(c).Column().FillWidth().FillHeight().TrackScroll(&state.scroll).Gap(4).Children(func() {
						for _, option := range state.options {
							if option.SeparatorBefore {
								t.selectSeparator(c)
							}
							t.selectOption(c, n.Row(c).Disabled(option.Disabled), option, slices.Contains(state.selected, option.Value))
						}
					})
				})
				t.paintPopupMotion(c, panel, shadow, &state.popupMotion, 14, "floating")
			})
			return
		}
		panel := n.PopoverBase(c, trigger, &state.open, func(panel n.Element) {
			t.observeTransientInput(panel)
			panel.Role(n.RoleListBox).Label(o.Label).Multiselectable(multiple)
			style(panel)
			_, viewportHeight := c.Size()
			anchor := trigger.Bounds()
			roomBelow, roomAbove := viewportHeight-anchor.Y-anchor.H-16, anchor.Y-16
			estimated := state.contentHeight
			if estimated <= 0 {
				estimated = float32(len(options))*(t.UIFontSize*1.5+16) + 6
			}
			state.top = estimated > roomBelow && roomAbove > roomBelow
			available := roomBelow
			if state.top {
				available = roomAbove
			}
			attach(panel)
			panel.MaxHeight(max(float32(0), available))
			// Keep row layout and scrolling at their final size throughout the reveal.
			n.Scroll(c).Column().TrackScroll(&state.scroll).FillWidth().Shrink(0).MaxHeight(max(float32(0), available-8)).Gap(4).Children(func() {
				enabled := []n.Element{}
				enabledValues := []string{}
				active := -1
				contentHeight := float32(10)
				for i, option := range options {
					if option.SeparatorBefore {
						contentHeight += t.selectSeparator(c).Bounds().H + 4
					}
					item := t.ButtonBase(c.Key(option.Value), option.Disabled || o.Disabled).Role(n.RoleOption).TabStop(false).AccessSelected(slices.Contains(values, option.Value))
					t.selectOption(c, item, option, slices.Contains(values, option.Value))
					contentHeight += item.Bounds().H
					if i > 0 {
						contentHeight += 4
					}
					item.HandleInput(func(event n.InputEvent) bool {
						if event.Kind == n.InputKeyDown && event.Key == n.KeyTab && (event.Mods == 0 || event.Mods == n.Shift) {
							state.open = false
							// Restore the trigger before native Tab traversal; popup options are
							// not Tab stops, so traversal continues in the surrounding form.
							state.returnFocus.Restore(c)
							c.Invalidate()
							return false
						}
						if event.Kind == n.InputText && event.Text != "" && event.Text != " " {
							if event.Time.Sub(state.typedAt) >= 500*time.Millisecond {
								state.query = ""
							}
							state.typedAt = event.Time
							state.pendingText += event.Text
							return true
						}
						return false
					})
					if !option.Disabled {
						if item.Focused() {
							active = len(enabled)
						}
						enabled = append(enabled, item)
						enabledValues = append(enabledValues, option.Value)
					}
					if item.Clicked() && !option.Disabled && !o.Disabled {
						item.Focus()
						next := []string{option.Value}
						if multiple {
							next = slices.Clone(values)
							if at := slices.Index(next, option.Value); at >= 0 {
								next = slices.Delete(next, at, at+1)
							} else {
								next = append(next, option.Value)
							}
						}
						change(next)
						if !multiple {
							state.open = false
							trigger.Focus()
						}
					}
				}
				if contentHeight > 10 && state.contentHeight != contentHeight {
					state.contentHeight = contentHeight
					c.AnimationFrame()
				}
				nextFocus := -1
				if state.focusPending {
					nextFocus = slices.Index(enabledValues, state.focusValue)
					state.focusPending = false
				}
				if len(enabled) > 0 {
					if panel.Shortcut(0, n.KeyDown) {
						nextFocus = (active + 1) % len(enabled)
					}
					if panel.Shortcut(0, n.KeyUp) {
						nextFocus = (active - 1 + len(enabled)) % len(enabled)
						if active < 0 {
							nextFocus = len(enabled) - 1
						}
					}
					if panel.Shortcut(0, n.KeyHome) {
						nextFocus = 0
					}
					if panel.Shortcut(0, n.KeyEnd) {
						nextFocus = len(enabled) - 1
					}
				}
				if state.pendingText != "" {
					state.query += strings.ToLower(state.pendingText)
					state.pendingText = ""
					for _, option := range options {
						if !option.Disabled && strings.HasPrefix(strings.ToLower(option.Label), state.query) {
							nextFocus = slices.Index(enabledValues, option.Value)
							break
						}
					}
				}
				if nextFocus >= 0 {
					enabled[nextFocus].Focus().ScrollIntoView()
				}
				if panel.OverlayShortcut(0, n.KeyEscape) {
					state.open = false
					trigger.Focus()
				}
			})
			b := panel.Bounds()
			originY := anchor.Y + anchor.H
			if b.Y < anchor.Y {
				originY = anchor.Y
			}
			state.measure(c, b, anchor.X+anchor.W/2, originY)
			state.options = append(state.options[:0], options...)
			state.selected = slices.Clone(values)
		})
		t.paintPopupMotion(c, panel, shadow, &state.popupMotion, 14, "floating")
		if !state.open {
			c.AnimationFrame()
		}
	})
	trigger.Expanded(state.open)
	return trigger
}
func (t *Theme) selectOption(c *n.Context, item n.Element, option SelectOption, selected bool) {
	item.Label(option.Label).FocusRing(false).Shrink(0).FillWidth().Padding(6, 10).Radius(RadiusLG).Gap(8).Row().AlignItems(n.Center).FontSize(t.UIFontSize).LineHeight(1.5)
	rest := selectColors{}
	hover := selectColors{fill: t.Tokens.Color("state-hover")}
	if selected {
		rest.fill, hover.fill = t.Tokens.Color("state-selected"), t.Tokens.Color("state-active")
	}
	foreground := option.Foreground
	if foreground == n.Transparent {
		foreground = t.Tokens.Color("foreground")
		if t.Tokens.Dark && !selected {
			if !item.Focused() && !item.Hovered() {
				foreground = t.Tokens.Color("muted-foreground")
			}
			// Custom children inherit this color through the native text tree.
			foreground = t.color(item, "option-text", foreground, false)
		}
	}
	item.TextColor(foreground)
	t.selectHover(c, item, rest, hover, item.Focused(), func(p *n.Painter, r n.Rect, colors selectColors) {
		p.Fill(r, colors.fill, 10)
	})
	item.Children(func() {
		if option.Render != nil {
			option.Render(c, item)
		} else {
			if option.Icon != "" {
				n.Icon(c, icons.Get(option.Icon, false)).Size(16, 16)
			}
			if option.Description == "" {
				n.Text(c, option.Label).Grow(1).MinWidth(0).SingleLine()
			} else {
				n.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					n.Text(c, option.Label).FillWidth()
					n.Text(c, option.Description).FillWidth().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
				})
			}
		}
		if selected {
			n.Icon(c, icons.Get("Tick02Icon", false)).Size(14, 14)
		}
	})
}

// selectSeparator is the same hairline that divides a popover's footer.
func (t *Theme) selectSeparator(c *n.Context) n.Element {
	return n.Box(c).FillWidth().Height(1).MarginX(-4).Shrink(0).Background(t.Tokens.Color("edge")).AccessHidden(true)
}

// SelectTrigger gives a ButtonBase the shared Select trigger skin: size,
// fill, edge, hover motion, focus ring, and disabled treatment. Pickers that
// open their own popover use it so every dropdown trigger looks and responds
// alike. Children should end with SelectChevron.
func (t *Theme) SelectTrigger(c *n.Context, trigger n.Element, o SelectChoiceOptions, open bool) {
	trigger.Label(o.Label).DimDisabled(false).Height(32).FillWidth().MinWidth(0).Padding(0, 10, 0, 14).Radius(RadiusFull).Border(1, n.Transparent).TextColor(t.Tokens.Color("foreground")).FontSize(t.UIFontSize).Gap(8)
	if o.Inline {
		trigger.NaturalWidth().MaxWidth(192).Shrink(0)
	}
	if o.Small {
		trigger.Height(28).Padding(0, 8, 0, 12).Radius(RadiusXL)
	}
	t.Tokens.Elevate(trigger, "whisper")
	t.focus(trigger, false)
	if o.Ghost {
		trigger.NoShadow()
	}
	radius := float32(16)
	if o.Small {
		radius = 14
	}
	rest := selectColors{fill: t.Tokens.Color("raised"), edge: t.Tokens.Color("edge")}
	hover := selectColors{fill: t.Tokens.Color("raised-hover"), edge: t.Tokens.Color("edge-strong")}
	if open {
		rest.edge = hover.edge
	}
	if o.Ghost {
		rest, hover = selectColors{}, selectColors{fill: t.Tokens.Color("state-hover")}
		if open {
			rest.fill = t.Tokens.Color("state-selected")
			hover.fill = rest.fill
		}
	}
	if o.HoverFill != n.Transparent {
		hover.fill = o.HoverFill
	}
	t.selectHover(c, trigger, rest, hover, false, func(p *n.Painter, r n.Rect, colors selectColors) {
		p.Fill(r, colors.fill, radius)
		if colors.edge.A != 0 {
			p.Stroke(r, colors.edge, radius, 1)
		}
	})
	if o.Disabled {
		trigger.Opacity(.5).NoShadow()
	}
}

// SelectChevron draws the Select trigger's chevron, which turns over while
// the trigger's popup is open.
func (t *Theme) SelectChevron(c *n.Context, trigger n.Element, open bool, size float32) {
	if size <= 0 {
		size = 16
	}
	icon := n.Icon(c, icons.Get("ArrowDown01Icon", false)).Size(size, size).TextColor(t.Tokens.Color("muted-foreground"))
	angle := float32(0)
	if open {
		angle = 180
	}
	icon.Rotate(trigger.AnimateTo("chevron", angle, n.Animation{Spring: n.SpringOptions{Duration: 400 * time.Millisecond, Bounce: .3}}))
}

type selectColors struct{ fill, edge n.Color }

// selectHover interpolates the retained control's paint while its layout and
// accessibility tree stay stable. Reversals start at the last displayed colors.
func (t *Theme) selectHover(c *n.Context, e n.Element, rest, active selectColors, focused bool, draw func(*n.Painter, n.Rect, selectColors)) {
	type motion struct {
		from, shown, target selectColors
		started             time.Time
	}
	m := n.Local(e, "select-colors", func() motion { return motion{} })
	duration, ease := t.Tokens.Duration("motion-base"), t.Tokens.Easing("easing-standard")
	instant := c.Instant() || c.Preferences().ReduceMotion
	e.Draw(func(p *n.Painter, r n.Rect) {
		target := rest
		if e.Hovered() || focused {
			target = active
		}
		now := p.Now()
		if m.started.IsZero() || instant {
			m.shown, m.target, m.started = target, target, now
		} else if m.target != target {
			m.from, m.target, m.started = m.shown, target, now
		}
		if elapsed := now.Sub(m.started); m.shown != target && elapsed < duration {
			k := ease(float32(elapsed) / float32(duration))
			m.shown = selectColors{mixSelectColor(m.from.fill, target.fill, k), mixSelectColor(m.from.edge, target.edge, k)}
			p.AnimationFrameRate(60)
		} else {
			m.shown = target
		}
		draw(p, r, m.shown)
	})
}

// Weight RGB by opacity so a translucent fill fades without darkening.
func mixSelectColor(from, to n.Color, k float32) n.Color {
	a, b := float32(from.A)*(1-k), float32(to.A)*k
	if a+b == 0 {
		return n.Transparent
	}
	result := from.Mix(to, b/(a+b))
	result.A = uint8(a + b + .5)
	return result
}
