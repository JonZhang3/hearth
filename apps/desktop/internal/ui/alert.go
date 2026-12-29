package ui

import n "github.com/egoist/mygo/ui"

type AlertVariant string

const (
	AlertDefault     AlertVariant = "default"
	AlertDestructive AlertVariant = "destructive"
	AlertWarning     AlertVariant = "warning"
)

// AlertOptions separates icon, copy and action slots so long content cannot grow a row.
type AlertOptions struct {
	Variant      AlertVariant
	Icon, Action func()
	Content      func()
	Glass        bool
}

// Alert preserves the original semantic warning/destructive state and accessible alert role.
func (t *Theme) Alert(ctx *n.Context, o AlertOptions) n.Element {
	fill, foreground, edge := t.Tokens.Color("card"), t.Tokens.Color("card-foreground"), t.Tokens.Color("edge")
	switch o.Variant {
	case AlertDestructive:
		foreground = t.Tokens.Color("destructive")
	case AlertWarning:
		fill = t.Tokens.Color("warning").Alpha(.1)
		edge = t.Tokens.Color("warning").Alpha(.4)
		foreground = t.Tokens.Color("warning-foreground")
	}
	root := n.Row(ctx).FillWidth().MinWidth(0).Padding(8, 10).Gap(8).AlignItems(n.Start).
		FontSize(t.UIFontSize).FixedLineHeight(t.UIFontSize + 6).Role(n.RoleAlert)
	if o.Glass {
		t.popupSurface(ctx, root, RadiusXL, t.Tokens.Color("edge-strong"))
	} else {
		root.Radius(RadiusXL).Border(1, edge).Background(fill)
	}
	root.TextColor(foreground)
	if o.Action != nil {
		root.AlignItems(n.Center)
	}
	root.Children(func() {
		if o.Icon != nil {
			icon := n.Box(ctx).Size(16, 16).Shrink(0)
			if o.Action == nil {
				// In the middle of the first line.
				icon.Translate(0, (t.UIFontSize+6-16)/2)
			}
			icon.Children(o.Icon)
		}
		n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(o.Content)
		if o.Action != nil {
			n.Row(ctx).AlignItems(n.Center).Shrink(0).Children(o.Action)
		}
	})
	return root
}
func (t *Theme) AlertTitle(ctx *n.Context, text string) n.Element {
	return n.Text(ctx, text).FillWidth().FontSize(t.UIFontSize).FontWeight(500)
}
func (t *Theme) AlertDescription(ctx *n.Context, variant AlertVariant, text string) n.Element {
	color := t.Tokens.Color("muted-foreground")
	switch variant {
	case AlertDestructive:
		color = t.Tokens.Color("destructive").Alpha(.9)
	case AlertWarning:
		color = t.Tokens.Color("warning-foreground").Alpha(.8)
	}
	e := n.Text(ctx, text).FillWidth().FontSize(t.UIFontSize).TextColor(color)
	width, _ := ctx.Size()
	if width < 768 {
		e.Balance()
	}
	return e
}
