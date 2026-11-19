package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/platform"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// mountHostActivity keeps the Provider demand lease owned by the application,
// including while Settings replaces the visible Chat surface. Reports are
// serialized so a slow response cannot replay an older lock/focus state last.
func (d *desktop) mountHostActivity(root string) {
	ctx, cancel := context.WithCancel(context.Background())
	type report struct {
		power    c.ProviderHostPowerState
		activity c.ProviderBackgroundActivity
	}
	queue := make(chan report, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		var previous *c.ProviderHostPowerState
		for {
			select {
			case <-ctx.Done():
				return
			case next := <-queue:
				if previous == nil || *previous != next.power {
					if err := d.client.UpdateProviderHostPower(ctx, next.power); err == nil {
						value := next.power
						previous = &value
					}
				}
				err := d.client.ReportProviderBackgroundActivity(ctx, next.activity)
				// Opt-in evidence contains only host policy fields, never user text.
				// It distinguishes an occluded window from a stalled UI dispatcher.
				if os.Getenv("HEARTH_RUN_WINDOW_TESTS") == "1" && os.Getenv("HEARTH_VALIDATE_SETTINGS") == "1" {
					message := ""
					if err != nil {
						message = err.Error()
					}
					data, _ := json.Marshal(struct {
						Power    c.ProviderHostPowerState     `json:"power"`
						Activity c.ProviderBackgroundActivity `json:"activity"`
						Error    string                       `json:"error,omitempty"`
					}{next.power, next.activity, message})
					_ = os.WriteFile(filepath.Join(root, "validation-host-activity.json"), data, 0600)
				}
			}
		}
	}()
	state := c.ProviderHostPowerState{ThermalState: "unknown"}
	lastInteraction := time.Now()
	closed := false
	reportCurrent := func() {
		if closed {
			return
		}
		visible, focused := false, false
		for _, window := range mygo.Windows() {
			visible = visible || window.IsVisible() && !window.IsMinimized()
			focused = focused || mygo.App.IsActive() && window.IsFocused()
		}
		now := time.Now()
		next := report{power: state, activity: c.ProviderBackgroundActivity{Visible: visible, Focused: focused, RecentlyInteracted: now.Sub(lastInteraction) <= 45*time.Second, Scope: "provider-status", TTLMS: 45000, ObservedAt: now.UTC().Format(time.RFC3339Nano)}}
		select {
		case <-queue:
		default:
		}
		queue <- next
	}
	d.power.observeActivity = func(event n.InputEvent) {
		if event.Kind == n.InputKeyDown || event.Kind == n.InputPointerDown {
			lastInteraction = time.Now()
			reportCurrent()
		}
	}
	onPower := func(change func()) func() {
		return func() {
			mygo.RunOnMain(func() {
				if !closed {
					change()
					reportCurrent()
				}
			})
		}
	}
	listeners := []func(){
		mygo.Power.OnSuspend(onPower(func() { state.Suspended = true })),
		mygo.Power.OnResume(onPower(func() { state.Suspended = false })),
		mygo.Power.OnLockScreen(onPower(func() { state.Locked = true })),
		mygo.Power.OnUnlockScreen(onPower(func() { state.Locked = false })),
		d.window.OnFocus(reportCurrent), d.window.OnBlur(reportCurrent),
		d.window.OnShow(reportCurrent), d.window.OnHide(reportCurrent),
		d.window.OnMinimize(reportCurrent), d.window.OnRestore(reportCurrent),
	}
	listeners = append(listeners, platform.WatchHostConstraints(func(constraints platform.HostConstraints) {
		mygo.RunOnMain(func() {
			if closed {
				return
			}
			state.ThermalState = constraints.ThermalState
			state.LowPower = constraints.SpeedLimit < 100
			reportCurrent()
		})
	}))
	var timer *time.Timer
	var renew func()
	renew = func() {
		if closed {
			return
		}
		reportCurrent()
		timer = time.AfterFunc(25*time.Second, func() { mygo.RunOnMain(renew) })
	}
	renew()
	var once sync.Once
	d.power.hostStop = func() {
		once.Do(func() {
			closed = true
			d.power.observeActivity = nil
			if timer != nil {
				timer.Stop()
			}
			for _, off := range listeners {
				off()
			}
			cancel()
			<-finished
		})
	}
}
