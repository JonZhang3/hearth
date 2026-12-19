package browser

import (
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"golang.org/x/net/proxy"
)

func TestRemoteBrowserForwardAuthorizesOnlyItsLiteralEndpoint(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NETWORK_TESTS") != "1" {
		t.Skip("set HEARTH_RUN_NETWORK_TESTS=1 to exercise the browser proxy")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	p, err := NewRemoteProxy()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	client, err := proxy.SOCKS5("tcp", p.listener.Addr().String(), nil, &net.Dialer{Timeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	p.SetForwards(port)
	_, number, _ := net.SplitHostPort(listener.Addr().String())
	if conn, err := client.Dial("tcp", net.JoinHostPort("localhost", number)); err == nil {
		_ = conn.Close()
		t.Fatal("a resolved loopback alias inherited a grant for the literal SSH listener")
	}
	conn, err := client.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	peer, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = peer.Close() }()
	// A window opened from the page may reach a listener of its own.
	p.SetForwards(port, port+1)
	_ = peer.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	if _, err := peer.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("another listener's grant ended this connection: %v", err)
	}
	p.SetForwards(port + 1)
	_ = peer.SetReadDeadline(time.Now().Add(3 * time.Second))
	var b [1]byte
	if _, err := peer.Read(b[:]); err == nil {
		t.Fatal("received data after revocation")
	} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatal("revoked SSH connection remained open")
	}
}
