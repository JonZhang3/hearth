package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	socks "github.com/things-go/go-socks5"
)

// SSHForwards owns loopback listeners that lead to SSH hosts. A listener
// belongs to its host rather than to one connection: it keeps its port while
// the host is away, and each new socket uses the connection of that moment.
type SSHForwards struct {
	mu          sync.Mutex
	connections *SSHConnectionManager
	storage     SSHForwardStorage
	active      map[string]*sshForward
	gateways    map[string]*sshGateway
	closed      bool
}

// SSHForwardStorage keeps saved forwards for the next start.
type SSHForwardStorage interface {
	ListSSHForwards() ([]c.SSHPortForward, error)
	SaveSSHForward(c.SSHPortForward) error
	DeleteSSHForward(string) error
}
type sshForward struct {
	value    c.SSHPortForward
	listener net.Listener // Nil while the local port is unavailable.
	sockets  map[net.Conn]SSHChannel
	ctx      context.Context // Ends with the forward.
	cancel   context.CancelFunc
}

func newSSHForward(value c.SSHPortForward) *sshForward {
	ctx, cancel := context.WithCancel(context.Background())
	return &sshForward{value: value, sockets: map[net.Conn]SSHChannel{}, ctx: ctx, cancel: cancel}
}

// sshGateway lets the desktop's browser reach any loopback port of one host.
// Other programs on this computer do not know its secret.
type sshGateway struct {
	listener net.Listener
	value    c.SSHGateway
	cancel   context.CancelFunc
}

func NewSSHForwards(connections *SSHConnectionManager, storage SSHForwardStorage) *SSHForwards {
	return &SSHForwards{connections: connections, storage: storage, active: map[string]*sshForward{}, gateways: map[string]*sshGateway{}}
}

// Restore listens again for the forwards the person saved, on the local ports
// they had. One whose port is taken stays listed, so it can be tried again.
func (f *SSHForwards) Restore() error {
	saved, err := f.storage.ListSSHForwards()
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, v := range saved {
		if _, err := f.connections.Label(v.ConnectionProfileID); err != nil {
			var failure *c.RuntimeError
			if errors.As(err, &failure) && failure.Code == "SSH_TARGET_NOT_FOUND" {
				_ = f.storage.DeleteSSHForward(v.ID)
			}
			continue
		}
		entry := newSSHForward(v)
		f.active[v.ID] = entry
		_ = f.listen(entry)
	}
	return nil
}

