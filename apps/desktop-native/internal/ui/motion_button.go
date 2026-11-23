package ui

import (
	"time"

	n "github.com/egoist/mygo/ui"
)

// MotionButtonOptions maps the separate motion/button API, whose sizes and
// materials intentionally differ from the ordinary shared Button.
type MotionButtonOptions struct {
	Label, Variant, Size string
	Disabled, Ripple     bool
	NoHover              bool
	PressScale           float32
	Children             func()
}

type buttonRipple struct {
	x, y, size float32
	started    time.Time
}

// MotionButton preserves one native action owner while decorating hover/press.
func (t *Theme) MotionButton(ctx *n.Context, o MotionButtonOptions) n.Element {
	e := t.ButtonBase(ctx, o.Disabled).Label(o.Label).DimDisabled(false).FontWeight(500)
	height, padding, gap, font := float32(40), float32(20), float32(8), t.UIFontSize
	switch o.Size {
	case "sm":
		height, padding, gap, font = 32, 12, 6, (t.UIFontSize - 2)
	case "lg":
		height, padding, gap, font = 48, 24, 10, (t.UIFontSize + 2)
	}
	e.Height(height).PaddingX(padding).Gap(gap).FontSize(font).Radius(RadiusFull)
	if o.Size == "icon" {
		e.Size(32, 32).Padding(0).Radius(RadiusLG)
	}
	fill, foreground, edge, shadow := n.Transparent, t.Tokens.Color("foreground"), n.Transparent, ""
	hover := e.Hovered() && !o.Disabled
	switch o.Variant {
	case "", "primary":
		fill, foreground, shadow = t.Tokens.Color("primary"), t.Tokens.Color("primary-foreground"), "primary"
		if hover {
			fill, shadow = t.Tokens.Color("primary-emphasis"), "primary-hover"
		}
		if e.Pressed() && !o.Disabled {
			fill, shadow = t.Tokens.Color("primary-press"), "primary-press"
		}
		if o.Disabled {
			fill, foreground, shadow = t.Tokens.Color("state-selected"), t.Tokens.Color("muted-foreground"), ""
		}
	case "secondary":
		fill, edge = t.Tokens.Color("card"), t.Tokens.Color("border")
	case "outline":
		edge = t.Tokens.Color("border")
		if hover {
			fill = t.Tokens.Color("primary").Alpha(.05)
		}
	case "ghost":
		foreground = t.Tokens.Color("muted-foreground")
		if hover {
			fill, foreground = t.Tokens.Color("primary").Alpha(.05), t.Tokens.Color("foreground")
		}
	default:
		panic("unknown MotionButton variant: " + o.Variant)
	}
	e.Background(t.color(e, "fill", fill, false)).Border(1, t.color(e, "edge", edge, false)).TextColor(t.color(e, "foreground", foreground, false))
	if shadow != "" {
		t.Tokens.Elevate(e, shadow)
	}
	if o.Disabled {
		e.Opacity(.5)
	}
	scale := float32(1)
	if !o.Disabled && !ctx.Preferences().ReduceMotion {
		if hover && ctx.Preferences().Hover() && !o.NoHover {
			scale = 1.02
		}
		if e.Pressed() {
			scale = o.PressScale
			if scale == 0 {
				scale = .93
			}
		}
	}
	scale = e.AnimateTo("motion-press", scale, n.Animation{Spring: n.SpringOptions{Stiffness: 500, Damping: 30, Mass: .6}})
	e.Scale(scale, scale)
	t.focus(e, false)
	var ripples *[]buttonRipple
	if o.Ripple && !ctx.Preferences().ReduceMotion {
		ripples = n.Local(e, "ripples", func() []buttonRipple { return nil })
		e.Clip().ObserveInput(func(event n.InputEvent) {
			if event.Kind == n.InputPointerDown && !o.Disabled {
				bounds := e.LayoutBounds()
				*ripples = append(*ripples, buttonRipple{event.X, event.Y, max(bounds.W, bounds.H) * 2, ctx.Now()})
			}
		})
	}
	e.Children(func() {
		if o.Children != nil {
			o.Children()
		} else {
			n.Text(ctx, o.Label).SingleLine()
		}
		if ripples == nil {
			return
		}
		live := (*ripples)[:0]
		for _, ripple := range *ripples {
			elapsed := ctx.Now().Sub(ripple.started)
			if elapsed >= 1600*time.Millisecond {
				continue
			}
			live = append(live, ripple)
			p := n.CubicBezier(.16, 1, .3, 1)(float32(elapsed) / float32(1600*time.Millisecond))
			scale := .05 + .95*p
			n.Box(ctx).Absolute().Left(ripple.x-ripple.size/2).Top(ripple.y-ripple.size/2).Size(ripple.size, ripple.size).Radius(RadiusFull).Background(foreground).Opacity(.3*(1-p)).Scale(scale, scale).IgnoreInput(true).AccessHidden(true)
			ctx.AnimationFrame()
		}
		*ripples = live
	})
	return e
}

// MotionButtonLink leaves navigation with the caller and exposes link semantics.
func (t *Theme) MotionButtonLink(ctx *n.Context, o MotionButtonOptions) n.Element {
	o.Ripple = false
	return t.MotionButton(ctx, o).Role(n.RoleLink)
}
