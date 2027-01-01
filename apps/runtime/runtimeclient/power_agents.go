package runtimeclient

import (
	"cmp"
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// ObservePowerAgents reports how many Chats are at work, for sleep prevention.
func (client *Client) ObservePowerAgents(report func(int, bool)) (refresh func(), stopObserver func()) {
	return client.ObserveLiveChats(func(chats []c.ChatSummary, failed bool) { report(WorkingChats(chats), failed) })
}

// WorkingChats counts the Chats that work, not those that wait for the user.
func WorkingChats(chats []c.ChatSummary) int {
	count := 0
	for _, chat := range chats {
		if chat.Activity == "connecting" || chat.Activity == "working" {
			count++
		}
	}
	return count
}

// ObserveLiveChats reports the Chats whose agent runs, in a stable order. It
// owns one subscription and snapshot repair loop. Its single worker serializes
// updates, so a delayed snapshot cannot revive an older execution after the
// current Runtime has stopped.
func (client *Client) ObserveLiveChats(report func([]c.ChatSummary, bool)) (refresh func(), stopObserver func()) {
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
		defer report(nil, false)
		items := map[string]c.ChatSummary{}
		sequence := uint64(0)
		instance := ""
		failed := false
		reportItems := func() {
			var live []c.ChatSummary
			for _, item := range items {
				if !failed && item.ExecutionLive != nil && *item.ExecutionLive {
					live = append(live, item)
				}
			}
			slices.SortFunc(live, func(a, b c.ChatSummary) int {
				return cmp.Or(cmp.Compare(a.CreatedAt, b.CreatedAt), cmp.Compare(a.Key(), b.Key()))
			})
			report(live, failed)
		}
		apply := func(e c.RuntimeEventEnvelope) bool {
			if e.Sequence <= sequence {
				return false
			}
			gap := sequence > 0 && e.Sequence != sequence+1
			sequence = e.Sequence
			if e.Event.ChatNavigation != nil {
				for _, change := range e.Event.ChatNavigation.Changes {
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
							if item.WorktreeID == change.WorktreeID {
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
				report(nil, true)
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
			var snapshot c.ChatNavigationSnapshot
			err := client.Request(readCtx, "chatNavigation.getSnapshot", struct{}{}, &snapshot)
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
