package codex

import (
	"errors"
	"sync"
)

const (
	eventQueueMaxBytes  = 32 * 1024 * 1024
	eventQueueMaxEvents = 8192
)

var (
	errEventQueueOverflow = errors.New("Codex event backlog exceeded its limit")
	errEventQueueClosed   = errors.New("Codex event queue closed")
)

func eventMessageBytes(message Message) int {
	// Include the envelope and queue storage, even for tiny notifications.
	size := 128 + len(message.ID) + len(message.Method) + len(message.Params) + len(message.Result)
	if message.Error != nil {
		size += len(message.Error.Message) + len(message.Error.Data)
	}
	return size
}

// eventQueue lets the RPC reader and shared Host keep routing while a Chat is
// writing its transcript. A producer never waits for the event consumer.
type eventQueue struct {
	mu      sync.Mutex
	pending []Message
	head    int
	bytes   int
	closed  bool
	wake    chan struct{}
	abort   chan struct{}
	events  chan Message
}

func newEventQueue() *eventQueue {
	q := &eventQueue{wake: make(chan struct{}, 1), abort: make(chan struct{}), events: make(chan Message)}
	go q.deliver()
	return q
}

func (q *eventQueue) push(message Message) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return errEventQueueClosed
	}
	size := eventMessageBytes(message)
	if q.bytes+size > eventQueueMaxBytes || len(q.pending)-q.head >= eventQueueMaxEvents {
		return errEventQueueOverflow
	}
	if q.head == len(q.pending) {
		q.pending = q.pending[:0]
		q.head = 0
	} else if len(q.pending) == cap(q.pending) && q.head >= len(q.pending)/2 {
		remaining := copy(q.pending, q.pending[q.head:])
		clear(q.pending[remaining:])
		q.pending = q.pending[:remaining]
		q.head = 0
	}
	q.pending = append(q.pending, message)
	q.bytes += size
	q.signal()
	return nil
}

// finish drains accepted messages on EOF, including a final turn completion.
func (q *eventQueue) finish() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.signal()
}

// discard releases unread messages when their owner explicitly leaves.
func (q *eventQueue) discard() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.pending = nil
	q.head, q.bytes = 0, 0
	select {
	case <-q.abort:
	default:
		close(q.abort)
	}
}

func (q *eventQueue) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *eventQueue) deliver() {
	defer close(q.events)
	for {
		q.mu.Lock()
		if q.head == len(q.pending) {
			closed := q.closed
			if cap(q.pending) > 1024 {
				q.pending = nil
				q.head = 0
			}
			q.mu.Unlock()
			if closed {
				return
			}
			select {
			case <-q.wake:
			case <-q.abort:
				return
			}
			continue
		}
		message := q.pending[q.head]
		q.bytes -= eventMessageBytes(message)
		q.pending[q.head] = Message{}
		q.head++
		q.mu.Unlock()
		select {
		case q.events <- message:
		case <-q.abort:
			return
		}
	}
}
