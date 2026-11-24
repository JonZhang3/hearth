package main

import (
	"runtime"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/assets"
	"github.com/egoist/mygo"
)

// applicationIcon tracks the icon last applied, so the per-frame preference
// pass only touches native surfaces when the resolved appearance changes.
type applicationIcon struct {
	applied, dark bool
}

// applyApplicationIcon follows the Electron app: the Dock icon on macOS and
// each window's icon elsewhere match the resolved light or dark theme.
func (d *desktop) applyApplicationIcon(dark bool) {
	if d.appIcon.applied && d.appIcon.dark == dark {
		return
	}
	d.appIcon = applicationIcon{applied: true, dark: dark}
	if runtime.GOOS == "darwin" {
		// Set the Dock tile at launch too: the Dock may keep a stale icon
		// cached for a development bundle path.
		_ = mygo.App.Dock.SetIcon(assets.AppIcon(dark))
		return
	}
	d.setWindowIcon(d.window)
	for _, view := range d.terminals {
		d.setWindowIcon(view.window)
	}
}

// setWindowIcon applies the current application icon to a Linux or Windows
// window; macOS windows show no icon of their own.
func (d *desktop) setWindowIcon(window *mygo.Window) {
	if window == nil || runtime.GOOS == "darwin" || !d.appIcon.applied {
		return
	}
	_ = window.SetIcon(assets.AppIcon(d.appIcon.dark))
}
