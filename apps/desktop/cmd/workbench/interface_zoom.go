package main

import (
	"strconv"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/design"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	n "github.com/egoist/mygo/ui"
)

// zoomLabelTime is how long the zoom stays on screen after its last command.
const zoomLabelTime = 1200 * time.Millisecond

// interfaceZoom is the zoom Hearth's windows show their content at, 1 for none.
func (d *desktop) interfaceZoom() float32 {
	if d.preferences == nil || d.preferences.Current.Zoom == 0 {
		return 1
	}
	return float32(d.preferences.Current.Zoom) / 100
}

// setInterfaceZoom zooms every window to percent, one of design.ZoomLevels, and
// remembers it.
func (d *desktop) setInterfaceZoom(percent int) {
	if d.preferences == nil || percent == d.preferences.Current.Zoom {
		return
	}
	d.preferences.Update(func(p *app.Preferences) { p.Zoom = percent })
	d.invalidateWindows()
}

// invalidateWindows redraws the main window and every detached Terminal, which
// share the interface's settings.
func (d *desktop) invalidateWindows() {
	if d.window != nil {
		d.window.Invalidate()
	}
	for _, terminal := range d.terminals {
		if terminal.window != nil {
			terminal.window.Invalidate()
		}
	}
}

// runInterfaceZoom runs one of the interface zoom commands and shows the zoom it
// leads to, also when that is the smallest or the largest one already.
func (d *desktop) runInterfaceZoom(id shortcuts.CommandID) {
	if d.preferences == nil {
		return
	}
	next := design.DefaultZoom
	switch id {
	case shortcuts.InterfaceZoomIn:
		next = design.StepZoom(d.preferences.Current.Zoom, 1)
	case shortcuts.InterfaceZoomOut:
		next = design.StepZoom(d.preferences.Current.Zoom, -1)
	}
	d.setInterfaceZoom(next)
	d.zoomCommandAt = time.Now()
	d.invalidateWindows()
}

// zoomLabel shows the zoom at the bottom right of the active window for a moment
// after a zoom command. It keeps its size at every zoom, so it stays readable.
func (d *desktop) zoomLabel(ctx *n.Context) {
	t := d.theme
	fade := t.Tokens.Duration("motion-base")
	left := zoomLabelTime + fade - ctx.Now().Sub(d.zoomCommandAt)
	if d.zoomCommandAt.IsZero() || left <= 0 || !ctx.WindowActive() {
		return
	}
	opacity := float32(0)
	if left > fade {
		opacity = 1
		ctx.After(left - fade)
	} else {
		ctx.After(left)
	}
	text := strconv.Itoa(d.preferences.Current.Zoom) + "%"
	// px turns a length in the window's DIPs into one in the interface's.
	px := func(length float32) float32 { return length / ctx.Zoom() }
	n.Overlay(ctx, func() {
		label := n.Row(ctx.Key("zoom-label")).Absolute().Right(px(16)).Bottom(u.WorkbenchStatusHeight+px(12)).Height(px(32)).Padding(0, px(12)).
			AlignItems(n.Center).Radius(px(u.RadiusLG)).Border(px(1), t.Tokens.Color("edge-strong")).Background(t.Tokens.Color("popover")).
			IgnoreInput(true).Role(n.RoleStatus).Label(d.tr.SettingsZoomTitle() + " " + text)
		t.Tokens.Elevate(label, "floating")
		label.Opacity(label.AnimateTo("opacity", opacity, t.Tokens.Animation("motion-base", "easing-standard")))
		label.Children(func() {
			n.Text(ctx, text).FontSize(px(13)).FontWeight(500).FontFeatures("tnum").TextColor(t.Tokens.Color("popover-foreground"))
		})
	})
}
