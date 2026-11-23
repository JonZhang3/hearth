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
	e := native.TextInputBase(c, value).Height(32).WidthPercent(100).MinWidth(0).Padding(4, 12).Radius(RadiusFull)
	t.field(c, e, o, 999)
	return e
}

// Textarea grows with content, retaining the source minimum height and bare variant.
func (t *Theme) Textarea(c *native.Context, value *string, o FieldOptions) native.Element {
	// MyGo treats a zero maximum as unwrapped paragraph height. Use its largest
	// bound so field-sizing:content also grows for soft-wrapped paragraphs.
	e := native.TextAreaBase(c, value).MinHeight(64).WidthPercent(100).Padding(8, 12).Radius(RadiusXL).Lines(1, math.MaxInt)
	t.field(c, e, o, 14)
	return e
}

func (t *Theme) field(c *native.Context, e native.Element, o FieldOptions, radius float32) {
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
	} else {
		p.Elevate(e, "whisper")
	}
	if o.Invalid {
		border = p.Color("destructive")
		if p.Dark {
			border = border.Alpha(.5)
		}
	}
	e.Border(1, t.color(e, "border", border, false)).Background(t.color(e, "fill", background, false))
	// Browser text inputs match :focus-visible even after pointer/autofocus:
	// editing expects keyboard input. Preserve that ring independently of the
	// platform's last pointer-vs-keyboard modality.
	e.FocusRing(false)
	if e.Focused() && !o.Bare {
		color := p.Color("ring").Alpha(.7)
		if o.Invalid {
			color = p.Color("destructive").Alpha(.35)
		}
		e.DrawOver(func(painter *native.Painter, r native.Rect) {
			// Stroke lies inside its rectangle: offset 2 plus ring width 1.5.
			painter.Stroke(native.Rect{X: r.X - 3.5, Y: r.Y - 3.5, W: r.W + 7, H: r.H + 7}, color, radius+3.5, 1.5)
		})
	}
	if o.Bare {
		e.Radius(0).Border(0, native.Transparent).Background(native.Transparent).NoShadow().FocusRing(false)
	}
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
	e := native.Box(c).Height(6).WidthPercent(100).Radius(RadiusFull).Clip().Background(t.Tokens.Color("state-selected")).Role(native.RoleProgress).Label(label)
	amount := float32(0)
	if value != nil {
		amount = float32(*value)
		e.Range(0, 100, *value)
	}
	amount = e.AnimateTo("progress", amount, t.Tokens.Animation("motion-emphasis", "easing-standard"))
	e.Children(func() {
		native.Box(c).WidthPercent(100).Height(6).Background(t.Tokens.Color("primary")).TranslatePercent(amount-100, 0)
	})
	return e
}
