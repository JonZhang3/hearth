package ui

import n "github.com/egoist/mygo/ui"

// Magnetic preserves the original physical cursor-follow spring. The wrapper
// owns decoration only; the child keeps its action, focus and accessible role.
func (t *Theme) Magnetic(ctx *n.Context, strength float32, children func()) n.Element {
	root := n.Box(ctx)
	x, y, over := root.PointerPosition()
	targetX, targetY := float32(0), float32(0)
	if over && ctx.Preferences().Hover() && !ctx.Preferences().ReduceMotion {
		bounds := root.LayoutBounds()
		targetX, targetY = (x-bounds.W/2)*strength, (y-bounds.H/2)*strength
	}
	spring := n.Animation{Spring: n.SpringOptions{Stiffness: 200, Damping: 15, Mass: .3}}
	root.Translate(root.AnimateTo("magnetic-x", targetX, spring), root.AnimateTo("magnetic-y", targetY, spring)).Children(children)
	return root
}

// MagneticButton is motion/button/magnetic.tsx's default .25-strength wrapper.
func (t *Theme) MagneticButton(ctx *n.Context, options MotionButtonOptions) n.Element {
	var button n.Element
	t.Magnetic(ctx, .25, func() { button = t.MotionButton(ctx, options) })
	return button
}
