package runtime

import "sync"

// KeyedOperationQueue preserves admission order per owner. Failed operations
// release the next waiter; unrelated Projects never share a serial queue.
// The operation itself owns cancellation, matching the original promise queue.
type KeyedOperationQueue struct {
	mu    sync.Mutex
	tails map[string]chan struct{}
}

func (q *KeyedOperationQueue) Run(key string, operation func() (any, error)) (any, error) {
	return q.enqueue(key, operation)()
}

// enqueue reserves admission synchronously; its returned runner is single-use.
// Async owners must reserve before launching a goroutine to preserve ordering.
func (q *KeyedOperationQueue) enqueue(key string, operation func() (any, error)) func() (any, error) {
	q.mu.Lock()
	if q.tails == nil {
		q.tails = map[string]chan struct{}{}
	}
	previous := q.tails[key]
	done := make(chan struct{})
	q.tails[key] = done
	q.mu.Unlock()
	return func() (any, error) {
		defer func() {
			q.mu.Lock()
			if q.tails[key] == done {
				delete(q.tails, key)
			}
			close(done)
			q.mu.Unlock()
		}()
		if previous != nil {
			<-previous
		}
		return operation()
	}
}
