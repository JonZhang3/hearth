package runtime

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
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

type chatTurnStageKey struct{}

// withChatTurnStage has the steps reported on ctx show on the Turn, each once.
// A step that is done reports the empty stage.
func (service *ChatService) withChatTurnStage(ctx context.Context, thread, turn string) context.Context {
	var mu sync.Mutex
	shown := ""
	return context.WithValue(ctx, chatTurnStageKey{}, func(stage string) {
		mu.Lock()
		defer mu.Unlock()
		if stage != shown && service.setChatTurnStage(thread, turn, stage) {
			shown = stage
		}
	})
}

// reportChatTurnStage tells the Turn on ctx, if any, which ChatTurnStage* step
// it waits on.
func reportChatTurnStage(ctx context.Context, stage string) {
	if report, _ := ctx.Value(chatTurnStageKey{}).(func(string)); report != nil {
		report(stage)
	}
}

var errChatTurnStageUnchanged = errors.New("chat Turn stage unchanged")

// setChatTurnStage shows a running Turn's step until its Provider starts it,
// and reports whether the Turn shows it.
func (service *ChatService) setChatTurnStage(id, turn, stage string) bool {
	var delta c.ChatUpdatedEvent
	shows := false
	err := service.storage.mutateChatWithDelta(id, func(thread *c.ChatThread, write *chatWrite) error {
		latest := thread.LatestTurn
		if latest != nil && latest.TurnID == turn && latest.Stage == stage {
			shows = true
		}
		if shows || latest == nil || latest.TurnID != turn || latest.State != "running" || latest.StartedAt != nil {
			return errChatTurnStageUnchanged
		}
		latest.Stage = stage
		// Only the Thread changes: publish it without rereading the transcript.
		write.streaming = true
		return nil
	}, &delta)
	switch {
	case err != nil:
		return shows
	case delta.BaseSequence != nil:
		_, _ = service.events.Publish(c.RuntimeEvent{Type: delta.Type, ChatUpdated: &delta})
	default:
		_, _ = service.publish(id)
	}
	return true
}

// chatProcessStage is the step a Provider process takes to start: it loads
// a resumed Chat's session as it starts.
func chatProcessStage(resumed bool) string {
	if resumed {
		return c.ChatTurnStageResuming
	}
	return c.ChatTurnStageLaunching
}
