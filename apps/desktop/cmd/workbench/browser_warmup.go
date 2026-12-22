package main

import (
	"log"
	"time"

	b "github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	"github.com/egoist/mygo"
)

const (
	browserWarmupDelay = 5 * time.Second
	// browserWarmupIdle is how long the person must leave the keyboard and
	// mouse alone before engine startup may hold the UI thread.
	browserWarmupIdle = 2 * time.Second
)

// warmBrowserEngine starts the engine ahead of the first page for people who
// have used the browser before, so opening that page does not stall the window.
func (d *desktop) warmBrowserEngine() {
	if !d.browser.available {
		return
	}
	root := d.browser.root
	go func() {
		time.Sleep(browserWarmupDelay)
		if !b.EngineUsed(root) {
			return
		}
		if warm, err := b.Preload(); err != nil {
			log.Printf("Preload browser engine: %v", err)
			return
		} else if !warm {
			return
		}
		for settled := false; !settled; {
			time.Sleep(time.Second)
			if mygo.Power.IdleTime() < browserWarmupIdle {
				continue
			}
			done := make(chan bool, 1)
			mygo.RunOnMain(func() { done <- d.requestBrowserWarmup() })
			settled = <-done
		}
	}()
}

// requestBrowserWarmup reports whether warming has finished or is no longer
// needed. The first call only prepares storage, which can take long enough for
// the person to resume typing; a later idle check then starts the engine.
func (d *desktop) requestBrowserWarmup() bool {
	if d.browser.engine != nil || d.browser.startupError != nil || d.browser.warmupFailed || d.quitRequest != nil || d.browser.guestStartupBlocked() {
		return true
	}
	if d.browser.preparing || d.browser.clearData.busy {
		return false
	}
	d.browser.warming = d.browser.profileRoot != ""
	d.prepareBrowserEngine()
	return false
}
