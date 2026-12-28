package main

import (
	"math"
	"runtime"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// hasWindowTitleBar reports whether Hearth draws a title bar across the main
// window. On macOS the window buttons sit over the Sidebar instead.
const hasWindowTitleBar = runtime.GOOS != "darwin"

// windowTitleBarHeight is the height of the title bar in ctx, or 0 without one.
// The window buttons keep their size when the interface zooms out, and the bar
// still covers them.
func windowTitleBarHeight(ctx *n.Context) float32 {
	if !hasWindowTitleBar {
		return 0
	}
	return u.WindowTitleBarHeight / min(1, ctx.Zoom())
}

// sidebarHeaderSpace is the room above a Sidebar's first row. Without a title
// bar it holds the window's controls and moves the window.
func sidebarHeaderSpace(ctx *n.Context) {
	if hasWindowTitleBar {
		n.Box(ctx).Height(4).Shrink(0).FillWidth()
		return
	}
	n.Box(ctx).Height(52 + u.WindowButtonsDrop(ctx)).Shrink(0).FillWidth().DragWindow()
}

// windowTitleBar draws the title bar over the canvas of the Workbench and of
// Settings, which both leave its height free. The window buttons fill its end,
// and on Linux its start where the desktop puts some there.
func (d *desktop) windowTitleBar(ctx *n.Context) {
	buttons := ctx.TitleBar()
	n.Row(ctx).Absolute().Left(0).Right(0).Top(0).Height(windowTitleBarHeight(ctx)).
		Padding(0, buttons.Right, 0, buttons.Left+8).Gap(4).AlignItems(n.Center).DragWindow().Children(func() {
		if d.theme.SidebarToggle(ctx, d.tr.NavigationToggleSidebar(), d.layout.Open, d.settings.open).Clicked() {
			d.quickOpen.toggleSidebar = true
			ctx.Invalidate()
		}
		d.applicationMenuTitles(ctx.Key("application-menu"))
	})
}

// applicationMenuTitles are the titles of the application menu, each of which
// opens its native menu.
func (d *desktop) applicationMenuTitles(ctx *n.Context) {
	menu := mygo.App.Menu()
	if menu == nil {
		return
	}
	n.Row(ctx).Role(n.RoleMenuBar).Label(d.tr.WindowHeaderApplicationMenu()).Children(func() {
		var titles []mygo.MenuBarTitle
		clicked := -1
		for i, item := range menu.Items() {
			// The editing items act on the control that has the focus.
			title := d.theme.Button(ctx.Key(item), u.ButtonOptions{
				Label: item.Label, Variant: u.ButtonGhost, Size: "sm", MutedForeground: true,
				Popup: n.PopupMenu, Expanded: d.menu.open == item,
			}).PaddingX(8).FontWeight(400).KeepFocus()
			if d.menu.open != nil && d.menu.open != item {
				// An open menu takes the pointer, so a title keeps the hover it had.
				title.Background(n.Transparent).TextColor(d.theme.Tokens.Color("muted-foreground"))
			}
			// The native menu takes the title's place in the window, unzoomed.
			at, zoom := title.Bounds(), ctx.Zoom()
			left, right := math.Round(float64(at.X*zoom)), math.Round(float64((at.X+at.W)*zoom))
			titles = append(titles, mygo.MenuBarTitle{Item: item, Bounds: mygo.Rectangle{X: int(left), Width: int(right - left), Height: int(math.Round(float64(windowTitleBarHeight(ctx) * zoom)))}})
			if title.Clicked() {
				clicked = i
			}
		}
		if clicked >= 0 {
			// The menu runs its own event loop, so it opens after this frame.
			go mygo.RunOnMain(func() { d.openApplicationMenu(titles, clicked) })
		}
	})
}

func (d *desktop) openApplicationMenu(titles []mygo.MenuBarTitle, title int) {
	if d.window == nil || d.quitRequest != nil {
		return
	}
	d.window.PopupMenuBar(titles, title, func(open int) {
		d.menu.open = nil
		if open >= 0 {
			d.menu.open = titles[open].Item
		}
		d.window.Invalidate()
	})
}
