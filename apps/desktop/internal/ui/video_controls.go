package ui

import (
	"math"
	"strconv"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	n "github.com/egoist/mygo/ui"
)

type VideoLabels struct {
	Play, Pause, Position      string
	Volume, Mute, Unmute       string
	Speed                      string
	FullScreen, ExitFullScreen string
}

// VideoControlsColors are the theme tokens of the bar. An empty Background
// leaves it on the surface around it.
type VideoControlsColors struct{ Background, Foreground, Track string }

var (
	OverlayVideoControls = VideoControlsColors{Background: "media-control", Foreground: "media-control-foreground", Track: "media-control-track"}
	InlineVideoControls  = VideoControlsColors{Foreground: "foreground", Track: "edge"}
)

const (
	mediaSeekStep     = 5 * time.Second
	mediaSeekPage     = 30 * time.Second
	mediaVolumeStep   = .1
	mediaBufferDelay  = 300 * time.Millisecond
	mediaVolumeWidth  = 72
	mediaTrackHeight  = 32  // as the buttons beside it
	mediaVolumeMinBar = 420 // narrower, only the mute button remains
	mediaTimeMinBar   = 280 // narrower, the position gets the room of the times
)

// VideoControlsWidth is as wide as the bar gets.
const VideoControlsWidth = 560

var mediaRates = []float64{.5, .75, 1, 1.25, 1.5, 2}

// MediaPlayer is the video or sound that VideoControls plays and seeks.
type MediaPlayer interface {
	Ready() bool
	Playing() bool
	// Buffering reports a player that waits for data.
	Buffering() bool
	Duration() time.Duration
	Position() time.Duration
	Play()
	Pause()
	Seek(time.Duration)
	Volume() float64
	ChangeVolume(float64)
	Rate() float64
	ChangeRate(float64)
}

// VideoMedia adapts a video to the shared controls.
type VideoMedia struct{ *n.VideoPlayer }

func (v VideoMedia) ChangeVolume(volume float64) { v.SetVolume(volume) }
func (v VideoMedia) ChangeRate(rate float64)     { v.SetRate(rate) }

// MediaSound is the volume a person chose, for everything that plays.
type MediaSound struct {
	muted bool
	// quiet is how far the volume is turned down, so the zero value is loud.
	quiet float64
	// last is quiet as it was before the volume was turned to nothing.
	last float64
}

func (s *MediaSound) silent() bool { return s.muted || s.quiet >= 1 }

func (s *MediaSound) volume() float64 {
	if s.silent() {
		return 0
	}
	return 1 - s.quiet
}

func (s *MediaSound) set(volume float64) {
	s.muted, s.quiet = false, 1-max(0, min(1, volume))
	// Steps add up inexactly, and near silence would not count as silent.
	if s.quiet < .001 {
		s.quiet = 0
	} else if s.quiet > .999 {
		s.quiet = 1
	}
}

// settle keeps the volume as the one to return to from silence. A drag settles
// only where it ends, so one to nothing returns to where it began.
func (s *MediaSound) settle() {
	if s.quiet < 1 {
		s.last = s.quiet
	}
}

func (s *MediaSound) step(by float64) {
	s.settle()
	s.set(s.volume() + by)
	s.settle()
}

func (s *MediaSound) toggle() {
	if !s.silent() {
		s.muted = true
		return
	}
	s.muted = false
	if s.quiet >= 1 {
		s.quiet = s.last
	}
}

// apply turns player to the chosen volume. A muted player would count as a
// picture without sound, which stands still under reduced motion, so silence is
// a volume of zero.
func (s *MediaSound) apply(player MediaPlayer) {
	if volume := s.volume(); math.Abs(player.Volume()-volume) > .001 {
		player.ChangeVolume(volume)
	}
}

// VideoControlsState holds a video paused while its position is dragged.
type VideoControlsState struct {
	scrubbing bool
	// resume is whether the video played before the drag.
	resume bool
	// keyed is whether the position was last moved from the keyboard.
	keyed bool
	rates ContextMenuState
	// volumeOpen shows the volume beside its button.
	volumeOpen, volumeHeld bool
	waiting                time.Time
	hovered                bool
	width                  float32 // of the bar as it was last drawn
	// buttonFocused is whether the focus is on a button of the bar, or in the
	// menu of one.
	buttonFocused bool
}

// TakesKey reports whether the bar, as just drawn, has a button focused that
// key presses. A page that takes the player's keys must leave it that one.
func (s *VideoControlsState) TakesKey(key n.Key) bool {
	return key == n.KeySpace && s.buttonFocused
}

