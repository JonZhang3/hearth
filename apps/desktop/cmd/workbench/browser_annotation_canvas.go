package main

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	b "github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	"github.com/egoist/mygo"
	"github.com/google/uuid"
)

// The editing surface owns an inert document so navigation, scrolling or new
// content in the source tab cannot move strokes or destroy an in-progress edit.
func (d *desktop) createAnnotationCanvas(ctx context.Context, s *browserAnnotationSession, load func(*browserAnnotationSession) error) error {
	type opened struct {
		page   *browserPage
		canvas *browserAnnotationSession
		config []byte
	}
	start, err := browserOnMain(ctx, func() (opened, error) {
		p := d.browser.pages[s.key]
		if p == nil || !d.annotationAttached(p, s) || d.browser.engine == nil {
			return opened{}, context.Canceled
		}
		if s.canvas != nil {
			return opened{}, errors.New("annotation canvas is already open")
		}
		childCtx, cancel := context.WithCancel(s.ctx)
		child := &browserAnnotationSession{captureID: uuid.NewString(), parent: s, key: s.key, view: s.view, id: s.id, ctx: childCtx, cancel: cancel}
		notify := func(ev b.Event) {
			switch ev.Kind {
			case b.AutomationReply:
				if wait, ok := d.browser.agentReplies[ev.A]; ok {
					wait.ch <- ev
					delete(d.browser.agentReplies, ev.A)
				}
			case b.Crash, b.GuestClosed:
				// Leave the CEF callback before closing its guest. The source
				// selection can still be edited when its document survives.
				go mygo.RunOnMain(func() {
					if p.annotation != s || s.canvas != child {
						return
					}
					if s.navigated {
						d.closeAnnotation(p)
					} else {
						d.releaseAnnotationCanvas(s)
					}
					if !s.busy {
						d.toasts.Show(u.ToastError, d.tr.BrowserPageLoadFailed(), u.ToastOptions{})
					}
					d.window.Invalidate()
				})
			case b.Shortcut:
				if p.annotation == s && s.showCanvas {
					d.browserGuestShortcut(p, ev.A, ev.B != 0)
				}
			}
		}
		var guest *b.Page
		var err error
		if p.page.OpenOverlay != nil {
			guest, err = p.page.OpenOverlay("private-annotation-"+s.id, blankBrowserPage, notify)
		} else {
			guest, err = d.browser.engine.Open(d.window, "private-annotation-"+s.id, blankBrowserPage, notify)
		}
		if err != nil {
			cancel()
			return opened{}, err
		}
		child.guest = &browserPage{page: guest}
		s.canvas = child
		s.capturedTab = p.tab
		guest.Send(b.Zoom, "", p.tab.Zoom*p.surfaceZoom())
		d.window.Invalidate()
		return opened{p, child, d.annotationConfig()}, nil
	})
	if err != nil {
		return err
	}
	err = browserPoll(ctx, func() bool {
		var t struct {
			FrameTree struct{ Frame struct{ ID string } }
		}
		return d.annotationCDP(ctx, start.canvas, "Page.getFrameTree", nil, &t) == nil && t.FrameTree.Frame.ID != ""
	})
	if err == nil {
		err = d.initAnnotationWorld(ctx, start.canvas, start.config)
	}
	if err == nil {
		err = browserPoll(ctx, func() bool {
			var sized bool
			return d.annotationEval(ctx, start.canvas, "innerWidth > 1 && innerHeight > 1", &sized) == nil && sized
		})
	}
	if err == nil {
		err = load(start.canvas)
	}
	if err == nil {
		err = d.presentAnnotationCanvas(ctx, start.canvas)
	}
	if err == nil {
		_, err = browserOnMain(ctx, func() (bool, error) {
			if s.canvas != start.canvas {
				return false, context.Canceled
			}
			s.canvasReady = true
			return true, nil
		})
	}
	if err != nil {
		_, _ = browserOnMain(s.ctx, func() (bool, error) {
			if p := d.browser.pages[s.key]; p != nil && p.annotation == s && s.canvas == start.canvas {
				d.releaseAnnotationCanvas(s)
			}
			return true, nil
		})
		return err
	}
	go d.watchAnnotation(start.page, start.canvas)
	return nil
}

