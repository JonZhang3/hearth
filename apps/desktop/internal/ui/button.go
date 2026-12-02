package ui

import (
	_ "embed"

	native "github.com/egoist/mygo/ui"
)

// WebButtonStyles provides themed buttons for isolated browser UI.
//
//go:embed button.css
var WebButtonStyles string

// ButtonVariant corresponds to every variant in packages/ui/src/components/button.tsx.
type ButtonVariant string

const (
	ButtonDefault          ButtonVariant = "default"
	ButtonOutline          ButtonVariant = "outline"
	ButtonSecondary        ButtonVariant = "secondary"
	ButtonGhost            ButtonVariant = "ghost"
	ButtonToggle           ButtonVariant = "toggle"
	ButtonDestructiveGhost ButtonVariant = "destructive-ghost"
	ButtonDestructive      ButtonVariant = "destructive"
	ButtonLink             ButtonVariant = "link"
)

const buttonXSPadding = 10
const buttonXSFontOffset = 2

// SmallButtonLabelWidth measures the width of a text button using size xs.
func (t *Theme) SmallButtonLabelWidth(ctx *native.Context, label string) float32 {
	width, _ := ctx.MeasureText(0, native.Span{Text: label, Font: t.UIFont, Size: t.UIFontSize - buttonXSFontOffset, Weight: 500})
	return width + 2*buttonXSPadding + 2
}

// ButtonOptions retains separate expanded, pressed and popup semantics.
// Children replaces the label for icon/compound buttons; Label remains accessible.
type ButtonOptions struct {
	Label                                          string
	Variant                                        ButtonVariant
	Size                                           string
	Disabled, Invalid, Expanded, Selected, Grouped bool
	Popup                                          native.Popup
	InlineStart, InlineEnd                         bool
	MutedForeground                                bool // Use muted text for an idle ghost button.
	Children                                       func()
}

func (t *Theme) toggleButtonColors(selected, highlighted bool) (background, foreground native.Color) {
	p := t.Tokens
	if selected {
		if highlighted {
			return p.Color("toggle-selected-hover"), p.Color("toggle-foreground")
		}
		return p.Color("toggle-selected"), p.Color("toggle-foreground")
	}
	if highlighted {
		return p.Color("state-hover"), p.Color("foreground")
	}
	return native.Transparent, p.Color("foreground")
}

