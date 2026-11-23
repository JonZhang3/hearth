package ui

import (
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	native "github.com/egoist/mygo/ui"
)

// CheckboxOptions preserves validation and the Field's disabled/focus context.
type CheckboxOptions struct {
	Label                                               string
	Disabled, Invalid, FieldDisabled, FieldLabelFocused bool
}

// Checkbox preserves unchecked, checked and indeterminate states. The source uses
// the same tick indicator for indeterminate, but only checked gets a primary fill.
func (t *Theme) Checkbox(c *native.Context, value *native.CheckState, o CheckboxOptions) native.Element {
	e := native.CheckboxStateBase(c, value).Label(o.Label).Disabled(o.Disabled).Cursor(t.ActionCursor(o.Disabled)).DimDisabled(false).Invalid(o.Invalid).Size(16, 16).Radius(5).Center()
	e.Children(func() {
		hit := t.expandToggleTarget(c, e, o.Label, 16, 16)
		p := t.Tokens
		fill, border, foreground, shadow := p.Color("raised"), p.Color("foreground").Alpha(.2), p.Color("foreground"), "whisper"
		if e.Hovered() || hit.Hovered() {
			border = p.Color("foreground").Alpha(.3)
		}
		if o.Invalid {
			border = p.Color("destructive")
			if p.Dark {
				border = border.Alpha(.5)
			}
		}
		if *value == native.CheckOn {
			fill, border, foreground, shadow = p.Color("primary"), p.Color("primary"), p.Color("primary-foreground"), "inset-highlight"
		}
		e.Background(t.color(e, "fill", fill, false)).Border(1, t.color(e, "border", border, false)).TextColor(foreground)
		if o.Disabled || o.FieldDisabled {
			e.Opacity(.5)
		}
		p.Elevate(e, shadow)
		t.focus(e, o.Invalid)
		if o.FieldLabelFocused {
			e.FocusRing(false)
		}
		if *value != native.CheckOff {
			native.Icon(c, icons.Get("Tick02Icon", true)).Size(14, 14).AccessHidden(true).PassThrough()
		}
	})
	return e
}

// expandToggleTarget ports the source's transparent ::after hit area without
// growing layout bounds or adding a second keyboard stop. Label activation lets
// the native control own the change, so it also respects disabled semantics.
func (t *Theme) expandToggleTarget(c *native.Context, control native.Element, label string, width, height float32) native.Element {
	hit := native.Box(c).Absolute().Left(-12).Top(-8).Size(width-2+24, height-2+16).Label(label).AccessHidden(true).Cursor(t.ActionCursor(control.IsDisabled()))
	control.LabelledBy(hit)
	return hit
}
