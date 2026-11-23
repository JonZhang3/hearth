package main

import (
	"context"
	"maps"
	"slices"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) sidebarOrderActions(target c.SidebarTarget, region string) []u.ContextMenuAction {
	pinned := region == "pins"
	label := d.tr.NavigationPin()
	if pinned {
		label = d.tr.NavigationUnpin()
	}
	list := app.SidebarSiblings(d.data.Projects, *d.sidebarState, target, region)
	index := slices.Index(list, target)
	return []u.ContextMenuAction{
		{ID: "pin", Label: label, Icon: "PinIcon", Checked: &pinned, Disabled: d.projectMenu.ordering},
		{ID: "up", Label: d.tr.NavigationMoveUp(), Icon: "ArrowUp03Icon", Disabled: d.projectMenu.ordering || index <= 0},
		{ID: "down", Label: d.tr.NavigationMoveDown(), Icon: "ArrowDown03Icon", Disabled: d.projectMenu.ordering || index < 0 || index >= len(list)-1},
	}
}

// applySidebarOrderAction uses the same durable order for both target kinds.
func (d *desktop) applySidebarOrderAction(target c.SidebarTarget, region, action string) bool {
	if action == "pin" {
		d.mutateSidebar(target, func() (*c.SidebarState, error) {
			return d.client.PinSidebarItem(context.Background(), c.SidebarPinInput{Target: target, Pinned: region != "pins"})
		})
		return true
	}
	if action != "up" && action != "down" {
		return false
	}
	list := app.SidebarSiblings(d.data.Projects, *d.sidebarState, target, region)
	index := slices.Index(list, target)
	var before *c.SidebarTarget
	if action == "up" && index > 0 {
		before = &list[index-1]
	} else if action == "down" && index >= 0 && index < len(list)-1 {
		if index+2 < len(list) {
			before = &list[index+2]
		}
	} else {
		return true
	}
	d.mutateSidebar(target, func() (*c.SidebarState, error) {
		return d.client.MoveSidebarItem(context.Background(), c.SidebarMoveInput{Region: region, Target: target, Before: before})
	})
	return true
}

func (d *desktop) toggleSidebarDisclosure(kind, id string) {
	disclosure := d.collapsed
	if kind == "workspace" {
		disclosure = d.collapsedWorkspaces
	}
	if disclosure[id] {
		delete(disclosure, id)
	} else {
		disclosure[id] = true
		if kind == "workspace" {
			if history := d.sidebarChats.workspaces[id]; history != nil && history.limit > sidebarHistoryPage {
				history.limit = sidebarHistoryPage
				d.invalidateSidebarHistory(id)
			}
		}
	}
	d.preferences.Update(func(p *app.Preferences) {
		if kind == "workspace" {
			p.SidebarCollapsedWorkspaces = maps.Clone(disclosure)
		} else {
			p.SidebarCollapsedProjects = maps.Clone(disclosure)
		}
	})
}

// sidebarDrop accepts only siblings; moving between regions requires a pin action.
func (d *desktop) sidebarDrop(ctx *n.Context, bounds, header n.Element, target c.SidebarTarget, region string) {
	var dragged, dropped sidebarDrag
	var over, drop bool
	switch {
	case region == "pins":
		dragged, over = n.DragOver[sidebarDrag](bounds)
		dropped, drop = n.Drop[sidebarDrag](bounds)
	case target.Kind == "project":
		a, o := n.DragOver[sidebarProjectDrag](bounds)
		b, p := n.Drop[sidebarProjectDrag](bounds)
		dragged, over, dropped, drop = sidebarDrag(a), o, sidebarDrag(b), p
	default:
		a, o := n.DragOver[sidebarWorkspaceDrag](bounds)
		b, p := n.Drop[sidebarWorkspaceDrag](bounds)
		dragged, over, dropped, drop = sidebarDrag(a), o, sidebarDrag(b), p
	}
	if !over && !drop {
		return
	}
	if drop {
		dragged = dropped
	}
	if d.projectMenu.ordering || dragged.region != region || dragged.target == target {
		return
	}
	b := bounds.Bounds()
	x, y, _ := bounds.PointerPosition()
	x, y = bounds.LocalToWindow(x, y)
	viewport := d.sidebarChats.viewport
	if viewport.H > 0 && (x < viewport.X || x > viewport.X+viewport.W || y < viewport.Y || y > viewport.Y+viewport.H) {
		return
	}
	head := header.Bounds()
	after := y >= head.Y+head.H/2
	list := app.SidebarSiblings(d.data.Projects, *d.sidebarState, target, region)
	before, moved := sidebarDropAnchor(list, dragged.target, target, after)
	if !moved {
		return
	}
	if !drop {
		edge := b.Y
		if after {
			edge += b.H
		}
		if viewport.H > 0 && (edge < viewport.Y || edge > viewport.Y+viewport.H) {
			return
		}
		primary := d.theme.Tokens.Color("primary")
		n.Overlay(ctx, func() {
			n.Box(ctx).Key("sidebar-insertion").Absolute().Left(b.X+4).Top(edge-1).Size(max(0, b.W-8), 2).
				Background(primary).IgnoreInput(true).AccessHidden(true).Children(func() {
				n.Box(ctx).Absolute().Left(-4).Top(-3).Size(8, 8).Radius(u.RadiusXS).Border(2, primary).
					Background(d.theme.Tokens.Color("panel"))
			})
		})
		return
	}
	d.mutateSidebar(dragged.target, func() (*c.SidebarState, error) {
		return d.client.MoveSidebarItem(context.Background(), c.SidebarMoveInput{Region: region, Target: dragged.target, Before: before})
	})
}

