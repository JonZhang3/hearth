package ui

import (
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	native "github.com/egoist/mygo/ui"
)

// MorphPopoverState retains the exiting surface and the source clip tween.
// Open is caller-owned; dismissals restore focus to the actual trigger.
type MorphPopoverState struct {
	popupMotion
	contentWidth, layoutWidth float32
}

// MorphPopoverFitWidth opts into content-based sizing. Content is the
// caller's measured width, including horizontal insets and controls.
type MorphPopoverFitWidth struct {
	Min, Max, Content float32
}

// MorphPopoverOptions retains caller-specific radius, focus, and edge clearance.
type MorphPopoverOptions struct {
	Radius, CollisionPadding float32
	TrapFocus                bool
	Unpadded                 bool
	Above                    bool
	AlignEnd                 bool
	FitWidth                 *MorphPopoverFitWidth
}

// MorphPopover anchors the shared popup animation to the trigger. MyGo
// supplies collision placement and outside-press dismissal.
func (t *Theme) MorphPopover(c *native.Context, s *MorphPopoverState, anchor native.Element, open *bool, width float32, label string, content func(), options ...MorphPopoverOptions) {
	option := MorphPopoverOptions{Radius: RadiusXL, CollisionPadding: 8}
	if len(options) > 0 {
		option = options[0]
	}
	if *open && !s.present {
		s.start(c)
		s.contentWidth, s.layoutWidth = 0, 0
	}
	if !*open && !s.measured {
		s.present, s.target = false, false
	}
	if !s.present {
		return
	}
	if fit := option.FitWidth; fit != nil && *open {
		s.contentWidth = max(s.contentWidth, fit.Content)
		width = max(fit.Min, s.contentWidth)
		if fit.Max > 0 {
			width = min(width, max(fit.Min, fit.Max))
		}
		if viewportWidth, _ := c.Size(); viewportWidth > 0 {
			width = min(width, max(1, viewportWidth-2*option.CollisionPadding))
		}
		if s.layoutWidth != width {
			// The shadow uses Bounds from the last layout. Read the new
			// geometry on another frame even after the animation settles.
			s.layoutWidth = width
			c.AnimationFrame()
		}
	}
	closing := !*open && s.target
	if closing {
		anchor.Focus()
	}
	t.advancePopupMotion(c, &s.popupMotion, *open)
	if !s.present {
		return
	}
	var shadow native.Element
	native.Overlay(c, func() {
		shadow = native.Box(c).Key(&s.collapsed).Absolute().Size(0, 0).IgnoreInput(true).AccessHidden(true)
	})
	visible := true
	panel := native.PopoverBase(c, anchor, &visible, func(panel native.Element) {
		panel.IgnoreInput(!*open)
		t.observeTransientInput(panel)
		t.PopoverSurface(c, panel, option.Radius)
		panel.Key(label).Column().Width(width).MaxWidthPercent(100).Margin(PopupTriggerGap, 0, 0, 0).Padding(4).AttachEdgeMargin(option.CollisionPadding).FontSize(t.UIFontSize).Role(native.RoleDialog).Label(label).AccessHidden(!*open)
		if option.Unpadded {
			panel.Padding(0)
		}
		if option.Above {
			panel.AttachTo(anchor, native.AnchorTopStart, native.AnchorBottomStart).Margin(0, 0, PopupTriggerGap, 0)
			if option.AlignEnd {
				panel.AttachTo(anchor, native.AnchorTopEnd, native.AnchorBottomEnd)
			}
		}
		bounds, a := panel.Bounds(), anchor.Bounds()
		// MyGo flips beside an anchor but does not shift on that same axis
		// when neither side fits. Match Floating UI's viewport collision shift.
		_, viewportHeight := c.Size()
		layout := panel.LayoutBounds()
		if layout.H > 0 {
			shiftedY := max(option.CollisionPadding, min(layout.Y, viewportHeight-option.CollisionPadding-layout.H))
			panel.Translate(0, shiftedY-layout.Y)
		}
		if *open || closing && option.FitWidth != nil {
			originY := a.Y + a.H
			if bounds.Y < a.Y {
				originY = a.Y
			}
			if *open {
				s.measure(c, bounds, a.X+a.W/2, originY)
			}
			if option.FitWidth != nil && s.measured && bounds.W > 0 && bounds.H > 0 {
				// The last layout may already reflect a newly expanded width.
				s.bounds = bounds
				s.setCollapseBounds(bounds, a.X+a.W/2, originY)
			}
		}
		if !*open && s.measured {
			panel.Size(s.bounds.W, s.bounds.H)
		}
		if !option.TrapFocus {
			content()
			return
		}
		// A popover's own panel takes the focus order of its anchor, so Tab
		// would find nothing in a panel that is modal itself.
		body := native.Column(c).FillWidth().MinWidth(0).Shrink(1).MinHeight(0)
		if *open {
			t.Modal(body)
		}
		body.Children(content)
	})
	t.paintPopupMotion(c, panel, shadow, &s.popupMotion, option.Radius, "floating")
	if *open != s.target {
		c.AnimationFrame()
	}
	if !visible && *open {
		*open = false
		anchor.Focus()
		c.AnimationFrame()
	}
}

