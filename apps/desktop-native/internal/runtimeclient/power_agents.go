package runtimeclient

import (
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"sync"
	"sync/atomic"
	"time"
)

// ObservePowerAgents owns one subscription and snapshot repair loop. Its single
// worker serializes count updates, so a delayed snapshot cannot revive an older
// execution after the current Runtime has stopped.
func (client *Client) ObservePowerAgents(report func(int, bool)) (refresh func(), stopObserver func()) {
	ctx, cancel := context.WithCancel(context.Background())
	events := make(chan c.RuntimeEventEnvelope, 1024)
	wake := make(chan struct{}, 1)
	var overflow atomic.Bool
	requestRefresh := func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	detach := client.Subscribe(func(e c.RuntimeEventEnvelope) {
		select {
		case events <- e:
		default:
			overflow.Store(true)
			requestRefresh()
		}
	})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		defer report(0, false)
		items := map[string]c.WorkspaceAgentSummary{}
		sequence := uint64(0)
		instance := ""
		failed := false
		reportItems := func() {
			count := 0
			for _, item := range items {
				if item.ExecutionLive != nil && *item.ExecutionLive && (item.Activity == "connecting" || item.Activity == "working") {
					count++
				}
			}
			if failed {
				count = 0
			}
			report(count, failed)
		}
		apply := func(e c.RuntimeEventEnvelope) bool {
			if e.Sequence <= sequence {
				return false
			}
			gap := sequence > 0 && e.Sequence != sequence+1
			sequence = e.Sequence
			if e.Event.AgentNavigation != nil {
				for _, change := range e.Event.AgentNavigation.Changes {
					switch change.Operation {
					case "upsert":
						if *change.Active {
							items[change.Summary.Key()] = *change.Summary
						} else {
							delete(items, change.Summary.Key())
						}
					case "remove":
						delete(items, change.Key)
					case "invalidate":
						for k, item := range items {
							if item.WorkspaceID == change.WorkspaceID {
								delete(items, k)
							}
						}
						gap = true
					}
				}
			}
			return gap
		}
		timer := time.NewTimer(0)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-client.stopped:
				report(0, true)
				return
			case <-timer.C:
			case <-wake:
			case e := <-events:
				if instance == "" || e.RuntimeInstanceID != instance {
					requestRefresh()
					continue
				}
				needsRefresh := apply(e)
				if needsRefresh || failed || overflow.Load() {
					requestRefresh()
				} else {
					reportItems()
				}
				continue
			}
			readCtx, stop := context.WithTimeout(ctx, 10*time.Second)
			var snapshot c.AgentNavigationSnapshot
			err := client.Request(readCtx, "workspaceSession.agentSnapshot", struct{}{}, &snapshot)
			stop()
			if ctx.Err() != nil {
				return
			}
			if err != nil || snapshot.RuntimeInstanceID == "" {
				clear(items)
				failed = true
				reportItems()
				timer.Reset(30 * time.Second)
				continue
			}
			// Snapshot data is not trusted until every summary passed its ownership schema.
			valid := true
			for _, item := range snapshot.Items {
				if item.Validate() != nil {
					valid = false
					break
				}
			}
			if !valid {
				clear(items)
				failed = true
				reportItems()
				timer.Reset(30 * time.Second)
				continue
			}
			instance = snapshot.RuntimeInstanceID
			sequence = snapshot.Sequence
			failed = false
			clear(items)
			for _, item := range snapshot.Items {
				items[item.Key()] = item
			}
			dirty := overflow.Swap(false)
			for draining := true; draining; {
				select {
				case e := <-events:
					if e.RuntimeInstanceID == instance {
						dirty = apply(e) || dirty
					} else {
						dirty = true
					}
				default:
					draining = false
				}
			}
			if dirty {
				requestRefresh()
			} else {
				reportItems()
			}
		}
	}()
	var once sync.Once
	return requestRefresh, func() { once.Do(func() { detach(); cancel(); <-finished }) }
}
