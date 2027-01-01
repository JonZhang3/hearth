package runtime

import (
	"cmp"
	"encoding/json"
	"slices"
	"sync"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

const (
	maxRelayLogEvents = 100000
	maxRelayLogBytes  = 16 * 1024 * 1024
)

// relayEventLog keeps a service's latest events for desktops that reconnect. A
// cursor names one incarnation, so events never outlive the process and need no
// disk: a full one must not end the Terminals and Agents running here. A desktop
// whose cursor is older than the log is told of the gap and reads state again.
type relayEventLog struct {
	mu     sync.Mutex
	events []relayLogEvent // In sequence order.
	bytes  int
	limit  int // In bytes.
}

type relayLogEvent struct {
	sequence uint64
	raw      []byte
}

func (l *relayEventLog) append(event c.RuntimeEventEnvelope) error {
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	if len(raw) > min(MaxRemoteFrameBytes, l.limit) {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, relayLogEvent{event.Sequence, raw})
	l.bytes += len(raw)
	drop := 0
	for len(l.events)-drop > maxRelayLogEvents || l.bytes > l.limit {
		l.bytes -= len(l.events[drop].raw)
		l.events[drop].raw = nil
		drop++
	}
	l.events = l.events[drop:]
	return nil
}

// read returns up to limit events that follow a cursor.
func (l *relayEventLog) read(after uint64, limit int) ([]c.RuntimeEventEnvelope, error) {
	l.mu.Lock()
	start, _ := slices.BinarySearchFunc(l.events, after+1, func(event relayLogEvent, sequence uint64) int {
		return cmp.Compare(event.sequence, sequence)
	})
	pending := slices.Clone(l.events[start:min(start+limit, len(l.events))])
	l.mu.Unlock()
	result := make([]c.RuntimeEventEnvelope, 0, len(pending))
	for _, stored := range pending {
		event, err := c.ParseRuntimeEventEnvelope(stored.raw)
		if err != nil {
			return nil, err
		}
		result = append(result, event)
	}
	return result, nil
}