// Button uses MyGo only for input/accessibility; all visuals follow the source Button.
func (t *Theme) Button(c *native.Context, o ButtonOptions) native.Element {
	e := t.ButtonBase(c, o.Disabled).Label(o.Label).DimDisabled(false).Invalid(o.Invalid)
	if o.Popup != native.Popup(0) {
		e.HasPopup(o.Popup).Expanded(o.Expanded)
	}
	if o.Variant == ButtonToggle {
		e.Role(native.RoleToggleButton).Checked(o.Selected)
	}
	active := !o.Disabled && (e.Pressed() || e.Focused() && c.KeyDown(native.KeySpace))
	hover := !o.Disabled && e.Hovered()
	press := active && o.Popup == native.Popup(0)
	p := t.Tokens
	background, foreground, border := native.Transparent, p.Color("foreground"), native.Transparent
	shadow := ""
	opacity, radius := float32(1), float32(999)
	variant := o.Variant
	if variant == "" {
		variant = ButtonDefault
	}
	switch variant {
	case ButtonDefault:
		background, foreground, shadow = p.Color("primary"), p.Color("primary-foreground"), "primary"
		if hover {
			background, shadow = p.Color("primary-emphasis"), "primary-hover"
		}
		if press {
			background, shadow = p.Color("primary-press"), "primary-press"
		}
		if o.Grouped {
			shadow = "primary-flat"
		}
		if o.Disabled {
			background, foreground, shadow, opacity = p.Color("state-selected"), p.Color("muted-foreground"), "", .7
		}
	case ButtonOutline:
		background, border, shadow = p.Color("raised"), p.Color("edge"), "whisper"
		if hover {
			background, border, shadow = p.Color("raised-hover"), p.Color("edge-strong"), "raised"
		}
		if press || o.Expanded {
			background, shadow = p.Color("sunken"), ""
		}
		if o.Grouped {
			shadow = "whisper"
		}
		if o.Disabled {
			shadow = ""
		}
	case ButtonSecondary:
		background, foreground = p.Color("secondary"), p.Color("secondary-foreground")
		if hover {
			background = p.Color("secondary-hover")
		}
		if press || o.Expanded {
			background = p.Color("secondary-press")
		}
	case ButtonGhost:
		if o.MutedForeground && !hover && !o.Expanded {
			foreground = p.Color("muted-foreground")
		}
		if hover {
			background = p.Color("state-hover")
		}
		if o.Expanded {
			background = p.Color("state-selected")
		}
		if press {
			background = p.Color("state-active")
		}
	case ButtonToggle:
		radius = 10
		background, foreground = t.toggleButtonColors(o.Selected || o.Expanded, hover)
	case ButtonDestructiveGhost:
		foreground = p.Color("muted-foreground")
		if hover {
			background, foreground = p.Color("destructive").Alpha(.1), p.Color("destructive")
		}
		if press {
			background = p.Color("destructive").Alpha(.15)
		}
		if e.FocusVisible() {
			foreground = p.Color("destructive")
		}
	case ButtonDestructive:
		amount, hoverAmount := float32(.1), float32(.15)
		if p.Dark {
			amount, hoverAmount = .18, .25
		}
		foreground, background = p.Color("destructive"), p.Color("destructive").Alpha(amount)
		if hover {
			background = p.Color("destructive").Alpha(hoverAmount)
		}
		if press {
			background = p.Color("destructive").Alpha(.2)
		}
	case ButtonLink:
		foreground = p.Color("primary")
	default:
		panic("unknown Hearth Button variant: " + variant)
	}
	if o.Disabled && variant != ButtonDefault {
		opacity = .5
	}
	if o.Invalid {
		border = p.Color("destructive")
		if p.Dark {
			border = border.Alpha(.5)
		}
	}
	height, gap, padding, font, icon, scaleTarget := float32(32), float32(6), float32(14), t.UIFontSize, false, float32(.98)
	switch o.Size {
	case "", "default":
	case "xs":
		height, gap, padding, font = 24, 4, buttonXSPadding, t.UIFontSize-buttonXSFontOffset
	case "sm":
		height, gap, padding, font = 28, 4, 12, t.UIFontSize-1.2
	case "lg":
		height, padding = 36, 16
	case "icon":
		icon = true
	case "icon-xs":
		icon, height = true, 24
	case "icon-sm":
		icon, height = true, 28
	case "icon-lg":
		icon, height = true, 36
	default:
		panic("unknown Hearth Button size: " + o.Size)
	}
	e.Height(height).Gap(gap).PaddingX(padding).Radius(radius).Border(1, t.color(e, "border", border, active)).Background(t.color(e, "fill", background, active)).TextColor(t.color(e, "text", foreground, active)).FontSize(font).FontWeight(500).LetterSpacing(-.006 * font).Opacity(opacity)
	if icon {
		e.Width(height).PaddingX(0)
		scaleTarget = .94
	}
	inlinePad := float32(10)
	if o.Size == "xs" {
		inlinePad = 8
	}
	if o.Size == "lg" {
		inlinePad = 12
	}
	if o.InlineStart {
		e.PaddingStart(inlinePad)
	}
	if o.InlineEnd {
		e.PaddingEnd(inlinePad)
	}
	if !press || o.Grouped || variant == ButtonLink {
		scaleTarget = 1
	}
	animation := p.Animation("motion-spring", "easing-spring")
	if active {
		animation = p.Animation("motion-fast", "easing-standard")
	}
	scale := e.AnimateTo("press", scaleTarget, animation)
	e.Scale(scale, scale)
	if shadow != "" {
		p.Elevate(e, shadow)
	}
	t.focus(e, o.Invalid)
	if variant == ButtonDestructive || variant == ButtonDestructiveGhost {
		e.FocusRingColor(p.Color("destructive").Alpha(.45))
	}
	var label native.Element
	e.Children(func() {
		if o.Children != nil {
			o.Children()
			return
		}
		label = native.Text(c, o.Label).MaxLines(1)
		if variant == ButtonLink && hover {
			label.Underline().UnderlineOffset(4)
		}
	})
	// Children may draw anything; a compound button names its visible text
	// with ShowsLabel. Reset each build so an icon-only frame forgets it.
	t.ShowsLabel(e, label, o.Label)
	return e
}

// visibleLabel is the text a control shows in this build, so a tooltip
// that would only repeat it can be left out.
type visibleLabel struct {
	text    string
	element native.Element
}

// ShowsLabel tells the control's tooltips that text, drawn by element, is
// visible on it. A Tooltip whose label is that text then shows only while
// element is cut short. Call it every build, after the control's children.
func (t *Theme) ShowsLabel(control, element native.Element, text string) {
	v := native.Local(control, "visible-label", func() visibleLabel { return visibleLabel{} })
	if element == (native.Element{}) {
		text = ""
	}
	*v = visibleLabel{text: text, element: element}
}
