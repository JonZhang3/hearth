package main

import (
	"github.com/JonZhang3/hearth/apps/desktop/internal/platform"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) imageLightbox(ctx *n.Context, p *u.ImageLightboxState) {
	tr := d.tr
	d.theme.ImageLightbox(ctx, p, u.ImageLightboxOptions{
		CloseLabel: tr.ChatComposerClose(), DownloadLabel: tr.ChatImagePreviewDownload(),
		PreviousLabel: tr.ChatImagePreviewPrevious(), NextLabel: tr.ChatImagePreviewNext(),
		ZoomInLabel: tr.BrowserZoomIn(), ZoomOutLabel: tr.BrowserZoomOut(), ResetZoomLabel: tr.BrowserResetZoom(),
		VideoLabels: d.videoLabels(),
	})
	d.lightboxShown = d.lightboxShown || p.Showing()
}

// syncWindowButtons hides the window's own buttons while a preview covers the
// title bar. In full screen they live in the menu bar, outside the preview.
func (d *desktop) syncWindowButtons() {
	if d.window == nil {
		return
	}
	hidden := d.lightboxShown && !d.settings.open && !d.window.IsFullScreen()
	if hidden != d.windowButtonsHidden {
		d.windowButtonsHidden = hidden
		platform.SetWindowButtonsHidden(d.window.NativeHandle(), hidden)
	}
}

func (d *desktop) videoLabels() u.VideoLabels {
	return u.VideoLabels{Play: d.tr.MediaPreviewPlay(), Pause: d.tr.MediaPreviewPause(), Position: d.tr.MediaPreviewPosition()}
}

func (d *desktop) openImageLightbox(p *u.ImageLightboxState, item u.ImageLightboxItem, fill bool) {
	p.Open(item, fill, func() {
		if d.window != nil {
			d.window.Invalidate()
		}
	})
}
