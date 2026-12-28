package main

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	b "github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/egoist/mygo"
)

type browserAgentRect struct {
	X, Y, W, H     float64
	AlreadyChecked bool
}

func (r browserAgentRect) center() *b.PointerPoint {
	return &b.PointerPoint{X: r.X + r.W/2, Y: r.Y + r.H/2}
}

type browserPointerAction func(i18n.Translator) string

const (
	pointerMove = iota
	pointerAct
	pointerClick
)

type browserAgentPointer struct {
	sequence uint64
	reduced  bool
	travel   bool
}

func (p *browserPage) clearBrowserPointer() {
	p.pointerSequence++
	if p.page != nil {
		p.page.Send(b.AutomationMarker, "", 0)
	}
}

// showBrowserAgentPointer starts a presentation only for a visible guest.
// Subsequent stages must still own it after navigation or tab changes.
func (d *desktop) showBrowserAgentPointer(ctx context.Context, lease *browserAgentLease, epoch int, pointer browserAgentPointer, point *b.PointerPoint, label browserPointerAction, phase int) (browserAgentPointer, error) {
	return browserOnMain(ctx, func() (browserAgentPointer, error) {
		page, err := d.browserAgentPage(lease, epoch)
		if err != nil {
			return browserAgentPointer{}, err
		}
		if !page.visible || !d.browserActive(lease.key) || page.annotation != nil {
			return browserAgentPointer{}, nil
		}
		if pointer.sequence == 0 {
			page.pointerSequence++
			pointer = browserAgentPointer{sequence: page.pointerSequence, reduced: mygo.Theme.Preferences().ReduceMotion}
			pointer.travel = phase == pointerMove && !pointer.reduced && page.page.HasAutomationPointer()
		} else if pointer.sequence != page.pointerSequence {
			return browserAgentPointer{}, nil
		}
		if phase == pointerMove && pointer.travel {
			label = i18n.Translator.BrowserPointerMoving
		}
		d.sendBrowserAgentPointer(page, pointer, point, label, phase)
		return pointer, nil
	})
}

func (d *desktop) sendBrowserAgentPointer(page *browserPage, pointer browserAgentPointer, point *b.PointerPoint, label browserPointerAction, phase int) {
	fill, ink := d.theme.Tokens.Color("primary"), d.theme.Tokens.Color("primary-foreground")
	marker := b.PointerMarker{Sequence: pointer.sequence, Label: label(d.tr), LabelMS: 1000, HoldMS: 10000, Font: d.theme.UIFont, FontSize: d.theme.UIFontSize - 2,
		Fill: [3]uint8{fill.R, fill.G, fill.B}, Ink: [3]uint8{ink.R, ink.G, ink.B}, ReduceMotion: pointer.reduced}
	if point != nil {
		zoom := page.tab.Zoom * page.surfaceZoom()
		if metrics := page.browserDeviceRenderMetrics(); metrics.Scale > 0 {
			zoom *= metrics.Scale
		}
		marker.Point = &b.PointerPoint{X: point.X * zoom, Y: point.Y * zoom}
	}
	if phase == pointerMove && pointer.travel {
		marker.MoveMS = b.PointerTravel.Milliseconds()
	}
	if !pointer.reduced {
		marker.FadeMS = 200
	}
	if phase == pointerClick {
		marker.RippleMS = 650
	}
	value, _ := json.Marshal(marker)
	page.page.Send(b.AutomationMarker, string(value), 0)
}

func (d *desktop) cancelBrowserAgentPointer(lease *browserAgentLease, pointer browserAgentPointer) {
	if pointer.sequence == 0 {
		return
	}
	mygo.RunOnMain(func() {
		page := d.browser.pages[lease.key]
		if page != nil && page.agentOwner == lease.id && int(page.generation) == lease.generation && page.pointerSequence == pointer.sequence {
			page.clearBrowserPointer()
		}
	})
}

func waitBrowserPointer(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (d *desktop) browserAgentPosition(ctx context.Context, lease *browserAgentLease, world, epoch, ref int, editable bool) (*b.PointerPoint, error) {
	var rect browserAgentRect
	err := d.browserEvaluate(ctx, lease, world, epoch, "target", map[string]any{
		"ref": ref, "type": editable, "action": true,
	}, &rect)
	if err != nil {
		return nil, err
	}
	return rect.center(), nil
}

var errBrowserPointerTargetMoved = errors.New("Browser target moved before clicking. Observe it again before retrying")
