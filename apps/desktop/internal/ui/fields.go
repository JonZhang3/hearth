package ui

import (
	native "github.com/egoist/mygo/ui"
	"math"
)

// FieldOptions keeps semantic labels independent from placeholder copy.
type FieldOptions struct {
	Label, Placeholder          string
	Disabled, Invalid, ReadOnly bool
	// Bare is textareaBareClassName, for a textarea hosted in another surface.
	Bare bool
}

// Input is the native counterpart of the single-line text Input. Its bound value
// and stable element position preserve IME composition, selection and undo state.
func (t *Theme) Input(c *native.Context, value *string, o FieldOptions) native.Element {
	e := native.TextInputBase(c, value).Height(32).WidthPercent(100).MinWidth(0).Padding(4, 12).Radius(RadiusLG)
	t.field(c, e, o)
	return e
}

// Textarea grows with content, retaining the source minimum height and bare variant.
func (t *Theme) Textarea(c *native.Context, value *string, o FieldOptions) native.Element {
	// MyGo treats a zero maximum as unwrapped paragraph height. Use its largest
	// bound so field-sizing:content also grows for soft-wrapped paragraphs.
	e := native.TextAreaBase(c, value).MinHeight(64).WidthPercent(100).Padding(8, 12).Radius(RadiusLG).Lines(1, math.MaxInt)
	t.field(c, e, o)
	return e
}

func (t *Theme) field(c *native.Context, e native.Element, o FieldOptions) {
	p := t.Tokens
	// Input/Textarea use text-base below md and md:text-sm. The text tier
	// changes with the viewport without recreating the editor/IME owner.
	width, _ := c.Size()
	font, leading := t.UIFontSize, t.UIFontSize+6
	if width < 768 {
		font, leading = t.UIFontSize+2, t.UIFontSize+10
	}
	e.Label(o.Label).Placeholder(o.Placeholder).Disabled(o.Disabled).DimDisabled(false).ReadOnly(o.ReadOnly).Invalid(o.Invalid).FontSize(font).FixedLineHeight(leading).TextColor(p.Color("foreground")).PlaceholderColor(p.Color("muted-foreground"))
	if o.Bare {
		// The Composer owns this surface, edge and elevation. The editor itself
		// must match textareaBareClassName rather than nesting another input card.
		e.Border(0, native.Color{}).Background(native.Color{}).FocusRing(false)
		if o.Disabled {
			e.Opacity(.5)
		}
		return
	}
	border, background := p.Color("edge"), p.Color("raised")
	if e.Hovered() || e.Focused() {
		border = p.Color("edge-strong")
	}
	if o.Disabled {
		background = p.Color("sunken")
		e.Opacity(.5)
	}
	if o.Invalid {
		border = p.Color("destructive")
		if p.Dark {
			border = border.Alpha(.5)
		}
	}
	e.Border(1, t.color(e, "border", border, false)).Background(t.color(e, "fill", background, false))
	t.fieldFocusRing(e, e, o.Invalid, 2)
}

func (t *Theme) fieldFocusRing(surface, input native.Element, invalid bool, offset float32) {
	color := t.Tokens.Color("ring").Alpha(.7)
	if invalid {
		color = t.Tokens.Color("destructive").Alpha(.35)
	}
	surface.FocusRing(false).DrawOver(func(p *native.Painter, box native.Rect) {
		// Read focus at paint time so autofocus can set it later in the same frame.
		if input.FocusVisible() {
			const width = 1.5
			outset := offset + width
			ring := native.Rect{X: box.X - outset, Y: box.Y - outset, W: box.W + 2*outset, H: box.H + 2*outset}
			p.Stroke(ring, color, RadiusLG+outset, width)
		}
	})
}

// Separator maps horizontal/vertical and decorative semantics from the original.
func (t *Theme) Separator(c *native.Context, vertical, decorative bool) native.Element {
	e := native.Box(c).Shrink(0).Background(t.Tokens.Color("border"))
	if vertical {
		e.Width(1).AlignSelf(native.Stretch)
	} else {
		e.Height(1).WidthPercent(100)
	}
	if decorative {
		e.AccessHidden(true)
	} else {
		e.Role(native.RoleSeparator)
		if vertical {
			e.Orientation(native.Vertical)
		} else {
			e.Orientation(native.Horizontal)
		}
	}
	return e
}

// Progress retains an absent value as indeterminate accessibility state. The source
// draws that state with an empty fill, rather than inventing a looping animation.
func (t *Theme) Progress(c *native.Context, value *float64, label string) native.Element {
	return t.ProgressHeight(c, value, label, 6)
}

// ProgressHeight is a Progress bar of the given height, for compact rows.
func (t *Theme) ProgressHeight(c *native.Context, value *float64, label string, height float32) native.Element {
	e := native.Box(c).Height(height).WidthPercent(100).Radius(height / 2.0).Clip().Background(t.Tokens.Color("state-selected")).Role(native.RoleProgress).Label(label)
	amount := float32(0)
	if value != nil {
		amount = float32(*value)
		e.Range(0, 100, *value)
	}
	amount = e.AnimateTo("progress", amount, t.Tokens.Animation("motion-emphasis", "easing-standard"))
	e.Children(func() {
		native.Box(c).WidthPercent(100).Height(height).Radius(height/2.0).Background(t.Tokens.Color("primary")).TranslatePercent(amount-100, 0)
	})
	return e
}
