package ui

import native "github.com/egoist/mygo/ui"

// SwitchOptions corresponds to the original Switch's two sizes and validation state.
type SwitchOptions struct {
	Label                    string
	Small, Disabled, Invalid bool
}

// Switch draws the original track and thumb on a keyboard-accessible native base.
func (t *Theme) Switch(c *native.Context, value *bool, o SwitchOptions) native.Element {
	e := native.SwitchBase(c, value).Label(o.Label).Disabled(o.Disabled).DimDisabled(false).Invalid(o.Invalid)
	if t.PointerCursor != nil && !*t.PointerCursor {
		e.Cursor(native.CursorDefault)
	}
	width, height, thumb := float32(32), float32(18.4), float32(16)
	if o.Small {
		width, height, thumb = 24, 14, 12
	}
	p := t.Tokens
	fill, thumbColor, shadow := p.Color("state-active"), native.RGB(255, 255, 255), "inset-edge"
	if *value {
		fill, shadow = p.Color("primary"), "inset-highlight"
	}
	if p.Dark {
		thumbColor = p.Color("foreground")
		if *value {
			thumbColor = p.Color("primary-foreground")
		}
	}
	border := native.Transparent
	if o.Invalid {
		border = p.Color("destructive")
		if p.Dark {
			border = border.Alpha(.5)
		}
	}
	e.Size(width, height).Padding(0).Radius(999).Border(1, border).Background(t.color(e, "fill", fill, false))
	if o.Disabled {
		e.Opacity(.5)
	}
	p.Elevate(e, shadow)
	t.focus(e, o.Invalid)
	position := float32(0)
	if *value {
		position = thumb - 2
	}
	// transition-transform inherits Tailwind's default 150ms cubic-bezier(.4,0,.2,1).
	position = e.AnimateTo("thumb", position, native.Animation{Duration: p.Duration("motion-base"), Ease: native.CubicBezier(.4, 0, .2, 1)})
	e.Children(func() {
		knob := native.Box(c).Size(thumb, thumb).Radius(999).Background(thumbColor).Translate(position, 0)
		p.Elevate(knob, "thumb")
		expandToggleTarget(c, e, o.Label, width, height)
	})
	return e
}
