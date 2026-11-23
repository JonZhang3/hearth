package ui

import native "github.com/egoist/mygo/ui"

// ToggleOptions is separate from ButtonToggle: Toggle's intrinsic shape is a pill.
type ToggleOptions struct {
	Label, Size                                        string
	Outline, Disabled, Invalid, InlineStart, InlineEnd bool
	Children                                           func()
}

// Toggle preserves its selected state independently of any tooltip popup state.
func (t *Theme) Toggle(c *native.Context, value *bool, o ToggleOptions) native.Element {
	e := native.ToggleBase(c, value).Label(o.Label).Disabled(o.Disabled).Cursor(t.ActionCursor(o.Disabled)).DimDisabled(false).Invalid(o.Invalid)
	p := t.Tokens
	fill, foreground, border := native.Transparent, p.Color("foreground"), native.Transparent
	if o.Outline {
		fill, border = p.Color("raised"), p.Color("edge")
		p.Elevate(e, "whisper")
	}
	if e.Hovered() && !o.Disabled {
		fill = p.Color("state-hover")
		if o.Outline {
			fill, border = p.Color("raised-hover"), p.Color("edge-strong")
		}
	}
	if *value {
		fill, foreground = p.Color("toggle-selected"), p.Color("toggle-foreground")
		if e.Hovered() && !o.Disabled {
			fill = p.Color("toggle-selected-hover")
		}
	}
	if o.Invalid {
		border = p.Color("destructive")
	}
	height, padding, inline, font, radius := float32(32), float32(12), float32(10), t.UIFontSize, float32(999)
	icon := false
	switch o.Size {
	case "", "default":
	case "sm":
		height, padding, inline, font = 28, 10, 8, t.UIFontSize-1.2
	case "lg":
		height, padding, inline = 36, 14, 12
	case "icon-xs":
		height, padding, radius, icon = 24, 0, 10, true
	case "icon-sm":
		height, padding, radius, icon = 28, 0, 10, true
	default:
		panic("unknown Hearth Toggle size: " + o.Size)
	}
	borderWidth := float32(0)
	if o.Outline {
		borderWidth = 1
	}
	e.Height(height).MinWidth(height).PaddingX(padding).Gap(4).Radius(radius).Border(borderWidth, t.color(e, "border", border, false)).Background(t.color(e, "fill", fill, false)).TextColor(t.color(e, "text", foreground, false)).FontSize(font).FontWeight(500)
	if icon {
		e.Width(height)
	}
	if o.InlineStart {
		e.PaddingStart(inline)
	}
	if o.InlineEnd {
		e.PaddingEnd(inline)
	}
	if o.Disabled {
		e.Opacity(.5)
	}
	t.focus(e, o.Invalid)
	e.Children(func() {
		if o.Children != nil {
			o.Children()
		} else {
			native.Text(c, o.Label).MaxLines(1)
		}
	})
	return e
}
