package browser

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"syscall"
	"time"

	socks "github.com/things-go/go-socks5"
)

// RemoteProxy owns the TCP connections of a single SSH browser guest.
type RemoteProxy struct {
	listener net.Listener
	ctx      context.Context
	cancel   context.CancelFunc
	mu       sync.Mutex
	port     int
	forward  context.Context
	revoke   context.CancelFunc
}

// NewRemoteProxy starts a loopback-only SOCKS listener for a private Chromium context.
func NewRemoteProxy() (*RemoteProxy, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &RemoteProxy{listener: listener, ctx: ctx, cancel: cancel}
	server := socks.NewServer(
		socks.WithRule(&socks.PermitCommand{EnableConnect: true}),
		socks.WithResolver(deferBrowserDNS{}),
		socks.WithDial(p.dial),
	)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
				defer stop()
				_ = server.ServeConn(conn)
			}()
		}
	}()
	return p, nil
}

// Profile names a dedicated in-memory request context and its fixed proxy endpoint.
func (p *RemoteProxy) Profile() string {
	return "private-ssh-" + strconv.Itoa(p.listener.Addr().(*net.TCPAddr).Port)
}

// SetForward revokes existing tunnels to the previous SSH listener.
func (p *RemoteProxy) SetForward(port int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.port == port {
		return
	}
	if p.revoke != nil {
		p.revoke()
	}
	p.port = port
	p.forward, p.revoke = context.WithCancel(p.ctx)
}

// Close retires the listener, pending dials and established streams.
func (p *RemoteProxy) Close() {
	p.cancel()
	_ = p.listener.Close()
}

// Let the dialer resolve names once, with dual-stack fallback. ControlContext
// checks each numeric endpoint immediately before the OS connects the socket.
type deferBrowserDNS struct{}

func (deferBrowserDNS) Resolve(ctx context.Context, _ string) (context.Context, net.IP, error) {
	return ctx, nil, nil
}

func (p *RemoteProxy) dial(_ context.Context, network, address string) (net.Conn, error) {
	p.mu.Lock()
	ctx := p.ctx
	forward := p.port > 0 && address == net.JoinHostPort("127.0.0.1", strconv.Itoa(p.port))
	if forward {
		ctx = p.forward
	}
	p.mu.Unlock()
	d := net.Dialer{Timeout: 20 * time.Second, ControlContext: func(_ context.Context, _, endpoint string, _ syscall.RawConn) error {
		addr, err := netip.ParseAddrPort(endpoint)
		if err != nil {
			return err
		}
		ip := addr.Addr().Unmap()
		if ip.IsUnspecified() || ip.IsLoopback() && !forward {
			return errors.New("desktop loopback is unavailable")
		}
		return nil
	}}
	conn, err := d.DialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}
	return &remoteBrowserConn{TCPConn: conn.(*net.TCPConn), stop: context.AfterFunc(ctx, func() { _ = conn.Close() })}, nil
}

type remoteBrowserConn struct {
	*net.TCPConn
	stop func() bool
}

func (c *remoteBrowserConn) Close() error {
	c.stop()
	return c.TCPConn.Close()
}
