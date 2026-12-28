package main

import (
	"context"
	"log"
	"runtime"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/intro"
	"github.com/JonZhang3/hearth/apps/desktop/internal/platform"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

const (
	// openingSkipTime is how long a skipped opening takes to fade away.
	openingSkipTime = 200 * time.Millisecond
	// The still picture stands in for the animation without motion or a GPU.
	openingStillFade = 350 * time.Millisecond
	openingStillTime = 1900 * time.Millisecond
	// openingHandover keeps the last frame until the page below has drawn its
	// own Hearthling in the same place.
	openingHandover = 120 * time.Millisecond
	// openingBehind is the opacity of the main window until it shows.
	openingBehind = .01
	// openingDeadline shows the main window even if the opening never does.
	openingDeadline = 15 * time.Second
	// openingStall ends an opening that no longer draws. The still picture
	// draws nothing for most of openingStillTime.
	openingStall = 2500 * time.Millisecond
)

// openingWindowRadius rounds the light as it opens into the main window.
func openingWindowRadius() float32 {
	if runtime.GOOS == "darwin" {
		return 10
	}
	return 0
}

// openingState is the animation of the first launch, or of the first one after
// an update from a version without it, in a transparent window over the desktop.
// The main window waits behind it, invisible.
type openingState struct {
	window *mygo.Window
	scene  *intro.Scene
	placed bool // Windows know where they are, so the light can open into the main one.

	started time.Time // Of the first frame shown.
	last    time.Time
	drawn   time.Time // Of the latest frame, by the wall clock.
	clock   float32   // Seconds the animation has played.
	still   bool

	leaving  time.Time // When it began to fade away early.
	revealed bool      // The main window shows.
	handed   bool      // The page draws Hearthling from now on.
	closing  bool
}

// playOpening shows the opening over the desktop, or reports false where a
// window cannot be transparent.
func (d *desktop) playOpening() bool {
	supported, placed := platform.TransparentWindows()
	if !supported {
		return false
	}
	scene, err := intro.NewScene()
	if err != nil {
		log.Printf("Prepare the opening: %v", err)
		return false
	}
	o := &openingState{scene: scene, placed: placed}
	d.opening = o
	// Showing the main window now keeps the work of its first frames out of the
	// animation, and tells where the page puts Hearthling. Until the light opens
	// into it, nobody sees it and it takes no clicks. It is not quite transparent,
	// as macOS counts such a window as hidden, and hidden windows get no frames.
	d.window.SetOpacity(2 * openingBehind)
	d.window.SetIgnoreMouseEvents(true)
	d.window.ShowInactive()
	// GTK applies no opacity before a window shows, and none it already has.
	d.window.SetOpacity(openingBehind)
	// The system may open the main window on another display than the primary
	// one, for example when a full-screen app covers that.
	area := mygo.Screen.DisplayMatching(d.window.Bounds()).WorkArea
	o.window = mygo.NewWindow(mygo.WindowOptions{
		Title: mygo.App.Name(), X: area.X, Y: area.Y, Width: area.Width, Height: area.Height,
		Hidden: true, Frameless: true, Transparent: true, DisableShadow: true, AlwaysOnTop: true, SkipTaskbar: true, AutoHideMenuBar: true,
		DisableResize: true, DisableMove: true, DisableMinimize: true, DisableMaximize: true, DisableFullScreen: true,
		Content: n.View(func(ctx *n.Context) { d.openingView(ctx, o) }),
	})
	room := intro.Bounds(n.Rect{W: float32(area.Width), H: float32(area.Height)})
	// The desktop around the room keeps working.
	o.window.SetInputRegion([]mygo.Rectangle{{X: int(room.X), Y: int(room.Y), Width: int(room.W), Height: int(room.H)}})
	o.window.OnReadyToShow(func() {
		o.window.Show()
		o.drawn = time.Now()
		d.watchOpening(o)
	})
	// Closing the window by any other way ends the opening too.
	o.window.OnClosed(func() { d.endOpening(o) })
	d.window.OnClosed(func() { d.closeOpening(o) })
	time.AfterFunc(openingDeadline, func() { mygo.RunOnMain(func() { d.closeOpening(o) }) })
	return true
}

// watchOpening ends an opening that gets no frames, as behind a full-screen app,
// so the main window does not stay invisible.
func (d *desktop) watchOpening(o *openingState) {
	if o.closing {
		return
	}
	left := openingStall - time.Since(o.drawn)
	if left <= 0 {
		d.closeOpening(o)
		return
	}
	time.AfterFunc(left, func() { mygo.RunOnMain(func() { d.watchOpening(o) }) })
}

// openingView is the content of the opening's window. It handles skipping and
// fades; the animation itself only paints.
func (d *desktop) openingView(ctx *n.Context, o *openingState) {
	ctx.Root().Background(n.Transparent)
	now := ctx.Now()
	box := n.Box(ctx).Fill().AccessHidden(true)
	// Asked in every build, as the frames of the animation do not build again.
	clicked, escaped := box.Clicked(), ctx.Shortcut(0, n.KeyEscape)
	if (clicked || escaped) && !o.handed && !o.started.IsZero() {
		d.leaveOpening(o, now)
	}
	level := float32(1)
	if o.still && !o.started.IsZero() {
		elapsed := now.Sub(o.started)
		level = min(1, float32(elapsed)/float32(openingStillFade))
		if elapsed < openingStillFade {
			ctx.AnimationFrame()
		} else if left := openingStillTime - elapsed; left > 0 {
			ctx.After(left)
		} else if o.leaving.IsZero() {
			d.leaveOpening(o, now)
		}
	}
	if !o.leaving.IsZero() {
		level = max(0, 1-float32(now.Sub(o.leaving))/float32(openingSkipTime))
		if level > 0 {
			ctx.AnimationFrame()
		} else {
			d.closeOpening(o)
		}
	}
	box.Opacity(level).Draw(func(p *n.Painter, r n.Rect) { d.paintOpening(p, r, o) })
}

// paintOpening draws one frame and moves the opening on to its next stage.
func (d *desktop) paintOpening(p *n.Painter, r n.Rect, o *openingState) {
	if o.window == nil || !o.window.IsVisible() {
		// The first frame comes before the window shows, and without a request
		// it could stay the only one.
		p.AnimationFrame()
		return
	}
	now := p.Now()
	o.drawn = time.Now()
	if o.started.IsZero() {
		o.started, o.last = now, now
		if o.still = p.Preferences().ReduceMotion || !p.Accelerated(); o.still {
			// The view fades the picture in from here.
			go mygo.RunOnMain(o.window.Invalidate)
			return
		}
	}
	if o.still {
		o.scene.Still(p, r)
		return
	}
	// A frame that comes late holds the animation instead of cutting it short.
	o.clock += min(.05, float32(now.Sub(o.last).Seconds()))
	o.last = now
	if o.placed {
		d.aimOpening(o)
	}
	o.scene.Paint(p, r, o.clock)
	reveal, end := float32(intro.Covered), float32(intro.End)
	if !o.placed {
		// The light cannot open into the main window, so it fades away over it.
		reveal, end = intro.Swell, intro.Covered
	} else if o.scene.Height == 0 {
		// Nobody lands on the workbench, which takes clicks again at once.
		end = intro.Faded
	}
	if o.clock >= reveal && !o.revealed {
		o.handed = !o.placed
		go mygo.RunOnMain(func() { d.revealBehindOpening(o) })
	}
	if o.clock < end {
		p.AnimationFrame()
	} else if !o.closing {
		o.closing, o.handed = true, true
		go func() {
			mygo.RunOnMain(d.window.Invalidate)
			time.Sleep(openingHandover)
			mygo.RunOnMain(o.window.Close)
		}()
	}
}

// aimOpening tells the scene where the main window and its page are, in the
// opening's own coordinates.
func (d *desktop) aimOpening(o *openingState) {
	main, here := d.window.ContentBounds(), o.window.ContentBounds()
	x, y := float32(main.X-here.X), float32(main.Y-here.Y)
	o.scene.Window = n.Rect{X: x, Y: y, W: float32(main.Width), H: float32(main.Height)}
	o.scene.Surface, o.scene.Radius = d.theme.Tokens.Color("background"), openingWindowRadius()
	if foot := d.onboarding.foot; foot != (n.Point{}) && d.preferences.Current.ShowHearthling {
		zoom := d.interfaceZoom() // The page's lengths are zoomed, the scene's are not.
		o.scene.Landing, o.scene.Height = n.Point{X: x + foot.X*zoom, Y: y + foot.Y*zoom}, d.onboarding.height*zoom
	}
}

// leaveOpening fades the opening away at once, over the main window.
func (d *desktop) leaveOpening(o *openingState, now time.Time) {
	o.leaving, o.handed = now, true
	go mygo.RunOnMain(func() { d.revealBehindOpening(o) })
}

// revealBehindOpening makes the main window an ordinary one.
func (d *desktop) revealBehindOpening(o *openingState) {
	if o.revealed || d.window == nil || d.window.IsDestroyed() {
		return
	}
	o.revealed = true
	d.window.SetIgnoreMouseEvents(false)
	d.window.SetOpacity(1)
	d.window.Focus()
	d.window.Invalidate()
}

// closeOpening closes the opening's window, once.
func (d *desktop) closeOpening(o *openingState) {
	if !o.closing {
		o.closing = true
		go mygo.RunOnMain(o.window.Close)
	}
}

// endOpening leaves the main window alone, however the opening's window closed.
func (d *desktop) endOpening(o *openingState) {
	o.closing = true
	d.opening = nil
	d.revealBehindOpening(o)
	d.reportOpeningEnd()
	if !d.onboardingShown() && d.quitRequest == nil {
		// The workbench opens at once. After the pages, finishOnboarding does this.
		d.hearthlingArrives = true
		d.requestInitialNotificationPermission()
		d.window.Invalidate()
	}
}

// reportOpeningEnd lets the Runtime start other programs, for which the system
// may ask the person for permissions.
func (d *desktop) reportOpeningEnd() {
	go func() {
		if err := d.client.EndOpening(context.Background()); err != nil {
			log.Printf("Report the end of the opening: %v", err)
		}
	}()
}
