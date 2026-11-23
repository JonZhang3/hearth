package ui

import (
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	n "github.com/egoist/mygo/ui"
)

// Breadcrumb retains navigation semantics; callers own URL or file navigation.
func (t *Theme) Breadcrumb(ctx *n.Context, label string) n.Element {
	return n.Column(ctx).Role(n.RoleNavigation).Label(label)
}
func (t *Theme) BreadcrumbList(ctx *n.Context) n.Element {
	return n.Row(ctx).Wrap().AlignItems(n.Center).Gap(6).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleList)
}
func (t *Theme) BreadcrumbItem(ctx *n.Context) n.Element {
	return n.Row(ctx).AlignItems(n.Center).Gap(4).Role(n.RoleListItem)
}
func (t *Theme) BreadcrumbLink(ctx *n.Context, label string) n.Element {
	e := t.ButtonBase(ctx, false).Role(n.RoleLink).Label(label).FontSize(t.UIFontSize).Background(n.Transparent)
	color := t.Tokens.Color("muted-foreground")
	if e.Hovered() {
		color = t.Tokens.Color("foreground")
	}
	e.TextColor(t.color(e, "text", color, false)).Children(func() { n.Text(ctx, label) })
	t.focus(e, false)
	return e
}
func (t *Theme) BreadcrumbPage(ctx *n.Context, text string) n.Element {
	return n.Text(ctx, text).Role(n.RoleLink).Disabled(true).DimDisabled(false).Current(n.CurrentPage).FontWeight(400).TextColor(t.Tokens.Color("foreground"))
}
func (t *Theme) BreadcrumbSeparator(ctx *n.Context, content func()) n.Element {
	e := n.Box(ctx).Size(14, 14).AccessHidden(true).IgnoreInput(true)
	e.Children(func() {
		if content != nil {
			content()
		} else {
			n.Icon(ctx, icons.Get("ArrowRight01Icon", true)).Size(14, 14)
		}
	})
	return e
}
func (t *Theme) BreadcrumbEllipsis(ctx *n.Context) n.Element {
	return n.Box(ctx).Size(20, 20).Center().AccessHidden(true).IgnoreInput(true).Children(func() { n.Icon(ctx, icons.Get("MoreHorizontalCircle01Icon", true)).Size(16, 16) })
}