// The live page stays mounted. A viewport readback here can briefly replace
// Chromium's displayed surface with the capture bounds.
func (d *desktop) presentAnnotationCanvas(ctx context.Context, canvas *browserAnnotationSession) error {
	placed, err := browserOnMain(ctx, func() (chan struct{}, error) {
		s := canvas.parent
		p := d.browser.pages[s.key]
		if p == nil || !d.annotationAttached(p, s) || s.canvas != canvas {
			return nil, context.Canceled
		}
		if s.showCanvas {
			return nil, nil
		}
		if p.page.OpenOverlay != nil {
			d.showAnnotationCanvas(p, s, true)
			return nil, nil
		}
		placed := make(chan struct{})
		s.presented = placed
		d.showAnnotationCanvas(p, s, true)
		return placed, nil
	})
	if err != nil || placed == nil {
		return err
	}
	select {
	case <-placed:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (d *desktop) showAnnotationCanvas(p *browserPage, s *browserAnnotationSession, show bool) {
	s.showCanvas = show
	if !d.annotationVisible(p, s) {
		// A hidden page's canvas shows, or stays hidden, when the page does.
		d.window.Invalidate()
		return
	}
	if p.page.OpenOverlay != nil {
		visible := 0.0
		if show {
			visible = 1
		}
		s.canvas.guest.page.Send(b.Visible, "", visible)
	}
	if show {
		s.canvas.guest.page.Send(b.Focus, "", 0)
	} else {
		p.page.Send(b.Focus, "", 0)
	}
	d.window.Invalidate()
}

// presentAnnotationCanvasPage hides the drawing canvas's page with its
// browser page, and on return restores what the canvas showed.
func presentAnnotationCanvasPage(p *browserPage, s *browserAnnotationSession, shown bool) {
	if s == nil || s.canvas == nil {
		return
	}
	visible := 0.0
	if shown && (p.page.OpenOverlay == nil || s.showCanvas) {
		visible = 1
	}
	s.canvas.guest.page.Send(b.Visible, "", visible)
}

func (d *desktop) releaseAnnotationCanvas(s *browserAnnotationSession) {
	if s.canvas == nil {
		return
	}
	canvas := s.canvas
	s.canvas = nil
	s.canvasReady = false
	s.presented = nil
	s.showCanvas = false
	canvas.cancel()
	canvas.guest.page.Close()
	d.browser.engine.ReleasePrivateProfile("private-annotation-" + canvas.id)
}

func (d *desktop) switchAnnotationTool(p *browserPage, owner *browserAnnotationSession, tool string) {
	canvas := owner.canvas
	if tool == "select" {
		if !owner.showCanvas {
			return
		}
		navigated := owner.navigated
		d.runAnnotation(p, func(ctx context.Context) error {
			ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			// The original document may have navigated while the drawing was open.
			if navigated {
				return d.annotationEval(ctx, canvas, "hearthAnnotation.editObjects()", nil)
			}
			var state json.RawMessage
			if err := d.annotationEval(ctx, canvas, "hearthAnnotation.selectionState()", &state); err != nil {
				return err
			}
			var keep bool
			if err := d.annotationEval(ctx, owner, "hearthAnnotation.resumeSelection("+string(state)+")", &keep); err != nil {
				return err
			}
			_, err := browserOnMain(ctx, func() (bool, error) {
				if p.annotation != owner || owner.canvas != canvas || owner.navigated {
					return false, nil
				}
				if keep || owner.edit != nil {
					d.showAnnotationCanvas(p, owner, false)
				} else {
					d.releaseAnnotationCanvas(owner)
					if d.annotationVisible(p, owner) {
						p.page.Send(b.Focus, "", 0)
					}
				}
				return true, nil
			})
			return err
		})
		return
	}
	if owner.showCanvas {
		return
	}
	d.runAnnotation(p, func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		if canvas == nil {
			return d.captureAnnotation(ctx, owner, tool)
		}
		if err := d.syncAnnotationSelection(ctx, owner, canvas, tool); err != nil {
			return err
		}
		return d.presentAnnotationCanvas(ctx, canvas)
	})
}
