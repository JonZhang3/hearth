package main

import (
	"context"
	"slices"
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
	close    func() // ends the opening, or what the player reads
	failed   bool
	controls u.VideoControlsState
	// epoch is the connection epoch it was opened in.
	epoch uint64
	// The player reads as it plays, so it can fail after it started: last is
	// how it played until then, and from how it did when it was last reopened.
	last, from *fileVideoPlayback
}

type fileVideoPlayback struct {
	position time.Duration
	rate     float64
	playing  bool
}

func (v *fileView) closeFileVideo() {
	if v.video.player != nil {
		v.video.player.Close()
	}
	if v.video.close != nil {
		v.video.close()
	}
	v.video = fileVideoState{}
}

func (s *fileVideoState) broken() bool {
	return s.failed || s.player != nil && s.player.Err() != nil
}

// reopenFileVideo has the next build open the video again where it was.
func (v *fileView) reopenFileVideo() {
	from := v.video.last
	if from == nil {
		from = v.video.from
	}
	v.closeFileVideo()
	v.video.from = from
}

// recoverable reports whether a broken video is worth opening again: the
// connection came back since, or it got further than the last time, which a
// damaged file does not.
func (s *fileVideoState) recoverable(epoch uint64) bool {
	return s.epoch != epoch || s.last != nil && (s.from == nil || s.last.position > s.from.position+time.Second)
}

// A video with sound would play on in a hidden tab.
func (v *fileView) hideFileVideo() {
	if player := v.video.player; player != nil && player.Playing() {
		player.Pause()
	}
	if v.video.broken() {
		// Showing the tab again tries again, without starting its sound.
		v.reopenFileVideo()
		if v.video.from != nil {
			v.video.from.playing = false
		}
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
	if state.result == v.result && state.broken() && state.recoverable(d.worktreeConnectionEpoch(tab.WorktreeID)) {
		v.reopenFileVideo()
	}
	if state.result != v.result {
		if state.result != nil {
			v.closeFileVideo()
		}
		result := v.result
		life, stop := context.WithCancel(context.Background())
		state.result, state.epoch, state.close = result, d.worktreeConnectionEpoch(tab.WorktreeID), stop
		file := *tab
		go func() {
			ctx, cancel := context.WithTimeout(life, 45*time.Second)
			defer cancel()
			var stream *videoStream
			var err error
			if file.ExternalPath != nil {
				stream, err = d.openExternalVideo(&file, result)
			} else {
				stream, err = d.openWorktreeVideo(ctx, file.WorktreeID, file.RelativePath)
			}
			mygo.RunOnMain(func() {
				if d.explorer.files[file.ID] != v || life.Err() != nil {
					d.videoStreams.close(stream)
					return
				}
				if err == nil {
					state.close = func() { stop(); d.videoStreams.close(stream) }
					state.player, err = video.OpenURL(stream.url)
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
	if state.broken() {
		d.fileWithoutPreview(ctx, tab, true)
		return
	}
	if player == nil {
		d.theme.Skeleton(ctx).FillWidth().Height(32)
		return
	}
	if player.Ready() {
		if from := state.from; from != nil && state.last == nil {
			player.SetRate(from.rate).Seek(from.position)
			if from.playing {
				player.Play()
			}
		}
		state.last = &fileVideoPlayback{position: player.Position(), rate: player.Rate(), playing: player.Playing()}
	}
	column := n.Column(ctx.Key("video")).Fill().MinWidth(0).MinHeight(0).Padding(16).Gap(12).AlignItems(n.Center)
	screen := func() {
		d.openVideoScreen(player, &state.controls, tab.Title, func() bool {
			return state.player == player && slices.Contains(d.visibleVideos, v)
		})
	}
	column.Children(func() {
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
			d.videoPicture(ctx, player, w, h, tab.Title, screen)
		})
		d.mediaBar(ctx, column, &state.controls, u.VideoMedia{VideoPlayer: player}, screen, true)
	})
}
