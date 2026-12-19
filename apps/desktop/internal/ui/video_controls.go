package ui

import (
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	n "github.com/egoist/mygo/ui"
)

type VideoLabels struct{ Play, Pause, Position string }

// VideoControlsColors are the theme tokens of the bar. An empty Background
// leaves it on the surface around it.
type VideoControlsColors struct{ Background, Foreground, Track string }

var (
	OverlayVideoControls = VideoControlsColors{Background: "media-control", Foreground: "media-control-foreground", Track: "media-control-track"}
	InlineVideoControls  = VideoControlsColors{Foreground: "foreground", Track: "edge"}
)

// MediaPlayer is the video or sound that VideoControls plays and seeks.
type MediaPlayer interface {
	Ready() bool
	Playing() bool
	Duration() time.Duration
	Position() time.Duration
	Play()
	Pause()
	Seek(time.Duration)
}

// VideoControlsState holds a video paused while its position is dragged.
type VideoControlsState struct {
	scrubbing bool
	// resume is whether the video played before the drag.
	resume bool
}

// ToggleVideo plays or pauses player, which may be nil.
func ToggleVideo(player *n.VideoPlayer) {
	switch {
	case player == nil:
	case player.Playing():
		player.Pause()
	default:
		player.Play()
	}
}

// VideoControls is the bar that plays, pauses and seeks player.
func (t *Theme) VideoControls(ctx *n.Context, s *VideoControlsState, player MediaPlayer, labels VideoLabels, colors VideoControlsColors) n.Element {
	ready, duration, position := player.Ready(), player.Duration(), player.Position()
	foreground := t.Tokens.Color(colors.Foreground)
	bar := n.Row(ctx).Padding(4).PaddingEnd(14).Gap(10).AlignItems(n.Center).Radius(RadiusXL)
	if colors.Background != "" {
		bar.Background(t.Tokens.Color(colors.Background))
	}
	return bar.Children(func() {
		label, icon := labels.Pause, "PauseIcon"
		if !player.Playing() {
			label, icon = labels.Play, "PlayIcon"
		}
		if t.Button(ctx, ButtonOptions{Label: label, Variant: ButtonGhost, Size: "icon", Disabled: !ready, Children: func() {
			n.Icon(ctx, icons.Filled(icon)).Size(14, 14)
		}}).Radius(32 / 2.0).TextColor(foreground).Shrink(0).Clicked() {
			if player.Playing() {
				player.Pause()
			} else {
				player.Play()
			}
		}
		n.Box(ctx).Grow(1).MinWidth(0).Children(func() {
			t.videoScrubber(ctx, s, player, position, duration, labels.Position, colors, !ready || duration <= 0)
		})
		n.Text(ctx, FormatMediaTime(position)+" / "+FormatMediaTime(duration)).Shrink(0).
			FontSize(t.CaptionFontSize()).FontFeatures("tnum").TextColor(foreground)
	})
}

// videoScrubber shows how far the video played, and seeks it where it is
// pressed or dragged to, holding it paused while dragged.
func (t *Theme) videoScrubber(ctx *n.Context, s *VideoControlsState, player MediaPlayer, position, duration time.Duration, label string, colors VideoControlsColors, disabled bool) {
	values := []float64{position.Seconds()}
	seek := func(values []float64) {
		if len(values) > 0 {
			player.Seek(time.Duration(values[0] * float64(time.Second)))
		}
	}
	parts := n.MultiSliderBase(ctx, &values, n.MultiSliderOptions{
		Min: 0, Max: max(duration.Seconds(), .001), Step: .1, Disabled: disabled, Controlled: true, Label: label,
		OnValueChange: func(values []float64) {
			if !s.scrubbing {
				s.scrubbing, s.resume = true, player.Playing()
				player.Pause()
			}
			seek(values)
		},
		OnValueCommit: func(values []float64) {
			seek(values)
			if s.scrubbing && s.resume {
				player.Play()
			}
			s.scrubbing, s.resume = false, false
		},
	})
	foreground := t.Tokens.Color(colors.Foreground)
	parts.Root.FillWidth().PaddingX(0).DimDisabled(false).Draw(func(painter *n.Painter, r n.Rect) {
		played := float32(0)
		if duration > 0 {
			played = max(0, min(1, float32(position.Seconds()/duration.Seconds())))
		}
		track := n.Rect{X: r.X, Y: r.Y + (r.H-4)/2, W: r.W, H: 4}
		painter.Fill(track, t.Tokens.Color(colors.Track), 2)
		painter.Fill(n.Rect{X: track.X, Y: track.Y, W: track.W * played, H: track.H}, foreground, 2)
	})
	// MultiSliderBase places a 16-point thumb over the track's middle: the
	// dot is drawn smaller inside it, so it stays centered at every point.
	for _, thumb := range parts.Thumbs {
		thumb.Radius(8).FocusRing(true).Center().Children(func() {
			n.Box(ctx).Size(12, 12).Radius(6).Background(foreground)
		})
	}
}
