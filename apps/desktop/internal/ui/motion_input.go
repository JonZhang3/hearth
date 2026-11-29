package ui

import (
	"time"

	n "github.com/egoist/mygo/ui"
)

type MotionInputOptions struct {
	FieldOptions
	Error, Success, ReserveErrorLine bool
	ErrorMessage                     string
	LeftIcon, RightIcon              func(*n.Context)
}
type motionInputState struct {
	error    bool
	shake    time.Time
	message  string
	presence DialogState
}

// MotionInput keeps the editor mounted while validation shakes its surrounding
// material. Error presence and success drawing never replace its IME/undo owner.
func (t *Theme) MotionInput(ctx *n.Context, value *string, o MotionInputOptions) n.Element {
	var input n.Element
	root := n.Column(ctx).FillWidth().MinWidth(0).Gap(6)
	state := n.Local(root, "validation", func() motionInputState { return motionInputState{} })
	hasError := o.Error || o.ErrorMessage != ""
	if hasError && !state.error {
		state.shake = ctx.Now()
	}
	state.error = hasError
	root.Children(func() {
		var label n.Element
		if o.Label != "" {
			label = n.Text(ctx.Key("label"), o.Label).PaddingX(4).FontSize(t.UIFontSize).FixedLineHeight(t.UIFontSize + 6).FontWeight(500).TextColor(t.Tokens.Color("foreground"))
		}
		field := n.Box(ctx.Key("field")).FillWidth().Height(44).Radius(RadiusFull).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("raised"))
		t.Tokens.Elevate(field, "whisper")
		if o.Disabled {
			field.Opacity(.6)
		}
		if !state.shake.IsZero() && !ctx.Preferences().ReduceMotion {
			elapsed := ctx.Now().Sub(state.shake)
			if elapsed < 450*time.Millisecond {
				phase := float32(elapsed) / float32(450*time.Millisecond)
				field.Translate(burstInterpolate(phase, []float32{0, 1.0 / 6, 2.0 / 6, 3.0 / 6, 4.0 / 6, 5.0 / 6, 1}, []float32{0, -6, 6, -4, 4, -2, 0}), 0)
				ctx.AnimationFrame()
			}
		}
		field.Children(func() {
			left, right := float32(14), float32(14)
			if o.LeftIcon != nil {
				left = 40
			}
			if o.RightIcon != nil || o.Success {
				right = 40
			}
			input = t.Input(ctx.Key("input"), value, FieldOptions{Label: o.Label, Placeholder: o.Placeholder, Disabled: o.Disabled, ReadOnly: o.ReadOnly, Bare: true}).Fill().Padding(0, right, 0, left).Invalid(hasError).FontSize(t.TitleFontSize()).FixedLineHeight(24).PlaceholderColor(t.Tokens.Color("faint-foreground")).Opacity(1)
			if label.Valid() {
				input.LabelledBy(label)
			}
			if o.LeftIcon != nil {
				n.Box(ctx).Absolute().Left(12).TopPercent(50).TranslatePercent(0, -50).Size(16, 16).TextColor(t.Tokens.Color("muted-foreground")).IgnoreInput(true).AccessHidden(true).Children(func() { o.LeftIcon(ctx) })
			}
			if o.Success {
				mark := n.Box(ctx.Key("success")).Absolute().Right(14).TopPercent(50).TranslatePercent(0, -50).Size(20, 20).IgnoreInput(true).AccessHidden(true)
				first := n.Local(mark, "initial", func() bool { return false })
				if !*first {
					mark.Jump("length", 0)
					*first = true
				}
				length := mark.AnimateTo("length", 1, n.Animation{Duration: 350 * time.Millisecond, Ease: n.CubicBezier(0, 0, .58, 1)})
				mark.Draw(func(p *n.Painter, r n.Rect) {
					s := r.W / 24
					path := new(n.Path).MoveTo(r.X+5*s, r.Y+12.5*s).LineTo(r.X+9.5*s, r.Y+17*s).LineTo(r.X+19*s, r.Y+7.5*s).Cap(n.RoundCap).Join(n.RoundJoin).Trim(0, length)
					p.StrokePath(path, 2.5*s, t.Tokens.Color("success"))
				})
			} else if o.RightIcon != nil {
				n.Box(ctx.Key("right")).Absolute().Right(0).Top(0).Height(44).MinWidth(44).Center().TextColor(t.Tokens.Color("muted-foreground")).Children(func() { o.RightIcon(ctx) })
			}
		})
		edge, ring := t.Tokens.Color("edge"), n.Transparent
		if field.Hovered() {
			edge = t.Tokens.Color("edge-strong")
		}
		if input.Focused() {
			edge, ring = t.Tokens.Color("edge-strong"), t.Tokens.Color("ring").Alpha(.7)
		}
		if hasError {
			edge, ring = t.Tokens.Color("destructive"), t.Tokens.Color("destructive").Alpha(.35)
		}
		field.BorderColor(t.color(field, "edge", edge, false))
		ring = field.AnimateColor("outline", ring, n.Animation{Duration: 200 * time.Millisecond, Ease: n.CubicBezier(.22, 1, .36, 1)})
		field.DrawOver(func(p *n.Painter, r n.Rect) {
			p.Stroke(n.Rect{X: r.X - 3.5, Y: r.Y - 3.5, W: r.W + 7, H: r.H + 7}, ring, 999, 1.5)
		})
		field.Clip()
		if o.ErrorMessage != "" {
			state.message = o.ErrorMessage
		}
		present := state.presence.updateDuration(ctx, o.ErrorMessage != "", true, 200*time.Millisecond)
		if present || o.ReserveErrorLine {
			n.Column(ctx.Key("error-space")).FillWidth().Children(func() {
				if present {
					message := n.Text(ctx.Key("error"), state.message).PaddingX(4).FontSize(t.CaptionFontSize()).FixedLineHeight(t.UIFontSize + 2).TextColor(t.Tokens.Color("destructive")).Role(n.RoleAlert).Opacity(state.presence.progress)
					if !ctx.Preferences().ReduceMotion {
						message.Translate(0, -4*(1-state.presence.progress)).Blur(4 * (1 - state.presence.progress))
					}
					if o.ErrorMessage != "" {
						input.DescribedBy(message)
					}
				}
			}).MinHeight(func() float32 {
				if o.ReserveErrorLine {
					return 16
				}
				return 0
			}())
		}
	})
	return input
}