// Active reports whether the pointer is using the controls, which then stay.
func (s *VideoControlsState) Active() bool {
	return s.hovered || s.scrubbing || s.volumeHeld || s.rates.Open
}

type VideoControlsOptions struct {
	Labels VideoLabels
	Colors VideoControlsColors
	Sound  *MediaSound
	// ToggleFullScreen shows the video on the whole screen, or ends it. Nil
	// leaves its button out.
	ToggleFullScreen func()
	FullScreen       bool
}

// ToggleMedia plays or pauses player.
func ToggleMedia(player MediaPlayer) {
	if player.Playing() {
		player.Pause()
	} else {
		player.Play()
	}
}

func seekMedia(player MediaPlayer, by time.Duration) {
	if duration := player.Duration(); player.Ready() && duration > 0 {
		player.Seek(max(0, min(duration, player.Position()+by)))
	}
}

// MediaKeys acts on the keys that pressed reports, and reports whether one was:
// Space plays, the arrows seek, M mutes and F goes full screen. volume adds the
// vertical arrows, for a player that does not scroll with a page. A key held
// down goes on seeking and changing the volume, but toggles only once.
func MediaKeys(ctx *n.Context, pressed func(n.Key) bool, player MediaPlayer, o VideoControlsOptions, volume bool) bool {
	keys := []n.Key{n.KeySpace, n.KeyLeft, n.KeyRight, n.KeyM}
	if volume {
		keys = append(keys, n.KeyUp, n.KeyDown)
	}
	if o.ToggleFullScreen != nil {
		keys = append(keys, n.KeyF)
	}
	acted := false
	for _, key := range keys {
		// Asking for a key is what claims it, so every one is asked for.
		if !pressed(key) {
			continue
		}
		if ctx.ShortcutRepeated() && (key == n.KeySpace || key == n.KeyM || key == n.KeyF) {
			continue
		}
		acted = true
		switch key {
		case n.KeySpace:
			if player.Ready() {
				ToggleMedia(player)
			}
		case n.KeyLeft:
			seekMedia(player, -mediaSeekStep)
		case n.KeyRight:
			seekMedia(player, mediaSeekStep)
		case n.KeyM:
			o.Sound.toggle()
		case n.KeyUp:
			o.Sound.step(mediaVolumeStep)
		case n.KeyDown:
			o.Sound.step(-mediaVolumeStep)
		case n.KeyF:
			o.ToggleFullScreen()
		}
	}
	if !acted {
		return false
	}
	o.Sound.apply(player)
	return true
}

// VideoControls is the bar that plays, pauses and seeks player, and sets its
// speed and volume.
func (t *Theme) VideoControls(ctx *n.Context, s *VideoControlsState, player MediaPlayer, o VideoControlsOptions) n.Element {
	o.Sound.apply(player)
	ready, duration, position := player.Ready(), player.Duration(), player.Position()
	labels, foreground := o.Labels, t.Tokens.Color(o.Colors.Foreground)
	bar := n.Row(ctx).Padding(4).Gap(2).AlignItems(n.Center).Radius(RadiusXL)
	if o.Colors.Background != "" {
		bar.Background(t.Tokens.Color(o.Colors.Background))
	}
	s.hovered, s.buttonFocused = bar.Hovered(), false
	width := s.width
	bar.Draw(func(_ *n.Painter, r n.Rect) {
		// The last resize has no build after it to see the room it left.
		if r.W != s.width {
			s.width = r.W
			ctx.Invalidate()
		}
	})
	icon := func(key, label string, disabled bool, draw func()) n.Element {
		button := t.Button(ctx.Key(key), ButtonOptions{Label: label, Variant: ButtonGhost, Size: "icon", Disabled: disabled, Children: draw}).
			Radius(32 / 2.0).TextColor(foreground).Shrink(0)
		s.buttonFocused = s.buttonFocused || button.Focused()
		return t.Tooltip(ctx.Key(key+"-tip"), button, label)
	}
	return bar.Children(func() {
		label, glyph := labels.Pause, "PauseIcon"
		if !player.Playing() {
			label, glyph = labels.Play, "PlayIcon"
		}
		waiting := s.buffering(ctx, player)
		if icon("play", label, !ready, func() {
			if waiting {
				t.Spinner(ctx, "").Size(14, 14).AccessHidden(true)
				return
			}
			n.Icon(ctx, icons.Filled(glyph)).Size(14, 14)
		}).Clicked() {
			ToggleMedia(player)
		}
		n.Box(ctx).Grow(1).MinWidth(0).MarginX(8).Children(func() {
			t.videoScrubber(ctx, s, player, position, duration, labels.Position, o.Colors, !ready || duration <= 0)
		})
		if width <= 0 || width >= mediaTimeMinBar {
			n.Text(ctx, FormatMediaTime(position)+" / "+FormatMediaTime(duration)).Shrink(0).MarginX(6).
				FontSize(t.CaptionFontSize()).FontFeatures("tnum").TextColor(foreground)
		}
		t.mediaVolume(ctx, s, player, o, width <= 0 || width >= mediaVolumeMinBar, icon)
		t.mediaRate(ctx, s, player, labels.Speed, foreground)
		if o.ToggleFullScreen != nil {
			label, glyph := labels.FullScreen, "ArrowExpand01Icon"
			if o.FullScreen {
				label, glyph = labels.ExitFullScreen, "ArrowShrink01Icon"
			}
			if icon("screen", label, !ready, func() { n.Icon(ctx, icons.Get(glyph, false)).Size(16, 16) }).Clicked() {
				o.ToggleFullScreen()
			}
		}
	})
}

