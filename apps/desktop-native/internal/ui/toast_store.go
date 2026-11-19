package ui

import (
	"fmt"
	"slices"
	"sync"
	"time"

	n "github.com/egoist/mygo/ui"
)

type ToastType string

const (
	ToastDefault ToastType = "default"
	ToastSuccess ToastType = "success"
	ToastError   ToastType = "error"
	ToastWarning ToastType = "warning"
	ToastInfo    ToastType = "info"
)

type ToastAction struct {
	Label   string
	OnClick func()
}
type ToastOptions struct {
	ID                               string
	Description                      string
	Duration                         *time.Duration
	Action                           *ToastAction
	TitleContent, DescriptionContent func(*n.Context)
}
type ToastRecord struct {
	ToastOptions
	ID, Title string
	Type      ToastType
	Revision  uint64
}
type toastBudget struct {
	remaining time.Duration
	since     time.Time
	infinite  bool
}
type toastClock struct {
	now   func() time.Time
	after func(time.Duration, func()) func()
}

// ToastStore owns notification lifetimes outside a window's rendering. Only the
// three displayed records consume a budget; queued/paused/detached records do not.
// Notify may run on a timer goroutine and must schedule its UI work on the main thread.
type ToastStore struct {
	mu                   sync.Mutex
	records              []ToastRecord
	budgets              map[string]*toastBudget
	sequence, generation uint64
	hosts                int
	paused, closed       bool
	cancel               func()
	notify               func()
	clock                toastClock
	presenter            *ToasterState
}

func NewToastStore(notify func()) *ToastStore {
	return newToastStore(notify, toastClock{now: time.Now, after: func(d time.Duration, f func()) func() { timer := time.AfterFunc(d, f); return func() { timer.Stop() } }})
}
func newToastStore(notify func(), clock toastClock) *ToastStore {
	return &ToastStore{budgets: map[string]*toastBudget{}, notify: notify, clock: clock}
}
func (s *ToastStore) settleLocked() {
	s.generation++
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	now := s.clock.now()
	for _, b := range s.budgets {
		if !b.since.IsZero() && !b.infinite {
			b.remaining -= now.Sub(b.since)
		}
		b.since = time.Time{}
	}
}
func (s *ToastStore) scheduleLocked() {
	if s.closed || s.hosts == 0 || s.paused {
		return
	}
	delay := time.Duration(1<<63 - 1)
	now := s.clock.now()
	for _, record := range s.records[:min(3, len(s.records))] {
		b := s.budgets[record.ID]
		b.since = now
		if !b.infinite {
			delay = min(delay, b.remaining)
		}
	}
	if delay == time.Duration(1<<63-1) {
		return
	}
	generation := s.generation
	s.cancel = s.clock.after(max(0, delay), func() {
		s.mu.Lock()
		if s.closed || generation != s.generation {
			s.mu.Unlock()
			return
		}
		s.settleLocked()
		s.records = slices.DeleteFunc(s.records, func(r ToastRecord) bool {
			b := s.budgets[r.ID]
			if !b.infinite && b.remaining <= 0 {
				delete(s.budgets, r.ID)
				return true
			}
			return false
		})
		s.scheduleLocked()
		notify := s.notify
		s.mu.Unlock()
		if notify != nil {
			notify()
		}
	})
}
func (s *ToastStore) Snapshot() []ToastRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.records)
}
func (s *ToastStore) Show(kind ToastType, title string, o ToastOptions) string {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ""
	}
	s.settleLocked()
	s.sequence++
	id := o.ID
	if id == "" {
		id = fmt.Sprintf("toast-%d", s.sequence)
	}
	record := ToastRecord{ToastOptions: o, ID: id, Title: title, Type: kind, Revision: s.sequence}
	index := slices.IndexFunc(s.records, func(r ToastRecord) bool { return r.ID == id })
	if index < 0 {
		s.records = append([]ToastRecord{record}, s.records...)
	} else {
		s.records[index] = record
	}
	duration := 4 * time.Second
	if o.Duration != nil {
		duration = *o.Duration
	}
	s.budgets[id] = &toastBudget{remaining: duration, infinite: duration <= 0}
	s.scheduleLocked()
	notify := s.notify
	s.mu.Unlock()
	if notify != nil {
		notify()
	}
	return id
}

// Dismiss with no ID removes all notifications. An update keeps the original queue position.
func (s *ToastStore) Dismiss(ids ...string) {
	s.mu.Lock()
	s.settleLocked()
	if len(ids) == 0 {
		s.records = nil
		clear(s.budgets)
	} else {
		s.records = slices.DeleteFunc(s.records, func(r ToastRecord) bool {
			if slices.Contains(ids, r.ID) {
				delete(s.budgets, r.ID)
				return true
			}
			return false
		})
	}
	s.scheduleLocked()
	notify := s.notify
	s.mu.Unlock()
	if notify != nil {
		notify()
	}
}
func (s *ToastStore) SetPaused(paused bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.paused == paused {
		return
	}
	s.settleLocked()
	s.paused = paused
	s.scheduleLocked()
}

// Attach returns an idempotent detach callback, preserving budgets across host transfers.
func (s *ToastStore) Attach() func() {
	s.mu.Lock()
	s.settleLocked()
	s.hosts++
	s.scheduleLocked()
	s.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.settleLocked()
			s.hosts = max(0, s.hosts-1)
			s.scheduleLocked()
		})
	}
}
func (s *ToastStore) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.settleLocked()
	s.notify = nil
	s.presenter = nil
}
func (s *ToastStore) present(state *ToasterState, active bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.presenter == nil || active {
		s.presenter = state
	}
	return s.presenter == state
}

// RunAction rechecks a live revision before executing, so an outgoing card or a
// stale click can never run a replaced notification's action. Dismiss even on panic.
func (s *ToastStore) RunAction(id string, revision uint64) bool {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return false
	}
	var action func()
	for _, r := range s.records {
		if r.ID == id && r.Revision == revision && r.Action != nil {
			action = r.Action.OnClick
			break
		}
	}
	s.mu.Unlock()
	if action == nil {
		return false
	}
	defer s.Dismiss(id)
	action()
	return true
}
