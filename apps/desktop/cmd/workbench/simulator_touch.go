package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"net"
	"strconv"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// The socket preserves gesture boundaries. Only intermediate points still
// waiting to be sent may be replaced by newer coordinates.
type simulatorTouches struct {
	mu      sync.Mutex
	pending []c.SimulatorInput
	ready   chan struct{}
}

func (q *simulatorTouches) offer(input c.SimulatorInput) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	last := len(q.pending) - 1
	if last >= 0 && q.pending[last].Value == "move" && q.pending[last].Gesture == input.Gesture {
		q.pending[last] = input
	} else {
		if len(q.pending) == 32 {
			return false
		}
		q.pending = append(q.pending, input)
	}
	select {
	case q.ready <- struct{}{}:
	default:
	}
	return true
}

func (q *simulatorTouches) next() (c.SimulatorInput, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) == 0 {
		return c.SimulatorInput{}, false
	}
	input := q.pending[0]
	copy(q.pending, q.pending[1:])
	q.pending[len(q.pending)-1] = c.SimulatorInput{}
	q.pending = q.pending[:len(q.pending)-1]
	return input, true
}

// clear discards input addressed to a preview socket that has closed.
func (q *simulatorTouches) clear() {
	q.mu.Lock()
	defer q.mu.Unlock()
	clear(q.pending)
	q.pending = q.pending[:0]
}

func (c *simulatorConnection) writeTouches(ctx context.Context, socket net.Conn) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.reopenPreview:
			_ = socket.Close()
			return
		case <-c.needKeyframe:
			_ = socket.SetWriteDeadline(time.Now().Add(time.Second))
			if _, err := socket.Write([]byte{1, 0, 0, 0, 8, 0}); err != nil {
				_ = socket.Close()
				return
			}
		case scale := <-c.rescale:
			body := strconv.FormatFloat(scale, 'f', -1, 64)
			frame := binary.LittleEndian.AppendUint32(nil, uint32(len(body)))
			frame = append(append(frame, 9), body...)
			_ = socket.SetWriteDeadline(time.Now().Add(time.Second))
			if _, err := socket.Write(frame); err != nil {
				_ = socket.Close()
				return
			}
			continue
		case <-c.touches.ready:
		}
		for {
			input, ok := c.touches.next()
			if !ok {
				break
			}
			if ctx.Err() != nil {
				return
			}
			body, err := json.Marshal(input)
			if err != nil {
				_ = socket.Close()
				return
			}
			frame := binary.LittleEndian.AppendUint32(nil, uint32(len(body)))
			frame = append(frame, 6)
			frame = append(frame, body...)
			_ = socket.SetWriteDeadline(time.Now().Add(time.Second))
			if _, err = socket.Write(frame); err != nil {
				_ = socket.Close()
				return
			}
		}
	}
}

func (d *desktop) sendSimulatorTouch(state *simulatorTabView, input c.SimulatorInput) {
	input.Gesture = state.touchGesture
	if conn := state.connection; conn != nil {
		conn.lastInput = time.Now()
	}
	if conn := state.connection; conn != nil && !conn.touches.offer(input) {
		state.disconnect()
		state.error = d.tr.SimulatorPreviewUnavailable()
		d.window.Invalidate()
	}
}
