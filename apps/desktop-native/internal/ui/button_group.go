package ui

import n "github.com/egoist/mygo/ui"

// ButtonGroupContent joins arbitrary controls without changing their action or focus owners.
// Append every direct member with Item; nested groups retain their own seams.
type buttonGroupMember struct {
	element  n.Element
	expanded bool
	radius   float32
}

type ButtonGroupContent struct {
	ctx             *n.Context
	theme           *Theme
	vertical, split bool
	items           []buttonGroupMember
	emphasized      bool
}

// ButtonGroup preserves horizontal/vertical seams and independent keyboard stops.
func (t *Theme) ButtonGroup(ctx *n.Context, label string, vertical bool, content func(*ButtonGroupContent)) n.Element {
	return t.buttonGroup(ctx, label, vertical, false, content)
}
func (t *Theme) buttonGroup(ctx *n.Context, label string, vertical, split bool, content func(*ButtonGroupContent)) n.Element {
	root := n.Row(ctx).Role(n.RoleGroup).Label(label).AlignItems(n.Stretch)
	if vertical {
		root.Column()
	}
	if split {
		root.Radius(RadiusLG)
	}
	root.Children(func() {
		group := &ButtonGroupContent{ctx: ctx, theme: t, vertical: vertical, split: split}
		content(group)
		for i, member := range group.items {
			item := member.element
			first, last := i == 0, i == len(group.items)-1
			radius := member.radius
			if split {
				radius = 10
			}
			tl, tr, br, bl := radius, radius, radius, radius
			if vertical {
				if !first {
					tl, tr = 0, 0
				}
				if !last {
					bl, br = 0, 0
				}
				if !first {
					item.BorderWidth(0, 1, 1, 1)
				}
			} else {
				if !first {
					tl, bl = 0, 0
				}
				if !last {
					tr, br = 0, 0
				}
				if !first {
					item.BorderWidth(1, 1, 1, 0)
				}
			}
			item.Radius(tl, tr, br, bl)
			if split && group.emphasized && !item.Hovered() && !item.FocusVisible() && !member.expanded {
				item.Background(t.Tokens.Color("state-hover").Alpha(.5))
			}
		}
	})
	return root
}

// Item registers a direct child, including an input or a caller-composed trigger.
func (g *ButtonGroupContent) Item(e n.Element, expanded bool, radius float32) n.Element {
	if radius <= 0 {
		radius = 999
	}
	g.items = append(g.items, buttonGroupMember{e, expanded, radius})
	g.emphasized = g.emphasized || !e.IsDisabled() && (e.Hovered() || e.FocusVisible() || expanded)
	return e
}
func (g *ButtonGroupContent) Button(o ButtonOptions) n.Element {
	o.Grouped = true
	radius := float32(999)
	if o.Variant == ButtonToggle {
		radius = 10
	}
	return g.Item(g.theme.Button(g.ctx, o), o.Expanded, radius)
}
func (t *Theme) ButtonGroupText(ctx *n.Context, text string) n.Element {
	return n.Row(ctx).Gap(8).PaddingX(10).Radius(RadiusLG).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("muted")).FontSize(t.UIFontSize).FontWeight(500).AlignItems(n.Center).Children(func() { n.Text(ctx, text) })
}
func (t *Theme) ButtonGroupSeparator(ctx *n.Context, vertical bool) n.Element {
	e := t.Separator(ctx, vertical, true).Background(t.Tokens.Color("input"))
	if vertical {
		e.Margin(1, 0)
	} else {
		e.Margin(0, 1)
	}
	return e
}

// SplitButtonGroup paints a shared quiet state layer behind inactive neighbors.
func (t *Theme) SplitButtonGroup(ctx *n.Context, label string, content func(*ButtonGroupContent)) n.Element {
	return t.buttonGroup(ctx, label, false, true, content)
}
func (t *Theme) SplitButton(ctx *n.Context, o ButtonOptions) n.Element {
	o.Variant = ButtonGhost
	e := t.Button(ctx, o).Radius(RadiusLG).FocusRingOffset(-2)
	if e.FocusVisible() || o.Expanded {
		e.Background(t.Tokens.Color("state-hover"))
	}
	return e
}
