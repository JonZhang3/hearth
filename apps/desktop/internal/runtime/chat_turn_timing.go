package runtime

import (
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"
)

// chatTurnTimingEnabled turns on a per-step breakdown of how long a Chat turn
// takes to reach its Provider. Set HEARTH_CHAT_TIMING=1 to log it.
var chatTurnTimingEnabled = os.Getenv("HEARTH_CHAT_TIMING") == "1"

// chatTurnTiming records the steps between a send and the Provider accepting
// the turn. The zero value and a nil pointer are both inert.
type chatTurnTiming struct {
	mu     sync.Mutex
	thread string
	begin  time.Time
	last   time.Time
	steps  []string
	done   bool
}

func newChatTurnTiming(thread string) *chatTurnTiming {
	if !chatTurnTimingEnabled {
		return nil
	}
	now := time.Now()
	return &chatTurnTiming{thread: thread, begin: now, last: now}
}

// mark closes the current step under name.
func (t *chatTurnTiming) mark(name string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		return
	}
	now := time.Now()
	t.steps = append(t.steps, fmt.Sprintf("%s=%dms", name, now.Sub(t.last).Milliseconds()))
	t.last = now
}

// started closes the last step and logs the breakdown once.
func (t *chatTurnTiming) started(name string) {
	if t == nil {
		return
	}
	t.mark(name)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		return
	}
	t.done = true
	log.Printf("Chat %s turn started in %dms: %s", t.thread, time.Since(t.begin).Milliseconds(), strings.Join(t.steps, " "))
}
