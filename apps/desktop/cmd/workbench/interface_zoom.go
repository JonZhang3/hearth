package main

import (
	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/design"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
)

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

// runInterfaceZoom runs one of the interface zoom commands.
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
}