// PopoverOption is the original title picker's option surface. The selected
// check is independent of hover, so moving focus never misrepresents selection.
func (t *Theme) PopoverOption(c *native.Context, id, label string, selected, disabled bool, icon func()) native.Element {
	return t.popoverOption(c, id, label, selected, disabled, true, icon)
}

func (t *Theme) popoverOption(c *native.Context, id, label string, selected, disabled, highlight bool, icon func()) native.Element {
	e := t.ButtonBase(c, disabled).Key(id).Label(label).Role(native.RoleOption).AccessSelected(selected).DimDisabled(false).FillWidth().Padding(6, 10).Radius(RadiusLG).Row().Gap(8).Justify(native.Start).AlignItems(native.Center).FontSize(t.UIFontSize)
	if highlight && (e.Hovered() || e.Focused() || selected) {
		e.Background(t.Tokens.Color("state-hover"))
	}
	t.focus(e, true)
	e.Children(func() {
		if icon != nil {
			icon()
		}
		native.Text(c, label).Grow(1).MinWidth(0).SingleLine()
		native.Box(c).Size(16, 16).Children(func() {
			if selected {
				native.Icon(c, icons.Get("Tick02Icon", false)).Size(16, 16)
			}
		})
	})
	return e
}

type PopoverListOption struct {
	ID, Label, Description string
	Icon                   func()
}

type popoverListState struct {
	open, keyboard     bool
	pointerX, pointerY float32
	pointerOver        bool
	highlight          menuHighlight
}

// PopoverOptionsList keeps hover and keyboard focus on a single shared backdrop.
func (t *Theme) PopoverOptionsList(c *native.Context, label, selected string, open bool, options []PopoverListOption) string {
	list := native.Column(c).FillWidth().Role(native.RoleListBox).Label(label)
	state := native.Local(list, "option-highlight", func() popoverListState { return popoverListState{} })
	firstFrame := open && !state.open
	state.open = open
	var choice string
	list.Children(func() {
		native.Scroll(c).FillWidth().MaxHeight(360).Children(func() {
			rows := native.Column(c).FillWidth()
			rows.Children(func() {
				x, y, over := list.PointerPosition()
				if over && (!state.pointerOver || x != state.pointerX || y != state.pointerY) {
					state.keyboard = false
				}
				state.pointerX, state.pointerY, state.pointerOver = x, y, over
				layer := native.Box(c.Key("highlight")).Absolute().IgnoreInput(true).AccessHidden(true)
				elements := make([]native.Element, 0, len(options))
				selectedIndex, focusedIndex, hoverIndex, next := -1, -1, -1, -1
				for i, option := range options {
					isSelected := option.ID == selected
					e := t.popoverOption(c, option.ID, option.Label, isSelected, !open, false, option.Icon).Description(option.Description)
					elements = append(elements, e)
					if isSelected {
						selectedIndex = i
					}
					if e.Hovered() {
						hoverIndex = i
					}
					if e.Focused() {
						focusedIndex = i
						switch {
						case e.Shortcut(0, native.KeyDown):
							next = min(i+1, len(options)-1)
						case e.Shortcut(0, native.KeyUp):
							next = max(i-1, 0)
						case e.Shortcut(0, native.KeyHome):
							next = 0
						case e.Shortcut(0, native.KeyEnd):
							next = len(options) - 1
						}
					}
					if e.Clicked() {
						choice = option.ID
					}
				}
				if firstFrame && len(elements) > 0 {
					next = max(selectedIndex, 0)
				}
				if next >= 0 {
					state.keyboard = true
				}
				highlight := selectedIndex
				if focusedIndex >= 0 {
					highlight = focusedIndex
				}
				if hoverIndex >= 0 && !state.keyboard {
					highlight = hoverIndex
				}
				if next >= 0 {
					elements[next].Focus().ScrollIntoView()
					highlight = next
				}
				if highlight >= 0 {
					state.highlight.follow(c, rows, elements[highlight], false)
					t.drawMenuHighlight(layer, state.highlight)
				}
			})
		})
	})
	return choice
}