// buffering reports a wait long enough to show, unlike that of a seek.
func (s *VideoControlsState) buffering(ctx *n.Context, player MediaPlayer) bool {
	if !player.Playing() || !player.Buffering() || s.scrubbing {
		s.waiting = time.Time{}
		return false
	}
	if s.waiting.IsZero() {
		s.waiting = ctx.Now()
	}
	if ctx.Now().Sub(s.waiting) >= mediaBufferDelay {
		return true
	}
	ctx.AnimationFrame()
	return false
}

// mediaVolume mutes the player with its button, and slides the volume out
// beside it while it is pointed at or focused.
func (t *Theme) mediaVolume(ctx *n.Context, s *VideoControlsState, player MediaPlayer, o VideoControlsOptions, roomy bool, icon func(string, string, bool, func()) n.Element) {
	sound := o.Sound
	group := n.Row(ctx.Key("volume")).AlignItems(n.Center).Shrink(0)
	open := roomy && (group.Hovered() || s.volumeOpen || s.volumeHeld)
	target := float32(0)
	if open {
		target = 1
	}
	shown := group.AnimateTo("volume", target, n.Animation{Duration: t.Tokens.Duration("motion-base"), Ease: t.Tokens.Easing("easing-standard")})
	s.volumeOpen = false
	group.Children(func() {
		if roomy {
			box := n.Box(ctx).Width(mediaVolumeWidth * shown).Height(32).Shrink(0).Clip().Opacity(shown).IgnoreInput(!open)
			box.Children(func() {
				n.Row(ctx).Absolute().Right(0).Top(0).Width(mediaVolumeWidth).Height(32).PaddingX(8).AlignItems(n.Center).Children(func() {
					values := []float64{sound.volume()}
					change := func(values []float64) {
						if len(values) > 0 {
							sound.set(values[0])
							sound.apply(player)
						}
					}
					parts := n.MultiSliderBase(ctx, &values, n.MultiSliderOptions{Min: 0, Max: 1, Step: .05, Controlled: true, Label: o.Labels.Volume,
						OnValueChange: change,
						OnValueCommit: func(values []float64) {
							change(values)
							sound.settle()
						},
					})
					t.mediaTrack(ctx, parts, float32(values[0]), o.Colors)
					s.volumeHeld = parts.Root.Pressed()
					for _, thumb := range parts.Thumbs {
						s.volumeHeld = s.volumeHeld || thumb.Pressed()
						s.volumeOpen = s.volumeOpen || thumb.FocusVisible()
					}
				})
			})
		}
		label, glyph := o.Labels.Mute, "VolumeHighIcon"
		if sound.silent() {
			label, glyph = o.Labels.Unmute, "VolumeMute02Icon"
		}
		button := icon("mute", label, false, func() { n.Icon(ctx, icons.Get(glyph, false)).Size(16, 16) })
		s.volumeOpen = s.volumeOpen || button.FocusVisible()
		if button.Clicked() {
			sound.toggle()
			sound.apply(player)
			ctx.Invalidate()
		}
	})
}