func sidebarDropAnchor(siblings []c.SidebarTarget, source, target c.SidebarTarget, after bool) (*c.SidebarTarget, bool) {
	from, index := slices.Index(siblings, source), slices.Index(siblings, target)
	if from < 0 || index < 0 {
		return nil, false
	}
	if after {
		index++
	}
	// The two edges around the source describe the same order after removal.
	if index == from || index == from+1 {
		return nil, false
	}
	if index == len(siblings) {
		return nil, true
	}
	return &siblings[index], true
}

// Draw the compact overlay with the same icon renderer as the source row.
func (d *desktop) sidebarDragPreview(ctx *n.Context, source, row n.Element, title string, icon func()) {
	// Suppress MyGo's duplicate row while the overlay supplies the preview.
	source.DragPreview(n.Rect{}, func(*n.Painter, n.Rect) {})
	if !source.Dragging() {
		return
	}
	row.Opacity(.3)
	x, y, _ := source.PointerPosition()
	x, y = source.LocalToWindow(x, y)
	t := d.theme
	n.Overlay(ctx, func() {
		preview := n.Row(ctx.Key("sidebar-drag-preview")).Absolute().Left(x+12).Top(y+12).ZIndex(1).
			MaxWidth(240).Height(32).PaddingX(12).Gap(8).Radius(u.RadiusXL).AlignItems(n.Center).
			Background(t.Tokens.Color("raised")).Border(1, t.Tokens.Color("edge")).
			TextColor(t.Tokens.Color("foreground")).FontSize(t.UIFontSize).IgnoreInput(true).AccessHidden(true)
		t.Tokens.Elevate(preview, "overlay")
		preview.Children(func() {
			icon()
			n.Text(ctx, title).MinWidth(0).SingleLine()
		})
	})
}

// Keep scrolling while a value drag waits at a sidebar edge, even when
// the pointer is stationary. The measured viewport excludes fixed chrome.
func (d *desktop) sidebarDragScroll(ctx *n.Context, source n.Element) {
	if !source.Dragging() {
		return
	}
	x, y, _ := source.PointerPosition()
	x, y = source.LocalToWindow(x, y)
	viewport := d.sidebarChats.viewport
	if viewport.H <= 0 || x < viewport.X || x > viewport.X+viewport.W || y < viewport.Y || y > viewport.Y+viewport.H {
		return
	}
	const zone = float32(34)
	const speed = float32(12)
	distance := y - viewport.Y
	step := float32(0)
	if distance < zone {
		step = -speed * (1 - distance/zone)
	} else if distance > viewport.H-zone {
		step = speed * (1 - (viewport.H-distance)/zone)
	}
	scroll := &d.sidebarChats.scroll
	if next := max(0, min(scroll.MaxY, scroll.Y+step)); next != scroll.Y {
		scroll.Y = next
		ctx.AnimationFrame()
	}
}

type sidebarDrag struct {
	target c.SidebarTarget
	region string
}

type sidebarProjectDrag sidebarDrag
type sidebarWorkspaceDrag sidebarDrag

func sidebarDragPayload(target c.SidebarTarget, region string) any {
	value := sidebarDrag{target, region}
	if region == "pins" {
		return value
	}
	if target.Kind == "project" {
		return sidebarProjectDrag(value)
	}
	return sidebarWorkspaceDrag(value)
}
