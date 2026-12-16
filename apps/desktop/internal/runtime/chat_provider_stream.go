package runtime

import (
	"encoding/json"
	"slices"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
)

const (
	providerContentFlushInterval = 80 * time.Millisecond
	providerContentBatchSize     = 2048
	// Each update of a running tool repeats all of its output so far.
	providerToolFlushInterval = 200 * time.Millisecond
)

// providerStream batches what a turn repeats many times a second: fragments of
// one reply, and the latest state of a running tool. The first event of each
// is projected at once and takes its place in the timeline, so batches of
// different items may wait side by side. Any other event projects them first.
type providerStream struct {
	mu      sync.Mutex
	seen    map[string]bool
	pending []*providerUpdate
	timer   *time.Timer
	err     error // A failure while nothing was waiting for it, for the next event to report.
	closed  bool
}

type providerUpdate struct {
	key     string
	session string
	message codex.Message
	text    map[string]any // A text fragment's fields; its delta is in body.
	body    []byte
	due     time.Time
}

// providerStreamKey identifies the batch an event can join, if any.
func providerStreamKey(method string, fields map[string]any) (string, time.Duration) {
	switch method {
	case "item/agentMessage/delta", "item/reasoning/textDelta":
		if id := chatProviderString(fields, "itemId"); id != "" {
			return method + ":" + id, providerContentFlushInterval
		}
	case "item/started", "pi.nestedTool":
		item := chatProviderObject(fields, "item")
		if id := chatProviderString(item, "id"); id != "" {
			return method + ":" + chatProviderString(fields, "itemId") + ":" + id + ":" + chatProviderString(item, "status"), providerToolFlushInterval
		}
	}
	return "", 0
}

func (p *chatProviderTurn) emit(method string, fields map[string]any, request string) error {
	if fields == nil {
		fields = map[string]any{}
	}
	fields["threadId"], fields["turnId"] = p.nativeID, p.execution.logicalTurn
	key, interval := "", time.Duration(0)
	if request == "" {
		key, interval = providerStreamKey(method, fields)
	}
	s := &p.stream
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	next := &providerUpdate{key: key, session: p.boundSessionID, message: codex.Message{Method: method}, due: time.Now().Add(interval)}
	if request != "" {
		next.message.ID = json.RawMessage(request)
	}
	delta, isText := fields["delta"].(string)
	if isText && key != "" {
		next.text, next.body = fields, []byte(delta)
	} else {
		// Encode now: the caller may go on to change what the fields refer to.
		raw, err := json.Marshal(fields)
		if err != nil {
			return err
		}
		next.message.Params = raw
	}
	if key == "" || s.closed || !s.seen[key] {
		if s.seen == nil {
			s.seen = map[string]bool{}
		}
		s.seen[key] = true
		if err := p.flushStreamLocked(time.Time{}); err != nil {
			return err
		}
		return p.project(next)
	}
	index := slices.IndexFunc(s.pending, func(u *providerUpdate) bool { return u.key == key })
	if index < 0 {
		s.pending = append(s.pending, next)
		p.armStreamLocked()
		return nil
	}
	waiting := s.pending[index]
	if !isText {
		waiting.message = next.message
		return nil
	}
	waiting.body = append(waiting.body, delta...)
	if len(waiting.body) < providerContentBatchSize {
		return nil
	}
	s.pending = slices.Delete(s.pending, index, index+1)
	return p.project(waiting)
}

func (p *chatProviderTurn) project(u *providerUpdate) error {
	if u.text != nil {
		u.text["delta"] = string(u.body)
		raw, err := json.Marshal(u.text)
		if err != nil {
			return err
		}
		u.message.Params = raw
	}
	return p.service.projectProviderTurn(p.execution, p.config.Kind, p.nativeID, u.session, u.message)
}

// flushStreamLocked projects the batches due by the given time, or all of them.
func (p *chatProviderTurn) flushStreamLocked(by time.Time) error {
	s := &p.stream
	for i := 0; i < len(s.pending); {
		if u := s.pending[i]; by.IsZero() || !u.due.After(by) {
			s.pending = slices.Delete(s.pending, i, i+1)
			if err := p.project(u); err != nil {
				return err
			}
			continue
		}
		i++
	}
	return nil
}

func (p *chatProviderTurn) armStreamLocked() {
	s := &p.stream
	if len(s.pending) == 0 || s.closed || s.err != nil {
		return
	}
	wait := time.Until(slices.MinFunc(s.pending, func(a, b *providerUpdate) int { return a.due.Compare(b.due) }).due)
	if s.timer != nil {
		s.timer.Reset(wait)
		return
	}
	s.timer = time.AfterFunc(wait, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.err == nil {
			s.err = p.flushStreamLocked(time.Now())
		}
		p.armStreamLocked()
	})
}

// closeStream projects what is left once the Provider stops reporting, so a
// turn that ends early keeps everything the Provider sent.
func (p *chatProviderTurn) closeStream() error {
	s := &p.stream
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.timer != nil {
		s.timer.Stop()
	}
	if s.err != nil {
		return s.err
	}
	return p.flushStreamLocked(time.Time{})
}
