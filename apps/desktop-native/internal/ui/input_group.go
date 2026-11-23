package ui

import n "github.com/egoist/mygo/ui"

type InputGroupAlign string

const (
	InlineStart InputGroupAlign = "inline-start"
	InlineEnd   InputGroupAlign = "inline-end"
	BlockStart  InputGroupAlign = "block-start"
	BlockEnd    InputGroupAlign = "block-end"
)

// InputGroupOptions describes the control state and layout, independent of text ownership.
// Block addons retain a column layout; a textarea alone may still have inline addons.
type InputGroupOptions struct {
	Label                               string
	Invalid, Disabled, Multiline, Block bool
	Sunken                              bool
}

type inputAddon struct {
	element n.Element
	align   InputGroupAlign
}

// InputGroupContent retains the real text control for addon activation and a single focus ring.
type InputGroupContent struct {
	ctx     *n.Context
	theme   *Theme
	options InputGroupOptions
	control n.Element
	input   bool
	addons  []inputAddon
}

// InputGroup draws the source shared shell once; input undo and IME remain MyGo-owned.
func (t *Theme) InputGroup(ctx *n.Context, o InputGroupOptions, content func(*InputGroupContent)) n.Element {
	root := n.Row(ctx).FillWidth().MinWidth(0).MinHeight(32).Radius(RadiusFull).AlignItems(n.Center).Role(n.RoleGroup).Label(o.Label).TextColor(t.Tokens.Color("foreground"))
	if o.Block {
		root.Column().AlignItems(n.Stretch)
	}
	if o.Block || o.Multiline {
		root.Radius(RadiusXL)
	} else {
		root.Height(32)
	}
	root.Children(func() {
		g := &InputGroupContent{ctx: ctx, theme: t, options: o}
		content(g)
		for _, addon := range g.addons {
			if addon.align == BlockStart || addon.align == BlockEnd {
				o.Block = true
				root.Column().AlignItems(n.Stretch).Radius(RadiusXL).NaturalHeight()
				g.control.FillWidth().Grow(0)
			}
		}
		top, bottom, left, right := float32(4), float32(4), float32(12), float32(12)
		if o.Multiline {
			top, bottom = 8, 8
		}
		for _, addon := range g.addons {
			// A nested button owns its press, so addon background clicks alone focus the editor.
			if addon.element.Clicked() && g.input && !g.control.IsDisabled() {
				g.control.Focus()
			}
			switch addon.align {
			case InlineStart:
				left = 6
			case InlineEnd:
				right = 6
			case BlockStart:
				if !o.Multiline {
					bottom = 12
				}
			case BlockEnd:
				if !o.Multiline {
					top = 12
				}
			}
		}
		g.control.Padding(top, right, bottom, left)
		edge, fill := t.Tokens.Color("edge"), t.Tokens.Color("raised")
		if o.Sunken {
			fill = t.Tokens.Color("sunken")
		}
		if root.Hovered() || g.control.Focused() {
			edge = t.Tokens.Color("edge-strong")
		}
		disabled := o.Disabled || g.control.IsDisabled()
		if disabled {
			root.Opacity(.5)
			fill = t.Tokens.Color("sunken")
		} else {
			t.Tokens.Elevate(root, "whisper")
		}
		if o.Invalid {
			edge = t.Tokens.Color("destructive")
			if t.Tokens.Dark {
				edge = edge.Alpha(.5)
			}
		}
		root.Border(1, t.color(root, "edge", edge, false)).Background(t.color(root, "fill", fill, false))
		if g.control.Focused() || o.Invalid {
			ring := t.Tokens.Color("ring").Alpha(.7)
			if o.Invalid {
				ring = t.Tokens.Color("destructive").Alpha(.35)
			}
			radius := float32(999)
			if o.Multiline || o.Block {
				radius = 14
			}
			root.DrawOver(func(p *n.Painter, r n.Rect) {
				p.Stroke(n.Rect{X: r.X - 3.5, Y: r.Y - 3.5, W: r.W + 7, H: r.H + 7}, ring, radius+3.5, 1.5)
			})
		}
	})
	return root
}

func (g *InputGroupContent) Input(value *string, o FieldOptions) n.Element {
	g.input = true
	o.Bare = true
	o.Disabled = o.Disabled || g.options.Disabled
	o.Invalid = o.Invalid || g.options.Invalid
	g.control = g.theme.Input(g.ctx, value, o).Grow(1).Width(0).NoShadow().Radius(0)
	if g.options.Block {
		g.control.FillWidth().Grow(0)
	}
	return g.control
}
func (g *InputGroupContent) Textarea(value *string, o FieldOptions) n.Element {
	o.Bare = true
	o.Disabled = o.Disabled || g.options.Disabled
	o.Invalid = o.Invalid || g.options.Invalid
	g.control = g.theme.Textarea(g.ctx, value, o).Grow(1).MinWidth(0).NoShadow().Radius(0)
	if g.options.Block {
		g.control.Grow(0)
	} else {
		g.control.Width(0)
	}
	return g.control
}
func (g *InputGroupContent) Addon(align InputGroupAlign, content func()) n.Element {
	e := n.Row(g.ctx).Shrink(0).AlignItems(n.Center).Justify(n.Center).Gap(8).PaddingY(6).FontSize(g.theme.UIFontSize).FontWeight(500).TextColor(g.theme.Tokens.Color("muted-foreground")).Role(n.RoleGroup)
	switch align {
	case InlineEnd:
		e.PaddingEnd(10)
	case BlockStart:
		e.FillWidth().Justify(n.Start).Padding(8, 10, 6, 10)
	case BlockEnd:
		e.FillWidth().Justify(n.Start).Padding(6, 10, 8, 10)
	default:
		e.PaddingStart(8)
	}
	// Flow order is explicit in Go: callers place start addons before the control and end addons after it.
	e.Children(content)
	g.addons = append(g.addons, inputAddon{e, align})
	return e
}

func (t *Theme) InputGroupText(ctx *n.Context, text string) n.Element {
	return n.Row(ctx).Gap(8).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground")).Children(func() { n.Text(ctx, text) })
}
func (t *Theme) InputGroupButton(ctx *n.Context, o ButtonOptions) n.Element {
	if o.Variant == "" {
		o.Variant = ButtonGhost
	}
	size := o.Size
	if size == "" {
		size = "xs"
		o.Size = size
	}
	e := t.Button(ctx, o).NoShadow()
	switch size {
	case "xs":
		e.Height(24).PaddingX(8).Gap(4).FontSize(t.UIFontSize)
	case "icon-sm":
		e.Size(32, 32).Padding(0)
	case "icon-xs":
		e.Size(24, 24).Padding(0)
	}
	return e
}
