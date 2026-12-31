package runtime

import "sync"

// effectQueue holds what a manager still has to tell others. The manager's lock
// guards it, and effects run without the lock, one at a time and in order.
type effectQueue struct {
	pending    []func()
	delivering bool
}

func (q *effectQueue) add(effect func()) { q.pending = append(q.pending, effect) }

// deliver runs the pending effects, unless another caller already does. mu is the
// manager's lock, which the caller must not hold.
func (q *effectQueue) deliver(mu *sync.Mutex) {
	mu.Lock()
	if q.delivering {
		mu.Unlock()
		return
	}
	q.delivering = true
	for len(q.pending) > 0 {
		effect := q.pending[0]
		q.pending[0] = nil
		q.pending = q.pending[1:]
		mu.Unlock()
		effect()
		mu.Lock()
	}
	q.delivering = false
	mu.Unlock()
}
