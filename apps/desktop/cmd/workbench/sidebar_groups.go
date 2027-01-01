package main

import (
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	n "github.com/egoist/mygo/ui"
)

// sidebarProjectsGroup names the Project list among the collapsed Sidebar
// entries. The Chats without a Project use their hidden Project's ID.
const sidebarProjectsGroup = "projects"

// sidebarGroupHeader shows a group's title, which collapses the group, and
// the group's own action at the right.
func (d *desktop) sidebarGroupHeader(ctx *n.Context, id, label string, action func()) {
	t := d.theme
	row := n.Row(ctx.Key("group-header:" + id)).FillWidth().AlignItems(n.Center)
	// The title stays where it is while the rows below it come and go.
	d.sidebarChats.captureSidebarAnchor("group:"+id, row.Bounds())
	row.Children(func() {
		expanded := !d.collapsed[id]
		title := t.SidebarMenuButton(ctx, label, false, false, func() {
			n.Text(ctx, label).SingleLine()
			arrow := n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(14, 14).Shrink(0).AccessHidden(true)
			angle := float32(0)
			if !expanded {
				angle = -90
			}
			if !ctx.Preferences().ReduceMotion {
				angle = arrow.AnimateTo("disclosure", angle, t.Tokens.Animation("motion-base", "easing-standard"))
			}
			arrow.Rotate(angle)
		}).Width(0).Grow(1).MinWidth(0).Gap(4).FontWeight(500).Background(n.Transparent).Expanded(expanded)
		d.quietSidebarButton(title)
		if title.Clicked() {
			d.toggleSidebarDisclosure(id)
			ctx.Invalidate()
		}
		action()
	})
}

// quietSidebarButton keeps a group's title and the buttons around its rows
// fainter than the rows, until the pointer or the keyboard is on them.
func (d *desktop) quietSidebarButton(button n.Element) {
	if !button.Hovered() && !button.FocusVisible() {
		button.TextColor(d.theme.Tokens.Color("faint-foreground"))
	}
}

// sidebarGroupContent shows a group's rows while it is expanded, and clips
// them to a moving height in between.
func (d *desktop) sidebarGroupContent(ctx *n.Context, id string, rows func()) {
	expanded := !d.collapsed[id]
	target := float32(0)
	if expanded {
		target = 1
	}
	frame := n.Column(ctx.Key("group-content:" + id)).FillWidth().Shrink(0)
	progress := target
	if ctx.Preferences().ReduceMotion {
		frame.Jump("disclosure", target)
	} else {
		progress = frame.AnimateTo("disclosure", target, d.theme.Tokens.Animation("motion-base", "easing-standard"))
	}
	if progress <= 0 && !expanded {
		return
	}
	frame.Children(func() {
		content := n.Column(ctx).FillWidth().Shrink(0)
		if progress != target {
			frame.Clip().Height(content.Bounds().H * progress).Opacity(progress).IgnoreInput(!expanded).AccessHidden(!expanded)
		}
		content.Children(rows)
	})
}

// sidebarGroupEmpty stands in for a group's rows while it has none, or while
// they load. It is centered and fainter than the group's title, so it does not
// read as another title or row.
func (d *desktop) sidebarGroupEmpty(ctx *n.Context, label string, loading bool) {
	t := d.theme
	n.Row(ctx).Role(n.RoleStatus).FillWidth().MinHeight(32).Padding(8, 12).
		Gap(8).Justify(n.Center).AlignItems(n.Center).FontSize(t.CaptionFontSize()).
		TextColor(t.Tokens.Color("faint-foreground")).Opacity(.75).Children(func() {
		if loading {
			t.Spinner(ctx, label).Size(14, 14).Shrink(0).AccessHidden(true)
		}
		n.Text(ctx, label)
	})
}
