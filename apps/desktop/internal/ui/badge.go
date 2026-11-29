package ui

import native "github.com/egoist/mygo/ui"

// BadgeOptions preserves Badge's passive span and composed anchor/button modes.
// A caller handles Clicked on the returned element; this component never opens URLs.
type BadgeOptions struct {
	Label                           string
	Variant                         ButtonVariant
	Role                            native.Role
	Invalid, InlineStart, InlineEnd bool
	Children                        func()
}

// Badge applies the source's hover rules only to the appropriate composed element.
func (t *Theme) Badge(c *native.Context, o BadgeOptions) native.Element {
	role := o.Role
	if role == native.RoleAuto {
		role = native.RoleNone
	}
	e := native.Row(c).Center().Role(role).Invalid(o.Invalid)
	interactive := o.Role == native.RoleLink || o.Role == native.RoleButton
	if interactive {
		e.Label(o.Label).Focusable().Cursor(t.ActionCursor(false))
		_ = e.Clicked()
	}
	p := t.Tokens
	fill, foreground, border := native.Transparent, p.Color("foreground"), native.Transparent
	hover := e.Hovered()
	variant := o.Variant
	if variant == "" {
		variant = ButtonDefault
	}
	switch variant {
	case ButtonDefault:
		fill, foreground = p.Color("primary"), p.Color("primary-foreground")
		if hover && o.Role == native.RoleLink {
			fill = p.Color("primary-emphasis")
		}
	case ButtonSecondary:
		fill, foreground = p.Color("secondary"), p.Color("secondary-foreground")
		if hover && o.Role == native.RoleLink {
			fill = p.Color("secondary-hover")
		}
	case ButtonDestructive:
		amount := float32(.1)
		if p.Dark {
			amount = .18
		}
		if hover && o.Role == native.RoleLink {
			amount = .15
		}
		fill, foreground = p.Color("destructive").Alpha(amount), p.Color("destructive")
	case ButtonOutline:
		fill, border = p.Color("raised"), p.Color("edge")
		if hover && o.Role == native.RoleLink {
			fill, border = p.Color("raised-hover"), p.Color("edge-strong")
		}
	case ButtonGhost:
		if hover {
			fill = p.Color("state-hover")
		}
	case ButtonLink:
		foreground = p.Color("primary")
	default:
		panic("unknown Hearth Badge variant: " + variant)
	}
	if o.Invalid {
		border = p.Color("destructive")
	}
	e.Height(20).Shrink(0).Gap(4).Padding(2, 8).Radius(RadiusFull).Clip().Border(1, t.color(e, "border", border, false)).Background(t.color(e, "fill", fill, false)).TextColor(t.color(e, "text", foreground, false)).FontSize(t.CaptionFontSize()).FontWeight(500)
	if o.InlineStart {
		e.PaddingStart(6)
	}
	if o.InlineEnd {
		e.PaddingEnd(6)
	}
	t.focus(e, o.Invalid)
	if variant == ButtonDestructive {
		e.FocusRingColor(p.Color("destructive").Alpha(.45))
	}
	e.Children(func() {
		if o.Children != nil {
			o.Children()
			return
		}
		text := native.Text(c, o.Label).MaxLines(1)
		if variant == ButtonLink && hover {
			text.Underline().UnderlineOffset(4)
		}
	})
	return e
}
