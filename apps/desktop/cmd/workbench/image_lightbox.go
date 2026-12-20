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
		VideoLabels: d.videoLabels(), Sound: &d.mediaSound,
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