// listen opens the forward's own local port. The caller holds the lock.
func (f *SSHForwards) listen(entry *sshForward) error {
	l, err := listenLoopback(entry.value.LocalPort)
	entry.value.Unavailable = err != nil
	if err != nil {
		return sshPromptError("SSH_FORWARD_PORT_UNAVAILABLE", "The local port is unavailable.")
	}
	entry.listener = l
	go f.accept(entry, l)
	return nil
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

// Create listens on the requested local port. Without one it takes the remote
// port's number when that is free here, so an address reads the same. A forward
// that exists is used again, and saved if this request saves it. One whose own
// port is taken counts only when that port is asked for.
func (f *SSHForwards) Create(ctx context.Context, in c.SSHForwardInput) (c.SSHPortForward, error) {
	var zero c.SSHPortForward
	if _, err := f.connections.Connect(ctx, in.ConnectionProfileID); err != nil {
		return zero, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var matches []*sshForward
	for _, entry := range f.active {
		v := entry.value
		if v.ConnectionProfileID == in.ConnectionProfileID && v.RemoteHost == in.RemoteHost && v.RemotePort == in.RemotePort &&
			(in.RequestedPort == 0 || in.RequestedPort == v.LocalPort) {
			matches = append(matches, entry)
		}
	}
	// Those that work come first, so nobody is sent to another needlessly.
	slices.SortFunc(matches, func(a, b *sshForward) int {
		if a.value.Unavailable != b.value.Unavailable {
			if b.value.Unavailable {
				return -1
			}
			return 1
		}
		return strings.Compare(a.value.ID, b.value.ID)
	})
	for _, entry := range matches {
		if entry.listener == nil {
			if err := f.listen(entry); err != nil {
				if in.RequestedPort == 0 {
					continue
				}
				return zero, err
			}
		}
		v := entry.value
		if in.Saved && !v.Saved {
			v.Saved = true
			if err := f.storage.SaveSSHForward(v); err != nil {
				return zero, err
			}
			entry.value = v
		}
		return entry.value, nil
	}
	if f.closed || len(f.active) >= 32 {
		return zero, sshPromptError("SSH_FORWARD_UNAVAILABLE", "No more SSH port forwards can be opened.")
	}
	l, err := listenSSHForward(in)
	if err != nil {
		return zero, err
	}
	v := c.SSHPortForward{SSHForwardInput: in, ID: uuid.NewString(), LocalPort: l.Addr().(*net.TCPAddr).Port}
	if v.Saved {
		if err := f.storage.SaveSSHForward(v); err != nil {
			_ = l.Close()
			return zero, err
		}
	}
	entry := newSSHForward(v)
	entry.listener = l
	f.active[v.ID] = entry
	go f.accept(entry, l)
	return v, nil
}

func listenSSHForward(in c.SSHForwardInput) (net.Listener, error) {
	if in.RequestedPort != 0 {
		l, err := listenLoopback(in.RequestedPort)
		if err != nil {
			return nil, sshPromptError("SSH_FORWARD_PORT_UNAVAILABLE", "The local port is unavailable.")
		}
		return l, nil
	}
	if in.RemotePort >= 1024 {
		if l, err := listenLoopback(in.RemotePort); err == nil {
			return l, nil
		}
	}
	return listenLoopback(0)
}

// listenLoopback refuses a port that a program here serves on any address.
// The system would let both listen, and each would answer some of the requests
// meant for the other.
func listenLoopback(port int) (net.Listener, error) {
	if port != 0 {
		for _, host := range []string{"127.0.0.1", "::1"} {
			if conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 200*time.Millisecond); err == nil {
				_ = conn.Close()
				return nil, errors.New("port is in use")
			}
		}
	}
	return net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
}

func (f *SSHForwards) accept(e *sshForward, listener net.Listener) {
	for {
		socket, err := listener.Accept()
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
	wait, cancel := context.WithTimeout(e.ctx, 30*time.Second)
	defer cancel()
	transport, err := f.connections.Await(wait, e.value.ConnectionProfileID)
	if err != nil {
		return
	}
	ch, err := transport.Forward(e.value.RemoteHost, e.value.RemotePort)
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

// Remove ends a forward for good.
func (f *SSHForwards) Remove(id string) error {
	if err := f.storage.DeleteSSHForward(id); err != nil {
		return err
	}
	f.end(id)
	return nil
}
func (f *SSHForwards) end(id string) {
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
	e.cancel()
	if e.listener != nil {
		_ = e.listener.Close()
	}
	for s, ch := range sockets {
		_ = s.Close()
		if ch != nil {
			_ = ch.Close()
		}
	}
}

// RemoveHost ends every listener of a host that no longer exists.
func (f *SSHForwards) RemoveHost(profile string) {
	for _, v := range f.List() {
		if v.ConnectionProfileID == profile {
			// Restore drops what stays behind for a host that is gone.
			_ = f.storage.DeleteSSHForward(v.ID)
			f.end(v.ID)
		}
	}
	f.mu.Lock()
	gateway := f.gateways[profile]
	delete(f.gateways, profile)
	f.mu.Unlock()
	if gateway != nil {
		gateway.close()
	}
}
func (f *SSHForwards) Close() {
	f.mu.Lock()
	f.closed = true
	gateways := f.gateways
	f.gateways = map[string]*sshGateway{}
	f.mu.Unlock()
	for _, v := range f.List() {
		f.end(v.ID)
	}
	for _, gateway := range gateways {
		gateway.close()
	}
}

// Gateway returns the host's browser gateway, starting it on first use.
func (f *SSHForwards) Gateway(profile string) (c.SSHGateway, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return c.SSHGateway{}, sshPromptError("RUNTIME_CLOSED", "SSH port forwarding is closed.")
	}
	if gateway := f.gateways[profile]; gateway != nil {
		return gateway.value, nil
	}
	if _, err := f.connections.Label(profile); err != nil {
		return c.SSHGateway{}, err
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return c.SSHGateway{}, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return c.SSHGateway{}, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	gateway := &sshGateway{listener: listener, cancel: cancel,
		value: c.SSHGateway{Port: listener.Addr().(*net.TCPAddr).Port, Secret: hex.EncodeToString(secret)}}
	server := socks.NewServer(
		socks.WithCredential(socks.StaticCredentials{c.SSHGatewayUser: gateway.value.Secret}),
		socks.WithRule(&socks.PermitCommand{EnableConnect: true}),
		socks.WithResolver(remoteNames{}),
		socks.WithDial(func(_ context.Context, _, address string) (net.Conn, error) {
			return f.dialHost(ctx, profile, address)
		}),
	)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
				defer stop()
				_ = server.ServeConn(conn)
			}()
		}
	}()
	f.gateways[profile] = gateway
	return gateway.value, nil
}
func (g *sshGateway) close() {
	g.cancel()
	_ = g.listener.Close()
}

// remoteNames leaves names to the host, where they mean something.
type remoteNames struct{}

func (remoteNames) Resolve(ctx context.Context, _ string) (context.Context, net.IP, error) {
	return ctx, nil, nil
}

func (f *SSHForwards) dialHost(ctx context.Context, profile, address string) (net.Conn, error) {
	host, number, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, errors.New("only the SSH host's own ports are available")
	}
	port, err := strconv.Atoi(number)
	if err != nil {
		return nil, err
	}
	wait, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	transport, err := f.connections.Await(wait, profile)
	if err != nil {
		return nil, err
	}
	channel, err := transport.Forward(host, port)
	if err != nil {
		return nil, err
	}
	conn := &sshStream{SSHChannel: channel}
	conn.stop = context.AfterFunc(ctx, func() { _ = channel.Close() })
	return conn, nil
}

// sshStream presents a channel as the connection the SOCKS server expects.
type sshStream struct {
	SSHChannel
	stop func() bool
}

func (s *sshStream) Close() error                     { s.stop(); return s.SSHChannel.Close() }
func (s *sshStream) LocalAddr() net.Addr              { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)} }
func (s *sshStream) RemoteAddr() net.Addr             { return s.LocalAddr() }
func (s *sshStream) SetDeadline(time.Time) error      { return nil }
func (s *sshStream) SetReadDeadline(time.Time) error  { return nil }
func (s *sshStream) SetWriteDeadline(time.Time) error { return nil }
