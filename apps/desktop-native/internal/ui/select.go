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
	Disabled     bool
	Description  string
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
	RenderValue               func(*n.Context, string)
	Placeholder               string
	Controlled                bool
	OnValueChange             func([]string)
}
type selectMotion struct {
	open, previous, present, top   bool
	changed                        time.Time
	bounds                         n.Rect
	height, contentHeight          float32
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
		trigger = n.ButtonBase(c).Role(n.RolePopUpButton).HasPopup(n.PopupListBox).Expanded(state.open)
		if t.PointerCursor != nil && !*t.PointerCursor {
			trigger.Cursor(n.CursorDefault)
		}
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
		trigger = trigger.Label(o.Label).Disabled(o.Disabled).DimDisabled(false).Height(32).FillWidth().MinWidth(0).Padding(0, 10, 0, 14).Radius(16).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("raised")).TextColor(t.Tokens.Color("foreground")).FontSize(t.UIFontSize).Gap(8)
		if o.Inline {
			trigger.NaturalWidth().MaxWidth(192).Shrink(0)
		}
		if o.Small {
			trigger.Height(28).Padding(0, 8, 0, 12).Radius(14)
		}
		if trigger.Clicked() {
			trigger.Focus()
		}
		t.Tokens.Elevate(trigger, "whisper")
		t.focus(trigger, false)
		if o.Ghost {
			trigger.NoShadow()
		}
		edge, fill := t.Tokens.Color("edge"), t.Tokens.Color("raised")
		if trigger.Hovered() || state.open {
			edge = t.Tokens.Color("edge-strong")
		}
		if trigger.Hovered() {
			fill = t.Tokens.Color("raised-hover")
		}
		if o.Ghost {
			edge, fill = n.Transparent, n.Transparent
			if trigger.Hovered() {
				fill = t.Tokens.Color("state-hover")
			}
			if state.open {
				fill = t.Tokens.Color("state-selected")
			}
		}
		trigger.BorderColor(t.color(trigger, "edge", edge, false)).Background(t.color(trigger, "fill", fill, false)).TextColor(t.color(trigger, "text", t.Tokens.Color("foreground"), false))
		if o.Disabled {
			state.open = false
			trigger.Opacity(.5).NoShadow()
		}
		if state.open != state.previous {
			state.previous = state.open
			state.changed = c.Now()
			if state.open {
				state.present = true
			}
		}
		elapsed := c.Now().Sub(state.changed)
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
			chevronSize := o.ChevronSize
			if chevronSize <= 0 {
				chevronSize = 16
			}
			icon := n.Icon(c, icons.Get("ArrowDown01Icon", false)).Size(chevronSize, chevronSize).TextColor(t.Tokens.Color("muted-foreground"))
			angle := float32(0)
			if state.open {
				angle = 180
			}
			icon.Rotate(trigger.AnimateTo("chevron", angle, n.Animation{Spring: n.SpringOptions{Duration: 400 * time.Millisecond, Bounce: .3}}))
		})
		// Keep animation channels mounted on the trigger, including while the popup exits.
		heightTarget, opacityTarget, gapTarget := float32(0), float32(0), float32(0)
		if state.open {
			heightTarget = state.height
			opacityTarget = 1
			gapTarget = 8
		}
		heightAnimation := n.Animation{Duration: 260 * time.Millisecond, Delay: 140 * time.Millisecond, Ease: n.CubicBezier(.16, 1, .3, 1)}
		opacityAnimation := n.Animation{Duration: 160 * time.Millisecond, Delay: 120 * time.Millisecond, NonMotion: true}
		gapAnimation := n.Animation{Spring: n.SpringOptions{Duration: 300 * time.Millisecond, Bounce: .1}}
		if state.open {
			heightAnimation = n.Animation{Spring: n.SpringOptions{Duration: 420 * time.Millisecond, Bounce: .14}}
			opacityAnimation = n.Animation{Duration: 180 * time.Millisecond, NonMotion: true}
			gapAnimation = n.Animation{Spring: n.SpringOptions{Duration: 600 * time.Millisecond, Bounce: .5}, Delay: 120 * time.Millisecond}
		}
		if c.Preferences().ReduceMotion {
			heightAnimation = n.Animation{Duration: 120 * time.Millisecond, NonMotion: true}
			opacityAnimation = n.Animation{Duration: 120 * time.Millisecond, NonMotion: true}
			gapTarget = 8
		}
		height := trigger.AnimateTo("panel-height", heightTarget, heightAnimation)
		opacity := trigger.AnimateTo("panel-opacity", opacityTarget, opacityAnimation)
		gap := trigger.AnimateTo("panel-gap", gapTarget, gapAnimation)
		style := func(panel n.Element) {
			viewportWidth, _ := c.Size()
			panel.Column().NaturalWidth().MinWidth(128).MaxWidth(max(float32(0), viewportWidth-32)).Height(max(0, height)).Radius(14).Clip().Padding(4).Gap(4).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("popover")).TextColor(t.Tokens.Color("popover-foreground")).Opacity(opacity)
			if o.MatchTriggerWidth {
				panel.MinWidth(0).Width(trigger.Bounds().W)
			} else if o.PanelWidth > 0 {
				viewport, _ := c.Size()
				panel.MinWidth(min(float32(128), o.PanelWidth)).Width(min(o.PanelWidth, max(0, viewport-32)))
			}
			t.Tokens.Elevate(panel, "overlay")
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
		n.PopoverBase(c, trigger, &state.open, func(panel n.Element) {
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
			// Measure the uncompressed list, not the animated panel. Clipping only
			// children preserves the panel's own shadow as CSS overflow:hidden does.
			n.Scroll(c).Column().FillWidth().Shrink(0).MaxHeight(max(float32(0), available-8)).Gap(4).Children(func() {
				enabled := []n.Element{}
				enabledValues := []string{}
				active := -1
				contentHeight := float32(10)
				for i, option := range options {
					item := n.ButtonBase(c.Key(option.Value)).Role(n.RoleOption).TabStop(false).AccessSelected(slices.Contains(values, option.Value))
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
					if !c.Preferences().ReduceMotion {
						delay := time.Duration(50+i*35) * time.Millisecond
						progress := float32(0)
						if elapsed > delay {
							progress = min(float32(1), float32(elapsed-delay)/float32(300*time.Millisecond))
							progress = float32(n.CubicBezier(.25, .1, .25, 1)(progress))
						}
						item.Opacity(progress).Translate(0, -6*(1-progress)).Blur(3 * (1 - progress))
						if progress < 1 {
							c.AnimationFrame()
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
			targetHeight := min(state.contentHeight, max(float32(0), available))
			if state.height != targetHeight {
				state.height = targetHeight
				c.AnimationFrame()
			}
			state.bounds = panel.Bounds()
			state.options = append(state.options[:0], options...)
			state.selected = slices.Clone(values)
		})
		if !state.open && state.present {
			duration := 420 * time.Millisecond
			if c.Preferences().ReduceMotion {
				duration = 120 * time.Millisecond
			}
			if elapsed >= duration && !state.previous {
				state.present = false
			} else {
				n.Overlay(c, func() {
					panel := n.Column(c).Key(state).Absolute().Width(state.bounds.W).IgnoreInput(true).AccessHidden(true)
					attach(panel)
					style(panel)
					panel.Children(func() {
						for _, option := range state.options {
							t.selectOption(c, n.Row(c), option, slices.Contains(state.selected, option.Value))
						}
					})
				})
				c.AnimationFrame()
			}
		}
	})
	trigger.Expanded(state.open)
	return trigger
}
func (t *Theme) selectOption(c *n.Context, item n.Element, option SelectOption, selected bool) {
	item.Label(option.Label).Disabled(option.Disabled).FocusRing(false).Shrink(0).FillWidth().Padding(6, 10).Radius(10).Gap(8).Row().AlignItems(n.Center).FontSize(t.UIFontSize).LineHeight(1.5)
	foreground := t.Tokens.Color("foreground")
	fill := n.Transparent
	if t.Tokens.Dark && !selected {
		foreground = t.Tokens.Color("muted-foreground")
	}
	if selected {
		fill = t.Tokens.Color("state-selected")
	}
	if item.Focused() || item.Hovered() {
		foreground = t.Tokens.Color("foreground")
		fill = t.Tokens.Color("state-hover")
		if selected {
			fill = t.Tokens.Color("state-active")
		}
	}
	item.Background(t.color(item, "option-fill", fill, false)).TextColor(t.color(item, "option-text", foreground, false))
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
					n.Text(c, option.Description).FillWidth().FontSize(t.UIFontSize - 2).TextColor(t.Tokens.Color("muted-foreground"))
				})
			}
		}
		if selected {
			n.Icon(c, icons.Get("Tick02Icon", false)).Size(14, 14)
		}
	})
}
