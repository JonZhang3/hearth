package app

import (
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"time"
)

// ProviderActivityWindow is host-owned window state. Destroyed windows do not
// contribute; visibility excludes minimized windows, while focus is independent.
type ProviderActivityWindow struct{ Visible, Minimized, Focused, Destroyed bool }
type ProviderActivityAPI interface {
	ReportProviderBackgroundActivity(context.Context, c.ProviderBackgroundActivity) error
}

// ProviderActivityController mirrors Renderer lease renewal plus Main's aggregate
// window override. Public methods run on the UI dispatcher; timer callbacks are
// dispatched there before querying native windows. RPC runs off the UI thread.
type ProviderActivityController struct {
	ctx             context.Context
	api             ProviderActivityAPI
	dispatch        func(func())
	windows         func() []ProviderActivityWindow
	now             func() time.Time
	mounted         bool
	lifetime        uint64
	lastInteraction int64
	stop            chan struct{}
}

func NewProviderActivityController(ctx context.Context, api ProviderActivityAPI, dispatch func(func()), windows func() []ProviderActivityWindow, now func() time.Time) *ProviderActivityController {
	if ctx == nil || api == nil || dispatch == nil || windows == nil {
		panic("Provider activity requires Runtime and native window owners")
	}
	if now == nil {
		now = time.Now
	}
	return &ProviderActivityController{ctx: ctx, api: api, dispatch: dispatch, windows: windows, now: now}
}
func (controller *ProviderActivityController) Mount() {
	if controller.mounted {
		return
	}
	controller.mounted = true
	controller.lifetime++
	controller.lastInteraction = controller.now().UnixMilli()
	controller.stop = make(chan struct{})
	lifetime, stop := controller.lifetime, controller.stop
	controller.Report()
	go func() {
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-controller.ctx.Done():
				return
			case <-ticker.C:
				controller.dispatch(func() {
					if controller.mounted && controller.lifetime == lifetime {
						controller.Report()
					}
				})
			}
		}
	}()
}

// Interaction is called for pointerdown, keydown and detached-host interaction,
// not incidental pointer movement or background Provider events.
func (controller *ProviderActivityController) Interaction() {
	if !controller.mounted {
		return
	}
	controller.lastInteraction = controller.now().UnixMilli()
	controller.Report()
}

// Report is called on focus and visibility changes as well as periodic renewal.
// It queries all host windows rather than trusting the initiating view's flags.
func (controller *ProviderActivityController) Report() {
	if !controller.mounted {
		return
	}
	report := controller.snapshot()
	go func() { _ = controller.api.ReportProviderBackgroundActivity(controller.ctx, report) }()
}
func (controller *ProviderActivityController) snapshot() c.ProviderBackgroundActivity {
	now := controller.now()
	report := c.ProviderBackgroundActivity{Scope: "provider-status", TTLMS: 45000, ObservedAt: now.UTC().Format("2006-01-02T15:04:05.000Z"), RecentlyInteracted: now.UnixMilli()-controller.lastInteraction <= 45000}
	for _, window := range controller.windows() {
		if window.Destroyed {
			continue
		}
		report.Visible = report.Visible || (window.Visible && !window.Minimized)
		report.Focused = report.Focused || window.Focused
	}
	return report
}
func (controller *ProviderActivityController) Unmount() {
	if !controller.mounted {
		return
	}
	controller.mounted = false
	controller.lifetime++
	close(controller.stop)
}
