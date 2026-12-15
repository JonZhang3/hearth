package runtime

import (
	"encoding/json"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
)

const (
	codexContentFlushInterval = 80 * time.Millisecond
	codexContentBatchSize     = 2048
	// Each update of a command's output stores and publishes all of it so far,
	// so a command that prints constantly updates less often, in larger parts.
	codexOutputFlushInterval = 200 * time.Millisecond
	codexOutputBatchSize     = 64 << 10
)

type codexContentKey struct {
	method, thread, turn, item string
	contentIndex, summaryIndex int
}

func (key codexContentKey) batch() (time.Duration, int) {
	if key.method == "item/commandExecution/outputDelta" {
		return codexOutputFlushInterval, codexOutputBatchSize
	}
	return codexContentFlushInterval, codexContentBatchSize
}

type codexContentDelta struct {
	ThreadID     string `json:"threadId"`
	TurnID       string `json:"turnId"`
	ItemID       string `json:"itemId"`
	ContentIndex int    `json:"contentIndex"`
	SummaryIndex int    `json:"summaryIndex"`
	Delta        string `json:"delta"`
}

func codexTextDelta(event codex.Message) (delta codexContentDelta, ok bool) {
	if len(event.ID) != 0 {
		return delta, false
	}
	switch event.Method {
	case "item/agentMessage/delta", "item/reasoning/textDelta", "item/reasoning/summaryTextDelta", "item/plan/delta",
		"item/commandExecution/outputDelta":
		err := json.Unmarshal(event.Params, &delta)
		return delta, err == nil && delta.ItemID != "" && delta.Delta != ""
	default:
		return delta, false
	}
}

// projectCodexStream projects the first fragment of each text stream and
// command output promptly.
// Only adjacent fragments can join a batch, so text reaches storage before a
// later approval, item snapshot, or terminal event takes effect.
func projectCodexStream(events <-chan codex.Message, project func(codex.Message) error) error {
	seen := make(map[codexContentKey]bool)
	var key codexContentKey
	var delta codexContentDelta
	var text []byte
	timer := time.NewTimer(codexContentFlushInterval)
	timer.Stop()
	defer timer.Stop()
	var due <-chan time.Time
	flush := func() error {
		if len(text) == 0 {
			return nil
		}
		timer.Stop()
		due = nil
		delta.Delta = string(text)
		params, err := json.Marshal(delta)
		text = text[:0]
		if err != nil {
			return err
		}
		return project(codex.Message{Method: key.method, Params: params})
	}

	for {
		select {
		case <-due:
			if err := flush(); err != nil {
				return err
			}
		case event, ok := <-events:
			if !ok {
				return flush()
			}
			part, isDelta := codexTextDelta(event)
			if !isDelta {
				if err := flush(); err != nil {
					return err
				}
				if err := project(event); err != nil {
					return err
				}
				continue
			}

			next := codexContentKey{
				method: event.Method, thread: part.ThreadID, turn: part.TurnID, item: part.ItemID,
				contentIndex: part.ContentIndex, summaryIndex: part.SummaryIndex,
			}
			if key != next {
				if err := flush(); err != nil {
					return err
				}
			}
			if !seen[next] {
				seen[next] = true
				if err := project(event); err != nil {
					return err
				}
				continue
			}
			interval, size := next.batch()
			if len(text) == 0 {
				key, delta = next, part
				timer.Reset(interval)
				due = timer.C
			}
			text = append(text, part.Delta...)
			if len(text) >= size {
				if err := flush(); err != nil {
					return err
				}
			}
		}
	}
}
