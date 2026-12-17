package main

import (
	"context"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

type fileVideoState struct {
	result   *c.FileReadResult
	player   *n.VideoPlayer
	failed   bool
	controls u.VideoControlsState
}

func (v *fileView) closeFileVideo() {
	if v.video.player != nil {
		v.video.player.Close()
	}
	v.video = fileVideoState{}
}

// A video with sound would play on in a hidden tab.
func (v *fileView) hideFileVideo() {
	if player := v.video.player; player != nil && player.Playing() {
		player.Pause()
	}
}

// closePreviews releases what the file's preview holds beyond its tab.
func (v *fileView) closePreviews() {
	v.closeFilePDF()
	v.picture.closeView()
	v.closeFileVideo()
}

func (d *desktop) fileVideo(ctx *n.Context, tab *c.FileTab, v *fileView) {
	d.visibleVideos = append(d.visibleVideos, v)
	state := &v.video
	if state.result != v.result {
		v.closeFileVideo()
		result := v.result
		state.result = result
		file := *tab
		go func() {
			read, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			var data []byte
			var err error
			if file.ExternalPath != nil {
				err = d.client.Request(read, "terminal.link.preview", terminalFileRequest(&file), &data)
			} else {
				data, err = d.readWorktreePreview(read, file.WorktreeID, file.RelativePath, "video/", 50<<20)
			}
			mygo.RunOnMain(func() {
				if d.explorer.files[file.ID] != v || state.result != result {
					return
				}
				if err == nil {
					state.player, err = video.OpenData(data)
				}
				if err != nil {
					state.failed = true
				} else {
					// Opening or restoring a tab should not start its sound.
					state.player.Pause()
				}
				d.window.Invalidate()
			})
		}()
	}
	player := state.player
	if state.failed || player != nil && player.Err() != nil {
		d.fileWithoutPreview(ctx, tab, true)
		return
	}
	if player == nil {
		d.theme.Skeleton(ctx).FillWidth().Height(32)
		return
	}
	n.Column(ctx.Key("video")).Fill().MinWidth(0).MinHeight(0).Padding(16).Gap(12).AlignItems(n.Center).Children(func() {
		stage := n.Box(ctx.Key("stage")).FillWidth().Grow(1).MinHeight(0).Center()
		room := stage.Bounds()
		stage.Children(func() {
			// The player takes its first picture as a Video builds it.
			width, height := player.Size()
			w, h := float32(width), float32(height)
			if w > 0 && h > 0 {
				scale := min(1, max(1, room.W)/w, max(1, room.H)/h)
				w, h = w*scale, h*scale
			}
			if n.Video(ctx, player).Size(w, h).Shrink(0).Fit(n.Contain).Radius(u.RadiusLG).Label(tab.Title).Clicked() {
				u.ToggleVideo(player)
			}
		})
		d.theme.VideoControls(ctx, &state.controls, player, d.videoLabels(), u.InlineVideoControls).FillWidth().MaxWidth(480).Shrink(0)
	})
}
