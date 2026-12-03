package ui

import native "github.com/egoist/mygo/ui"

// SwitchOptions corresponds to the original Switch's two sizes and validation state.
type SwitchOptions struct {
	Label                    string
	Small, Disabled, Invalid bool
}

// Switch draws the original track and thumb on a keyboard-accessible native base.
func (t *Theme) Switch(c *native.Context, value *bool, o SwitchOptions) native.Element {
	e := native.SwitchBase(c, value).Label(o.Label).Disabled(o.Disabled).Cursor(t.ActionCursor(o.Disabled)).DimDisabled(false).Invalid(o.Invalid)
	width, height, thumb := float32(32), float32(18.4), float32(16)
	if o.Small {
		width, height, thumb = 24, 14, 12
	}
	p := t.Tokens
	fill, thumbColor := p.Color("state-active"), native.RGB(255, 255, 255)
	border := p.Color("edge")
	if *value {
		fill, border = p.Color("primary"), native.Transparent
	}
	if p.Dark {
		thumbColor = p.Color("foreground")
		if *value {
			thumbColor = p.Color("primary-foreground")
		}
	}
	if o.Invalid {
		border = p.Color("destructive")
		if p.Dark {
			border = border.Alpha(.5)
		}
	}
	e.Size(width, height).Padding(0).Radius(min(width, height)/2).Border(1, border).Background(t.color(e, "fill", fill, false))
	if o.Disabled {
		e.Opacity(.5)
	}
	t.focus(e, o.Invalid)
	position := float32(0)
	if *value {
		position = thumb - 2
	}
	// transition-transform inherits Tailwind's default 150ms cubic-bezier(.4,0,.2,1).
	position = e.AnimateTo("thumb", position, native.Animation{Duration: p.Duration("motion-base"), Ease: native.CubicBezier(.4, 0, .2, 1)})
	e.Children(func() {
		knob := native.Box(c).Size(thumb, thumb).Radius(thumb/2).Background(thumbColor).Translate(position, 0)
		p.Elevate(knob, "whisper")
		t.expandToggleTarget(c, e, o.Label, width, height)
	})
	return e
}