func (t *Theme) mediaRate(ctx *n.Context, s *VideoControlsState, player MediaPlayer, label string, foreground n.Color) {
	name := func(rate float64) string { return strconv.FormatFloat(rate, 'f', -1, 64) + "×" }
	current := player.Rate()
	button := t.Button(ctx.Key("rate"), ButtonOptions{Label: label + " " + name(current), Variant: ButtonGhost, Children: func() {
		n.Text(ctx, name(current)).FontSize(t.CaptionFontSize()).FontFeatures("tnum")
	}}).Height(32).Width(44).Padding(0).Radius(32 / 2.0).TextColor(foreground).Shrink(0)
	s.buttonFocused = s.buttonFocused || button.Focused() || s.rates.Open
	t.TooltipWithOptions(ctx.Key("rate-tip"), button, label, TooltipOptions{Hidden: s.rates.Open})
	actions := make([]ContextMenuAction, 0, len(mediaRates))
	for _, rate := range mediaRates {
		checked := rate == current
		actions = append(actions, ContextMenuAction{ID: name(rate), Label: name(rate), Checked: &checked})
	}
	s.rates.Above, s.rates.FitContent, s.rates.MinWidth = true, true, 112
	if id := t.ContextMenu(ctx.Key("rates"), &s.rates, button, actions); id != "" {
		for _, rate := range mediaRates {
			if name(rate) == id {
				player.ChangeRate(rate)
				ctx.Invalidate()
			}
		}
	}
}

// videoScrubber shows how far the video played, and seeks it where it is
// pressed or dragged to, holding it paused while dragged.
func (t *Theme) videoScrubber(ctx *n.Context, s *VideoControlsState, player MediaPlayer, position, duration time.Duration, label string, colors VideoControlsColors, disabled bool) {
	const step = .1
	values := []float64{position.Seconds()}
	seek := func(values []float64) {
		if len(values) > 0 {
			player.Seek(time.Duration(values[0] * float64(time.Second)))
		}
	}
	n.Box(ctx).FillWidth().ObserveInput(func(event n.InputEvent) {
		switch event.Kind {
		case n.InputKeyDown:
			// A key pressed during a drag, as to mute, leaves it a drag.
			s.keyed = !s.scrubbing
		case n.InputPointerDown:
			s.keyed = false
		}
	}).Children(func() {
		parts := n.MultiSliderBase(ctx, &values, n.MultiSliderOptions{
			Min: 0, Max: max(duration.Seconds(), .001), Step: step, Disabled: disabled, Controlled: true, Label: label,
			OnValueChange: func(values []float64) {
				if s.keyed && len(values) > 0 {
					// A pointer needs a finer step than a key does.
					by := values[0] - position.Seconds()
					switch moved := math.Abs(by); {
					case moved <= 1.5*step:
						seekMedia(player, time.Duration(math.Copysign(float64(mediaSeekStep), by)))
					case moved <= 10.5*step:
						seekMedia(player, time.Duration(math.Copysign(float64(mediaSeekPage), by)))
					default:
						seek(values)
					}
					return
				}
				if !s.scrubbing {
					s.scrubbing, s.resume = true, player.Playing()
					player.Pause()
				}
				seek(values)
			},
			OnValueCommit: func(values []float64) {
				if s.keyed {
					return
				}
				seek(values)
				if s.scrubbing && s.resume {
					player.Play()
				}
				s.scrubbing, s.resume = false, false
			},
		})
		played := float32(0)
		if duration > 0 {
			played = max(0, min(1, float32(position.Seconds()/duration.Seconds())))
		}
		t.mediaTrack(ctx, parts, played, colors)
	})
}

// mediaTrack draws a slider of the bar, filled up to fraction.
func (t *Theme) mediaTrack(ctx *n.Context, parts n.MultiSliderParts, fraction float32, colors VideoControlsColors) {
	foreground := t.Tokens.Color(colors.Foreground)
	// The whole height of the bar takes the pointer, not only the thin track.
	parts.Root.FillWidth().Height(mediaTrackHeight).PaddingX(0).DimDisabled(false).Draw(func(painter *n.Painter, r n.Rect) {
		// The track ends where the dot does, and fills up to its middle.
		track := n.Rect{X: r.X + 2, Y: r.Y + (r.H-4)/2, W: r.W - 4, H: 4}
		painter.Fill(track, t.Tokens.Color(colors.Track), 2)
		painter.Fill(n.Rect{X: track.X, Y: track.Y, W: 6 + (r.W-16)*fraction, H: track.H}, foreground, 2)
	})
	// MultiSliderBase places a 16-point thumb over the track's middle: the
	// dot is drawn smaller inside it, so it stays centered at every point.
	for _, thumb := range parts.Thumbs {
		thumb.Top((mediaTrackHeight - 16) / 2).Radius(8).FocusRing(true).Center().Children(func() {
			n.Box(ctx).Size(12, 12).Radius(6).Background(foreground)
		})
	}
}
