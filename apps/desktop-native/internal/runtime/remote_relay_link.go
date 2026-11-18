package runtime

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"io"
	"sync"
	"time"
)

// RemoteRelayLink owns framing, handshake and liveness for one SSH incarnation.
// The RPC owner must validate post-handshake messages and reject outstanding
// operations as outcome-unknown from onClose; this link never retries a request.
type RemoteRelayLink struct {
	mu                sync.Mutex
	channel           io.ReadWriteCloser
	receive           func(json.RawMessage) error
	onClose           func(error)
	hello             *c.RemoteRelayHello
	ready             chan struct{}
	done              chan struct{}
	failure           error
	closed            bool
	handshake         *time.Timer
	health            map[string]chan error
	heartbeat         string
	heartbeatDeadline time.Time
	writes            [][]byte
	queuedBytes       int
	wake              chan struct{}
}

func relayLinkError(code, message string) error {
	return &c.RuntimeError{Code: code, Message: message, Retryable: true}
}
func NewRemoteRelayLink(channel io.ReadWriteCloser, handshakeTimeout time.Duration, receive func(json.RawMessage) error, onClose func(error)) *RemoteRelayLink {
	if channel == nil || receive == nil || onClose == nil {
		panic("relay link requires channel and RPC ownership callbacks")
	}
	if handshakeTimeout <= 0 {
		handshakeTimeout = 10 * time.Second
	}
	link := &RemoteRelayLink{channel: channel, receive: receive, onClose: onClose, ready: make(chan struct{}), done: make(chan struct{}), health: map[string]chan error{}, wake: make(chan struct{}, 1)}
	link.mu.Lock()
	link.handshake = time.AfterFunc(handshakeTimeout, func() {
		link.fail(relayLinkError("REMOTE_HANDSHAKE_TIMEOUT", "The SSH relay did not answer its handshake."))
	})
	link.mu.Unlock()
	go link.readLoop()
	go link.writeLoop()
	return link
}
func (l *RemoteRelayLink) Ready(ctx context.Context) (*c.RemoteRelayHello, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-l.ready:
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.hello == nil {
		return nil, l.failure
	}
	copy := *l.hello
	copy.Capabilities = append([]string{}, copy.Capabilities...)
	return &copy, nil
}
func (l *RemoteRelayLink) IsClosed() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.closed }
func (l *RemoteRelayLink) Close() {
	l.fail(relayLinkError("SSH_CONNECTION_LOST", "The SSH relay channel was detached."))
}
func (l *RemoteRelayLink) Send(value any) error {
	frame, err := EncodeRemoteFrame(value)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return relayLinkError("SSH_CONNECTION_LOST", "The SSH relay is disconnected.")
	}
	if l.queuedBytes+len(frame) > 16*1024*1024 {
		return relayLinkError("REMOTE_BUSY", "The SSH relay write queue is full.")
	}
	l.writes = append(l.writes, frame)
	l.queuedBytes += len(frame)
	select {
	case l.wake <- struct{}{}:
	default:
	}
	return nil
}
func (l *RemoteRelayLink) CheckHealth(ctx context.Context, timeout time.Duration) error {
	if _, err := l.Ready(ctx); err != nil {
		return err
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	id := uuid.NewString()
	result := make(chan error, 1)
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return relayLinkError("SSH_CONNECTION_LOST", "The SSH relay is disconnected.")
	}
	l.health[id] = result
	l.mu.Unlock()
	defer func() { l.mu.Lock(); delete(l.health, id); l.mu.Unlock() }()
	if err := l.Send(c.RemoteRelayControl{Kind: "relay.ping", ID: id}); err != nil {
		return err
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return relayLinkError("REMOTE_SERVICE_UNRESPONSIVE", "The remote service is not responding. Existing sessions have been preserved.")
	}
}
func (l *RemoteRelayLink) fail(err error) {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return
	}
	l.closed = true
	l.failure = err
	l.handshake.Stop()
	if l.hello == nil {
		close(l.ready)
	}
	close(l.done)
	for _, result := range l.health {
		result <- err
	}
	clear(l.health)
	l.writes = nil
	l.queuedBytes = 0
	l.mu.Unlock()
	_ = l.channel.Close()
	l.onClose(err)
}
func (l *RemoteRelayLink) readLoop() {
	decoder := NewRemoteFrameDecoder(l.accept)
	buffer := make([]byte, 32*1024)
	for {
		n, err := l.channel.Read(buffer)
		if n > 0 {
			if decodeErr := decoder.Feed(buffer[:n]); decodeErr != nil {
				l.fail(decodeErr)
				return
			}
		}
		if err != nil {
			if err == io.EOF {
				if endErr := decoder.End(); endErr != nil {
					l.fail(endErr)
				} else {
					l.fail(relayLinkError("SSH_CONNECTION_LOST", "The SSH relay channel ended."))
				}
			} else {
				l.fail(err)
			}
			return
		}
	}
}
func (l *RemoteRelayLink) accept(raw json.RawMessage) error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	hasHello := l.hello != nil
	l.mu.Unlock()
	control, controlErr := c.ParseRemoteRelayControl(raw)
	if !hasHello {
		if controlErr == nil && control.Kind == "relay.unavailable" {
			code := "REMOTE_SERVICE_UNRESPONSIVE"
			if control.Reason == "absent" {
				code = "REMOTE_SERVICE_ABSENT"
			}
			return relayLinkError(code, "The remote service is unavailable.")
		}
		hello, err := c.ParseRemoteRelayHello(raw)
		if err != nil {
			return err
		}
		l.mu.Lock()
		if l.closed {
			l.mu.Unlock()
			return nil
		}
		l.hello = hello
		l.handshake.Stop()
		close(l.ready)
		l.mu.Unlock()
		go l.heartbeats()
		return nil
	}
	if controlErr == nil && control.Kind == "relay.pong" {
		l.mu.Lock()
		if l.heartbeat == control.ID {
			l.heartbeat = ""
		}
		if result := l.health[control.ID]; result != nil {
			delete(l.health, control.ID)
			result <- nil
		}
		l.mu.Unlock()
		return nil
	}
	return l.receive(raw)
}
func (l *RemoteRelayLink) heartbeats() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-l.done:
			return
		case now := <-ticker.C:
			l.mu.Lock()
			if l.closed {
				l.mu.Unlock()
				return
			}
			if l.heartbeat != "" {
				expired := !now.Before(l.heartbeatDeadline)
				l.mu.Unlock()
				if expired {
					l.fail(relayLinkError("SSH_CONNECTION_LOST", "The SSH relay stopped answering heartbeats."))
					return
				}
				continue
			}
			id := uuid.NewString()
			l.heartbeat = id
			l.heartbeatDeadline = now.Add(20 * time.Second)
			l.mu.Unlock()
			if err := l.Send(c.RemoteRelayControl{Kind: "relay.ping", ID: id}); err != nil {
				l.fail(err)
				return
			}
		}
	}
}
func (l *RemoteRelayLink) writeLoop() {
	for {
		select {
		case <-l.done:
			return
		case <-l.wake:
		}
		for {
			l.mu.Lock()
			if l.closed {
				l.mu.Unlock()
				return
			}
			if len(l.writes) == 0 {
				l.mu.Unlock()
				break
			}
			frame := l.writes[0]
			l.writes[0] = nil
			l.writes = l.writes[1:]
			l.mu.Unlock()
			size := len(frame)
			for len(frame) > 0 {
				n, err := l.channel.Write(frame)
				if err != nil {
					l.fail(err)
					return
				}
				if n <= 0 {
					l.fail(io.ErrShortWrite)
					return
				}
				frame = frame[n:]
			}
			l.mu.Lock()
			if !l.closed {
				l.queuedBytes -= size
			}
			l.mu.Unlock()
		}
	}
}
