package ui

import (
	"time"

	n "github.com/egoist/mygo/ui"
)

type MotionCheckboxOptions struct {
	Label, AriaLabel        string
	Disabled, Indeterminate bool
	OnCheckedChange         func(bool)
}

// MotionCheckbox is distinct from the ordinary 16-DIP Checkbox. Mixed state
// paints the primary material and toggles the caller's boolean, as in the source.
func (t *Theme) MotionCheckbox(ctx *n.Context, checked *bool, o MotionCheckboxOptions) n.Element {
	var control n.Element
	// The box is a button, which a label click only focuses; toggle it here
	// too so the caption checks it, as a native check box's does.
	labelClicked := false
	n.Row(ctx).AlignItems(n.Center).Gap(12).Children(func() {
		label := o.AriaLabel
		if label == "" {
			label = o.Label
		}
		control = t.ButtonBase(ctx, o.Disabled).Size(20, 20).Radius(RadiusSM).Center().Role(n.RoleCheckBox).Checked(*checked).Label(label).DimDisabled(false)
		if o.Indeterminate {
			control.Mixed()
		}
		show := *checked || o.Indeterminate
		fill, edge, fg := t.Tokens.Color("raised"), t.Tokens.Color("foreground").Alpha(.2), t.Tokens.Color("foreground")
		if control.Hovered() {
			edge = t.Tokens.Color("foreground").Alpha(.3)
		}
		if show {
			fill, edge, fg = t.Tokens.Color("primary"), t.Tokens.Color("primary"), t.Tokens.Color("primary-foreground")
		}
		control.Background(t.color(control, "fill", fill, false)).Border(1, t.color(control, "edge", edge, false)).TextColor(fg)
		t.focus(control, false)
		if o.Disabled {
			control.Opacity(.6)
		}
		scale := float32(1)
		if control.Pressed() && !o.Disabled {
			scale = .92
		}
		scale = control.AnimateTo("press", scale, n.Animation{Spring: n.SpringOptions{Stiffness: 500, Damping: 30, Mass: .6}})
		control.Scale(scale, scale)
		control.Children(func() {
			for _, mixed := range []bool{false, true} {
				target := float32(0)
				if show && mixed == o.Indeterminate {
					target = 1
				}
				part := n.Box(ctx.Key(mixed)).Absolute().Size(12, 12).Attach(n.AnchorCenter, n.AnchorCenter).Center().AccessHidden(true).IgnoreInput(true)
				first := n.Local(part, "first", func() bool { return false })
				if !*first {
					part.Jump("alpha", target)
					part.Jump("length", target)
					*first = true
				}
				alpha := part.AnimateTo("alpha", target, n.Animation{Duration: 160 * time.Millisecond, Ease: n.CubicBezier(.16, 1, .3, 1)})
				duration := 300 * time.Millisecond
				if mixed {
					duration = 200 * time.Millisecond
				}
				length := part.AnimateTo("length", target, n.Animation{Duration: duration, Delay: 40 * time.Millisecond, Ease: n.CubicBezier(.16, 1, .3, 1)})
				part.Opacity(alpha).Scale(.5+.5*alpha, .5+.5*alpha).Blur(4 * (1 - alpha)).Draw(func(p *n.Painter, r n.Rect) {
					s := r.W / 24
					path := new(n.Path)
					if mixed {
						path.MoveTo(r.X+6*s, r.Y+12*s).LineTo(r.X+18*s, r.Y+12*s)
					} else {
						path.MoveTo(r.X+5*s, r.Y+13*s).LineTo(r.X+9*s, r.Y+17*s).LineTo(r.X+19*s, r.Y+7*s)
					}
					path.Trim(0, length).Cap(n.RoundCap).Join(n.RoundJoin)
					p.StrokePath(path, 3*s, fg)
				})
			}
		})
		if o.Label != "" {
			text := n.Text(ctx, o.Label).FontSize(t.UIFontSize).FixedLineHeight(t.UIFontSize + 6).TextColor(t.Tokens.Color("foreground")).Unselectable()
			if o.Disabled {
				text.Opacity(.6)
			}
			control.LabelledBy(text.Cursor(t.ActionCursor(o.Disabled)))
			labelClicked = text.Clicked() && !o.Disabled
		}
	})
	if control.Clicked() || labelClicked {
		*checked = !*checked
		if o.OnCheckedChange != nil {
			o.OnCheckedChange(*checked)
		}
	}
	return control
}
