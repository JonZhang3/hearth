package browser

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"syscall"
	"time"

	socks "github.com/things-go/go-socks5"
	"golang.org/x/net/proxy"
)

// HostGateway is the local endpoint that leads to an SSH host's own ports.
type HostGateway struct {
	Port         int
	User, Secret string
}

// RemoteProxy is the network of the pages in one SSH host's Worktrees. There,
// localhost is the host, on any port; every other address is reached from this
// computer, whose own loopback stays out of reach.
type RemoteProxy struct {
	listener net.Listener
	ctx      context.Context
	cancel   context.CancelFunc
	gateway  func(context.Context) (HostGateway, error)
}

// NewRemoteProxy starts a loopback-only SOCKS listener for Chromium, which can
// send no credentials to one. Any program on this computer can connect, so only
// Hearth's own processes are served: the host's ports are not theirs. gateway is
// asked for each connection, since the Runtime that serves it may restart.
func NewRemoteProxy(gateway func(context.Context) (HostGateway, error)) (*RemoteProxy, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &RemoteProxy{listener: listener, ctx: ctx, cancel: cancel, gateway: gateway}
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
				if !fromBrowser(conn) {
					_ = conn.Close()
					return
				}
				_ = server.ServeConn(conn)
			}()
		}
	}()
	return p, nil
}

// fromBrowser reports whether Hearth, or a process of its browser, opened conn.
func fromBrowser(conn net.Conn) bool {
	from, ok := conn.RemoteAddr().(*net.TCPAddr)
	to, valid := conn.LocalAddr().(*net.TCPAddr)
	return ok && valid && browserSocket(from.Port, to.Port)
}

// remoteProfileMark separates a profile's storage name from its proxy's port,
// which changes with each run. The CEF bridges read it back.
const remoteProfileMark = "-via-"

// Profile gives a storage profile this network.
func (p *RemoteProxy) Profile(storage string) string {
	return storage + remoteProfileMark + strconv.Itoa(p.listener.Addr().(*net.TCPAddr).Port)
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

var errDesktopLoopback = errors.New("desktop loopback is unavailable")

// HostLoopback names the host's own address that a page asked for.
func HostLoopback(name string) (string, bool) {
	name = strings.TrimSuffix(strings.ToLower(name), ".")
	if name == "localhost" || strings.HasSuffix(name, ".localhost") {
		return "localhost", true
	}
	ip, err := netip.ParseAddr(name)
	if err != nil {
		return "", false
	}
	switch ip = ip.Unmap(); {
	case ip.IsLoopback():
		return ip.String(), true
	case ip.IsUnspecified():
		return "localhost", true
	}
	return "", false
}

func (p *RemoteProxy) dial(_ context.Context, network, address string) (net.Conn, error) {
	name, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if host, ok := HostLoopback(name); ok {
		return p.dialHost(network, net.JoinHostPort(host, port))
	}
	d := net.Dialer{Timeout: 20 * time.Second, ControlContext: func(_ context.Context, _, endpoint string, _ syscall.RawConn) error {
		addr, err := netip.ParseAddrPort(endpoint)
		if err != nil {
			return err
		}
		if ip := addr.Addr().Unmap(); ip.IsUnspecified() || ip.IsLoopback() {
			return errDesktopLoopback
		}
		return nil
	}}
	conn, err := d.DialContext(p.ctx, network, address)
	if errors.Is(err, errDesktopLoopback) {
		// A development name that resolves to loopback means the host's too.
		return p.dialHost(network, net.JoinHostPort("localhost", port))
	}
	if err != nil {
		return nil, err
	}
	return p.own(conn), nil
}

func (p *RemoteProxy) dialHost(network, address string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(p.ctx, 40*time.Second)
	defer cancel()
	gateway, err := p.gateway(ctx)
	if err != nil {
		return nil, err
	}
	opened := &gatewayDialer{}
	dialer, err := proxy.SOCKS5("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(gateway.Port)),
		&proxy.Auth{User: gateway.User, Password: gateway.Secret}, opened)
	if err != nil {
		return nil, err
	}
	if _, err := dialer.(proxy.ContextDialer).DialContext(ctx, network, address); err != nil {
		return nil, err
	}
	// Past its handshake the gateway connection is the tunnel itself. Unlike
	// the client's wrapper it can end one direction at a time.
	return p.own(opened.conn), nil
}

type gatewayDialer struct{ conn net.Conn }

func (d *gatewayDialer) Dial(network, address string) (net.Conn, error) {
	return d.DialContext(context.Background(), network, address)
}

func (d *gatewayDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, network, address)
	d.conn = conn
	return conn, err
}

func (p *RemoteProxy) own(conn net.Conn) net.Conn {
	return &remoteBrowserConn{TCPConn: conn.(*net.TCPConn), stop: context.AfterFunc(p.ctx, func() { _ = conn.Close() })}
}

type remoteBrowserConn struct {
	*net.TCPConn
	stop func() bool
}

func (c *remoteBrowserConn) Close() error {
	c.stop()
	return c.TCPConn.Close()
}
