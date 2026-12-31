package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"slices"
	"sync"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// RuntimeEventBus preserves one Runtime's event order, including publications
// triggered recursively by a listener. Consumers receive independent queues so a
// slow relay or UI cannot hold up a Runtime mutation.
type RuntimeEventBus struct {
	mu          sync.Mutex
	instance    string
	sequence    uint64
	pending     []c.RuntimeEventEnvelope
	publishing  bool
	subscribers []*RuntimeEventSubscription
	listeners   []*runtimeEventListener
}

type runtimeEventListener struct {
	active  bool
	receive func(c.RuntimeEventEnvelope)
}

func NewRuntimeEventBus(instance string) (*RuntimeEventBus, error) {
	if instance == "" {
		return nil, errors.New("Runtime instance identity is required")
	}
	return &RuntimeEventBus{instance: instance}, nil
}

func (b *RuntimeEventBus) Watermark() c.RuntimeEventWatermark {
	b.mu.Lock()
	defer b.mu.Unlock()
	return c.RuntimeEventWatermark{RuntimeInstanceID: b.instance, Sequence: b.sequence}
}

// Publish validates before allocating a sequence, as the original event bus does.
func (b *RuntimeEventBus) Publish(event c.RuntimeEvent) (c.RuntimeEventEnvelope, error) {
	envelope, drain, err := b.queue(event)
	if err != nil {
		return c.RuntimeEventEnvelope{}, err
	}
	if drain != nil {
		drain()
	}
	return envelope, nil
}

// queue reserves event order without calling listeners. The elected caller must
// drain after releasing its domain lock; other publishers join the same queue.
// A refused event is logged here, because most publishers cannot act on it and
// it would otherwise vanish without a trace.
func (b *RuntimeEventBus) queue(event c.RuntimeEvent) (c.RuntimeEventEnvelope, func(), error) {
	origin, kind := event.Origin, event.Type
	raw, err := json.Marshal(event)
	if err == nil {
		event, err = c.ParseRuntimeEvent(raw)
	}
	if err != nil {
		log.Printf("Runtime event %s was refused: %v", kind, err)
		return c.RuntimeEventEnvelope{}, nil, err
	}
	event.Origin = origin
	b.mu.Lock()
	b.sequence++
	envelope := c.RuntimeEventEnvelope{Kind: "event", RuntimeInstanceID: b.instance, Sequence: b.sequence, Event: event}
	b.pending = append(b.pending, envelope)
	if b.publishing {
		b.mu.Unlock()
		return envelope, nil, nil
	}
	b.publishing = true
	b.mu.Unlock()
	return envelope, b.drain, nil
}

func (b *RuntimeEventBus) drain() {
	defer func() {
		if failure := recover(); failure != nil {
			b.mu.Lock()
			b.publishing = false
			b.mu.Unlock()
			panic(failure)
		}
	}()
	for {
		b.mu.Lock()
		if len(b.pending) == 0 {
			// Transfer publication ownership while holding the queue lock. Otherwise a
			// concurrent publisher can enqueue between the empty check and release.
			b.publishing = false
			b.listeners = slices.DeleteFunc(b.listeners, func(l *runtimeEventListener) bool { return !l.active })
			b.mu.Unlock()
			return
		}
		next := b.pending[0]
		b.pending[0] = c.RuntimeEventEnvelope{}
		b.pending = b.pending[1:]
		for _, subscriber := range b.subscribers {
			subscriber.push(next)
		}
		// Iterate the live listener list: a listener added during delivery receives
		// this event too, matching JavaScript Set iteration. Removed listeners skip it.
		index := 0
		for index < len(b.listeners) {
			listener := b.listeners[index]
			index++
			if !listener.active {
				continue
			}
			b.mu.Unlock()
			listener.receive(next)
			b.mu.Lock()
		}
		b.mu.Unlock()
	}
}

func (b *RuntimeEventBus) On(receive func(c.RuntimeEventEnvelope)) func() {
	if receive == nil {
		panic("Runtime listener is required")
	}
	listener := &runtimeEventListener{active: true, receive: receive}
	b.mu.Lock()
	b.listeners = append(b.listeners, listener)
	b.mu.Unlock()
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		listener.active = false
		if !b.publishing {
			b.listeners = slices.DeleteFunc(b.listeners, func(l *runtimeEventListener) bool { return !l.active })
		}
	}
}

func (b *RuntimeEventBus) Subscribe() *RuntimeEventSubscription {
	s := &RuntimeEventSubscription{wake: make(chan struct{}, 1)}
	b.mu.Lock()
	b.subscribers = append(b.subscribers, s)
	b.mu.Unlock()
	return s
}

// Close wakes pending consumers but retains queued events for draining, exactly
// as the original AsyncQueue. Closing does not reset the instance watermark.
func (b *RuntimeEventBus) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pending = nil
	for _, s := range b.subscribers {
		s.close()
	}
	b.subscribers = nil
	for _, l := range b.listeners {
		l.active = false
	}
	// Keep tombstones during publication so reentrant close/add preserves iteration.
	if !b.publishing {
		b.listeners = nil
	}
}

type RuntimeEventSubscription struct {
	mu     sync.Mutex
	values []c.RuntimeEventEnvelope
	closed bool
	wake   chan struct{}
}

func (s *RuntimeEventSubscription) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}
func (s *RuntimeEventSubscription) push(event c.RuntimeEventEnvelope) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.values = append(s.values, event)
		s.signal()
	}
}
func (s *RuntimeEventSubscription) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.signal()
}

// Next returns buffered events before EOF. Cancellation only abandons this wait;
// it does not consume an event or close another consumer's subscription.
func (s *RuntimeEventSubscription) Next(ctx context.Context) (c.RuntimeEventEnvelope, error) {
	for {
		if err := ctx.Err(); err != nil {
			return c.RuntimeEventEnvelope{}, err
		}
		s.mu.Lock()
		if len(s.values) > 0 {
			value := s.values[0]
			s.values[0] = c.RuntimeEventEnvelope{}
			s.values = s.values[1:]
			if len(s.values) > 0 || s.closed {
				s.signal()
			}
			s.mu.Unlock()
			return value, nil
		}
		if s.closed {
			s.signal()
			s.mu.Unlock()
			return c.RuntimeEventEnvelope{}, io.EOF
		}
		s.mu.Unlock()
		select {
		case <-s.wake:
		case <-ctx.Done():
			return c.RuntimeEventEnvelope{}, ctx.Err()
		}
	}
}

// unsubscribe detaches a transport pump while preserving already queued events.
func (b *RuntimeEventBus) unsubscribe(subscription *RuntimeEventSubscription) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.subscribers = slices.DeleteFunc(b.subscribers, func(s *RuntimeEventSubscription) bool { return s == subscription })
	subscription.close()
}
