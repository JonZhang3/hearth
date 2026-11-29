package runtime

import (
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
)

// SSHForwards owns only loopback listeners. Each stream remains bound to the
// transport that created the forward, including during disconnect and reconnect.
type SSHForwards struct {
	mu          sync.Mutex
	connections *SSHConnectionManager
	active      map[string]*sshForward
	closed      bool
}
type sshForward struct {
	value     c.SSHPortForward
	listener  net.Listener
	transport SSHTransport
	detach    func()
	sockets   map[net.Conn]SSHChannel
}

func NewSSHForwards(connections *SSHConnectionManager) *SSHForwards {
	return &SSHForwards{connections: connections, active: map[string]*sshForward{}}
}
func (f *SSHForwards) List() []c.SSHPortForward {
	f.mu.Lock()
	defer f.mu.Unlock()
	rows := make([]c.SSHPortForward, 0, len(f.active))
	for _, v := range f.active {
		rows = append(rows, v.value)
	}
	slices.SortFunc(rows, func(a, b c.SSHPortForward) int { return strings.Compare(a.ID, b.ID) })
	return rows
}
func (f *SSHForwards) Create(ctx context.Context, in c.SSHForwardInput) (c.SSHPortForward, error) {
	var zero c.SSHPortForward
	if _, err := f.connections.Connect(ctx, in.ConnectionProfileID); err != nil {
		return zero, err
	}
	transport, err := f.connections.RequireTransport(in.ConnectionProfileID)
	if err != nil {
		return zero, err
	}
	f.mu.Lock()
	if f.closed || len(f.active) >= 32 {
		f.mu.Unlock()
		return zero, sshPromptError("SSH_FORWARD_UNAVAILABLE", "No more SSH port forwards can be opened.")
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		f.mu.Unlock()
		return zero, err
	}
	v := c.SSHPortForward{SSHForwardInput: in, ID: uuid.NewString(), LocalPort: l.Addr().(*net.TCPAddr).Port}
	entry := &sshForward{value: v, listener: l, transport: transport, sockets: map[net.Conn]SSHChannel{}}
	f.active[v.ID] = entry
	entry.detach = transport.OnClose(func() { f.Remove(v.ID) })
	f.mu.Unlock()
	if current, err := f.connections.RequireTransport(in.ConnectionProfileID); err != nil || current != transport {
		f.Remove(v.ID)
		return zero, sshPromptError("SSH_CONNECTION_LOST", "The connection changed before the forward was ready.")
	}
	go f.accept(entry)
	return v, nil
}
func (f *SSHForwards) accept(e *sshForward) {
	for {
		socket, err := e.listener.Accept()
		if err != nil {
			return
		}
		f.mu.Lock()
		if f.active[e.value.ID] != e || len(e.sockets) >= 256 {
			f.mu.Unlock()
			_ = socket.Close()
			continue
		}
		e.sockets[socket] = nil
		f.mu.Unlock()
		go f.bridge(e, socket)
	}
}
func (f *SSHForwards) bridge(e *sshForward, socket net.Conn) {
	defer func() { _ = socket.Close(); f.mu.Lock(); delete(e.sockets, socket); f.mu.Unlock() }()
	ch, err := e.transport.Forward(e.value.RemoteHost, e.value.RemotePort)
	if err != nil {
		return
	}
	defer func() { _ = ch.Close() }()
	f.mu.Lock()
	if f.active[e.value.ID] != e {
		f.mu.Unlock()
		return
	}
	e.sockets[socket] = ch
	f.mu.Unlock()
	go func() { _, _ = io.Copy(ch, socket); _ = ch.CloseWrite() }()
	_, _ = io.Copy(socket, ch)
}
func (f *SSHForwards) Remove(id string) {
	f.mu.Lock()
	e := f.active[id]
	if e == nil {
		f.mu.Unlock()
		return
	}
	delete(f.active, id)
	sockets := make(map[net.Conn]SSHChannel, len(e.sockets))
	for s, ch := range e.sockets {
		sockets[s] = ch
	}
	f.mu.Unlock()
	e.detach()
	_ = e.listener.Close()
	for s, ch := range sockets {
		_ = s.Close()
		if ch != nil {
			_ = ch.Close()
		}
	}
}
func (f *SSHForwards) Close() {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	for _, v := range f.List() {
		f.Remove(v.ID)
	}
}
