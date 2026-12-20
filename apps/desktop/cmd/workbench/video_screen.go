package main

import (
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// videoControlsLinger is how long the controls of a full-screen video stay
// after the last input.
const videoControlsLinger = 2500 * time.Millisecond

// videoScreen shows one video over the whole screen. The video stays owned by
// the view it came from, which draws an empty place meanwhile.
type videoScreen struct {
	player   *n.VideoPlayer
	controls *u.VideoControlsState
	label    string
	// current reports whether the view it came from still presents the video.
	current func() bool
	dialog  u.DialogState
	// entered is whether the window went full screen for the video.
	entered            bool
	touched            time.Time
	pointerX, pointerY float32
}

func (d *desktop) openVideoScreen(player *n.VideoPlayer, controls *u.VideoControlsState, label string, current func() bool) {
	if d.videoScreen != nil {
		return
	}
	screen := &videoScreen{player: player, controls: controls, label: label, current: current}
	d.videoScreen = screen
	if d.window == nil {
		return
	}
	if !d.window.IsFullScreen() {
		screen.entered, d.videoScreenLeaving = true, false
		d.setWindowFullScreen(true)
	}
	d.window.Invalidate()
}

func (d *desktop) closeVideoScreen() {
	screen := d.videoScreen
	if screen == nil {
		return
	}
	d.videoScreen = nil
	if d.window == nil {
		return
	}
	if screen.entered {
		d.videoScreenLeaving = true
		d.setWindowFullScreen(false)
	}
	d.window.Invalidate()
}

// setWindowFullScreen runs after the current build, which a window that resizes
// at once would otherwise build inside.
func (d *desktop) setWindowFullScreen(full bool) {
	go mygo.RunOnMain(func() { d.window.SetFullScreen(full) })
}

// watchVideoScreen follows the window in and out of full screen, which the
// system animates and the person can also do from its menu.
func (d *desktop) watchVideoScreen() {
	d.window.OnEnterFullScreen(func() {
		// Leaving while it still entered did nothing.
		if d.videoScreenLeaving {
			d.window.SetFullScreen(false)
		}
	})
	d.window.OnLeaveFullScreen(func() {
		d.videoScreenLeaving = false
		if d.videoScreen != nil {
			d.videoScreen = nil
			d.window.Invalidate()
		}
	})
}

// videoPicture is a video that a click plays or pauses and a double click
// shows on the whole screen, where a player can only be in one place.
func (d *desktop) videoPicture(ctx *n.Context, player *n.VideoPlayer, w, h float32, label string, screen func()) {
	if d.videoScreen != nil && d.videoScreen.player == player {
		n.Box(ctx).Size(w, h).Shrink(0)
		return
	}
	view := n.Video(ctx, player).Size(w, h).Shrink(0).Fit(n.Contain).Radius(u.RadiusLG).Label(label).Focusable().FocusRingOffset(2)
	if view.Clicked() {
		u.ToggleMedia(u.VideoMedia{VideoPlayer: player})
	}
	if view.DoubleClicked() {
		screen()
	}
}

// mediaBar draws the controls of a player that sits in a page, and takes their
// keys while the focus is in around. volume adds the keys that would otherwise
// scroll.
func (d *desktop) mediaBar(ctx *n.Context, around n.Element, state *u.VideoControlsState, media u.MediaPlayer, screen func(), volume bool) {
	if video, ok := media.(u.VideoMedia); ok && d.videoScreen != nil && d.videoScreen.player == video.VideoPlayer {
		n.Box(ctx).Height(40).Shrink(0)
		return
	}
	options := u.VideoControlsOptions{Labels: d.videoLabels(), Colors: u.InlineVideoControls, Sound: &d.mediaSound, ToggleFullScreen: screen}
	d.theme.VideoControls(ctx, state, media, options).FillWidth().MaxWidth(u.VideoControlsWidth).Shrink(0)
	// The keys come after the bar, which knows by then where the focus is: a
	// key claimed around a focused button never presses it.
	if u.MediaKeys(ctx, func(key n.Key) bool { return !state.TakesKey(key) && around.Shortcut(0, key) }, media, options, volume) {
		ctx.AnimationFrame()
	}
}

func (d *desktop) videoScreenOverlay(ctx *n.Context) {
	screen := d.videoScreen
	if screen == nil {
		return
	}
	if screen.player.Err() != nil || !screen.current() {
		d.closeVideoScreen()
		return
	}
	d.lightboxShown = true
	t, now, media := d.theme, ctx.Now(), u.VideoMedia{VideoPlayer: screen.player}
	open := true
	t.DialogSurface(ctx, &screen.dialog, &open, u.DialogOptions{Title: screen.label}, nil, func(panel n.Element) {
		w, h := ctx.Size()
		options := u.VideoControlsOptions{
			Labels: d.videoLabels(), Colors: u.OverlayVideoControls, Sound: &d.mediaSound,
			ToggleFullScreen: func() { open = false }, FullScreen: true,
		}
		panel.Size(w, h).Background(t.Tokens.Color("media-stage"))
		panel.ObserveInput(func(event n.InputEvent) {
			if event.Kind == n.InputKeyDown {
				screen.touched = now
			}
		})
		if u.MediaKeys(ctx, func(key n.Key) bool { return panel.OverlayShortcut(0, key) }, media, options, true) {
			screen.touched = now
			ctx.AnimationFrame()
		}
		x, y, _ := panel.PointerPosition()
		if x != screen.pointerX || y != screen.pointerY || screen.touched.IsZero() {
			screen.pointerX, screen.pointerY, screen.touched = x, y, now
		}
		if screen.controls.Active() || !media.Playing() || media.Buffering() {
			screen.touched = now
		}
		// Every picture of the video builds the window, so a playing one
		// needs no timer to notice that the time is up.
		shown := now.Sub(screen.touched) < videoControlsLinger
		picture := n.Video(ctx.Key("picture"), screen.player).Absolute().Left(0).Top(0).Size(w, h).Fit(n.Contain).Label(screen.label).Focusable().FocusRing(false).AutoFocus()
		if !shown {
			picture.Cursor(n.CursorNone)
		}
		if picture.Clicked() {
			u.ToggleMedia(media)
		}
		if picture.DoubleClicked() {
			open = false
		}
		target := float32(0)
		if shown {
			target = 1
		}
		bar := t.VideoControls(ctx.Key("controls"), screen.controls, media, options).Absolute().Bottom(24).LeftPercent(50).TranslatePercent(-50, 0).
			Width(min(u.VideoControlsWidth, w-48)).IgnoreInput(!shown)
		bar.Opacity(bar.AnimateTo("shown", target, n.Animation{Duration: t.Tokens.Duration("motion-base"), Ease: t.Tokens.Easing("easing-standard"), NonMotion: true}))
	})
	if !open {
		d.closeVideoScreen()
	}
}
