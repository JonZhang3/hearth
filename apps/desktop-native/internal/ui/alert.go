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
	root := n.Row(ctx).FillWidth().MinWidth(0).Padding(8, 10).Gap(8).AlignItems(n.Start).Radius(14).Border(1, edge).Background(fill).TextColor(foreground).FontSize(t.UIFontSize).FixedLineHeight(t.UIFontSize + 6).Role(n.RoleAlert)
	root.Children(func() {
		if o.Icon != nil {
			n.Box(ctx).Size(16, 16).Shrink(0).Translate(0, 2).Children(o.Icon)
		}
		body := n.Column(ctx).Grow(1).MinWidth(0).Gap(2)
		if o.Action != nil {
			body.PaddingEnd(62)
		}
		body.Children(o.Content)
		if o.Action != nil {
			t.AlertAction(ctx).Children(o.Action)
		}
	})
	return root
}
func (t *Theme) AlertTitle(ctx *n.Context, text string) n.Element {
	return n.Text(ctx, text).FillWidth().FontSize(t.UIFontSize).FontWeight(500)
}
func (t *Theme) AlertDescription(ctx *n.Context, variant AlertVariant, text string) n.Element {
	color := t.Tokens.Color("muted-foreground")
	if variant == AlertDestructive {
		color = t.Tokens.Color("destructive").Alpha(.9)
	} else if variant == AlertWarning {
		color = t.Tokens.Color("warning-foreground").Alpha(.8)
	}
	e := n.Text(ctx, text).FillWidth().FontSize(t.UIFontSize).TextColor(color)
	width, _ := ctx.Size()
	if width < 768 {
		e.Balance()
	}
	return e
}
func (t *Theme) AlertAction(ctx *n.Context) n.Element {
	return n.Row(ctx).Absolute().Top(8).Right(8).AlignItems(n.Center)
}
