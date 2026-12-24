package main

import (
	"runtime"

	"github.com/JonZhang3/hearth/apps/desktop/internal/platform"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) imageLightbox(ctx *n.Context, p *u.ImageLightboxState) {
	tr := d.tr
	var safeTop float32
	if runtime.GOOS != "darwin" {
		// Only macOS hides the window buttons, which stay above the preview.
		safeTop = float32(ctx.TitleBar().Height)
	}
	d.theme.ImageLightbox(ctx, p, u.ImageLightboxOptions{
		CloseLabel: tr.ChatComposerClose(), DownloadLabel: tr.ChatImagePreviewDownload(),
		PreviousLabel: tr.ChatImagePreviewPrevious(), NextLabel: tr.ChatImagePreviewNext(),
		ZoomInLabel: tr.BrowserZoomIn(), ZoomOutLabel: tr.BrowserZoomOut(), ResetZoomLabel: tr.BrowserResetZoom(),
		VideoLabels: d.videoLabels(), Sound: &d.mediaSound, SafeTop: safeTop,
	})
	d.lightboxShown = d.lightboxShown || p.Showing()
}

// syncWindowButtons hides the window's own buttons while a preview covers the
// title bar. In full screen they live in the menu bar, outside the preview.
// Windows keeps them, drawn for the preview's dark backdrop.
func (d *desktop) syncWindowButtons() {
	if d.window == nil {
		return
	}
	hidden := d.lightboxShown && !d.settings.open && !d.window.IsFullScreen()
	if hidden != d.windowButtonsHidden {
		d.windowButtonsHidden = hidden
		platform.SetWindowButtonsHidden(d.window.NativeHandle(), hidden)
		buttons := mygo.ThemeSystem
		if hidden {
			buttons = mygo.ThemeDark
		}
		d.window.SetWindowButtonsTheme(buttons)
	}
}

func (d *desktop) videoLabels() u.VideoLabels {
	tr := d.tr
	return u.VideoLabels{
		Play: tr.MediaPreviewPlay(), Pause: tr.MediaPreviewPause(), Position: tr.MediaPreviewPosition(),
		Volume: tr.MediaPreviewVolume(), Mute: tr.MediaPreviewMute(), Unmute: tr.MediaPreviewUnmute(), Speed: tr.MediaPreviewSpeed(),
		FullScreen: tr.MediaPreviewFullScreen(), ExitFullScreen: tr.MediaPreviewExitFullScreen(),
	}
}

func (d *desktop) openImageLightbox(p *u.ImageLightboxState, item u.ImageLightboxItem, fill bool) {
	p.Open(item, fill, func() {
		if d.window != nil {
			d.window.Invalidate()
		}
	})
}
