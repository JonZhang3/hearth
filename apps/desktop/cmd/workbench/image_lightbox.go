package main

import (
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) imageLightbox(ctx *n.Context, p *u.ImageLightboxState) {
	tr := d.tr
	d.theme.ImageLightbox(ctx, p, u.ImageLightboxOptions{
		CloseLabel: tr.ChatComposerClose(), DownloadLabel: tr.ChatImagePreviewDownload(),
		ZoomInLabel: tr.BrowserZoomIn(), ZoomOutLabel: tr.BrowserZoomOut(), ResetZoomLabel: tr.BrowserResetZoom(),
		PlayLabel: tr.MediaPreviewPlay(), PauseLabel: tr.MediaPreviewPause(), PositionLabel: tr.MediaPreviewPosition(),
	})
}

func (d *desktop) openImageLightbox(p *u.ImageLightboxState, title string, thumbnail n.ImageSource, load func() ([]byte, error), save func(), fill bool) {
	p.Open(title, thumbnail, load, save, fill, func() {
		if d.window != nil {
			d.window.Invalidate()
		}
	})
}
