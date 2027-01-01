package mcphost

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"sync"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

const maxBrowserFrame = 2 << 20

type browserFrame struct {
	ID      uint64
	Request *c.BrowserAgentRequest
	Result  *c.BrowserAgentResult
}

// BrowserClient carries cancellable browser calls separately from the credential vault.
type BrowserClient struct {
	conn    net.Conn
	mu      sync.Mutex
	write   sync.Mutex
	next    uint64
	pending map[uint64]chan c.BrowserAgentResult
	done    chan struct{}
}

func NewBrowserClient(conn net.Conn) *BrowserClient {
	client := &BrowserClient{conn: conn, pending: make(map[uint64]chan c.BrowserAgentResult), done: make(chan struct{})}
	go client.read()
	return client
}

// Done closes when the browser host is gone.
func (b *BrowserClient) Done() <-chan struct{} { return b.done }

func readBrowserFrames(in io.Reader, fn func(browserFrame)) {
	scan := bufio.NewScanner(in)
	scan.Buffer(make([]byte, 4096), maxBrowserFrame)
	for scan.Scan() {
		var frame browserFrame
		if json.Unmarshal(scan.Bytes(), &frame) != nil || frame.ID == 0 {
			return
		}
		fn(frame)
	}
}

func (b *BrowserClient) read() {
	defer close(b.done)
	readBrowserFrames(b.conn, func(frame browserFrame) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if ch := b.pending[frame.ID]; ch != nil && frame.Result != nil {
			delete(b.pending, frame.ID)
			ch <- *frame.Result
		}
	})
}

func (b *BrowserClient) send(frame browserFrame) error {
	b.write.Lock()
	defer b.write.Unlock()
	return json.NewEncoder(b.conn).Encode(frame)
}

func (b *BrowserClient) Call(ctx context.Context, req c.BrowserAgentRequest) c.BrowserAgentResult {
	if err := ctx.Err(); err != nil {
		return c.BrowserAgentResult{Error: err.Error()}
	}
	b.mu.Lock()
	b.next++
	id := b.next
	reply := make(chan c.BrowserAgentResult, 1)
	b.pending[id] = reply
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.pending, id)
		b.mu.Unlock()
	}()
	if err := b.send(browserFrame{ID: id, Request: &req}); err != nil {
		return c.BrowserAgentResult{Error: "Browser host unavailable"}
	}
	select {
	case result := <-reply:
		return result
	case <-b.done:
		return c.BrowserAgentResult{Error: "Browser host disconnected"}
	case <-ctx.Done():
		_ = b.send(browserFrame{ID: id})
		return c.BrowserAgentResult{Error: ctx.Err().Error()}
	}
}

func (b *BrowserClient) Close() { _ = b.conn.Close() }

// ServeBrowser runs the calls that arrive on conn until it closes.
func ServeBrowser(conn net.Conn, host c.BrowserAgentHost) {
	defer func() { _ = conn.Close() }()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	var mu, writer sync.Mutex
	pending := make(map[uint64]context.CancelFunc)
	reply := func(id uint64, result c.BrowserAgentResult) {
		writer.Lock()
		defer writer.Unlock()
		if err := json.NewEncoder(conn).Encode(browserFrame{ID: id, Result: &result}); err != nil {
			stop()
		}
	}
	readBrowserFrames(conn, func(frame browserFrame) {
		mu.Lock()
		defer mu.Unlock()
		if frame.Request == nil {
			if cancel := pending[frame.ID]; cancel != nil {
				cancel()
			}
			return
		}
		if pending[frame.ID] != nil {
			return
		}
		if len(pending) >= 32 {
			reply(frame.ID, c.BrowserAgentResult{Error: "Browser host is busy"})
			return
		}
		callCtx, cancel := context.WithCancel(ctx)
		pending[frame.ID] = cancel
		go func() {
			defer cancel()
			result := host(callCtx, *frame.Request)
			mu.Lock()
			delete(pending, frame.ID)
			mu.Unlock()
			reply(frame.ID, result)
		}()
	})
}
