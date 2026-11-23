package main

import (
	"bytes"
	"context"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	_ "golang.org/x/image/webp"
)

type desktopProjectIcon struct {
	source    n.ImageSource
	requested bool
}

// projectMark loads the icon once per refresh or presentation change.
func (d *desktop) projectMark(ctx *n.Context, projectID string, preference c.ProjectIconPreference, expanded bool) {
	if preference.Kind != "automatic" || projectID == "" {
		d.theme.ProjectIcon(ctx, preference, expanded)
		return
	}
	if d.projectIcons == nil {
		d.projectIcons = make(map[string]*desktopProjectIcon)
	}
	icon := d.projectIcons[projectID]
	if icon == nil {
		icon = &desktopProjectIcon{}
		d.projectIcons[projectID] = icon
	}
	if !icon.requested {
		icon.requested = true
		go func() {
			var data *c.ProjectIconImage
			err := d.client.Request(context.Background(), "project.icon.read", struct {
				ProjectID string `json:"projectId"`
			}{projectID}, &data)
			if err != nil {
				return
			}
			var source n.ImageSource
			if data != nil {
				if data.MIMEType == "image/svg+xml" {
					if svg, err := n.ParseSVG(data.Data); err == nil {
						source = svg
					}
				} else if pic, _, err := image.Decode(bytes.NewReader(data.Data)); err == nil {
					source = n.NewBitmap(pic)
				}
				if source == nil {
					return
				}
			}
			mygo.RunOnMain(func() {
				if d.projectIcons[projectID] != icon {
					return
				}
				icon.source = source
				d.window.Invalidate()
			})
		}()
	}
	if icon.source != nil {
		// Image preserves the SVG's fills, strokes, and gradients.
		mark := n.Image(ctx, icon.source).Size(16, 16).AccessHidden(true)
		if _, bitmap := icon.source.(*n.Bitmap); bitmap {
			mark.Radius(u.RadiusXS)
		}
		return
	}
	d.theme.ProjectIcon(ctx, preference, expanded)
}
