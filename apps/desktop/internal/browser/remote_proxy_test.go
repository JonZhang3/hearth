package browser

import (
	"context"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	socks "github.com/things-go/go-socks5"
	"golang.org/x/net/proxy"
)

// In an SSH host's Worktree, localhost is the host on every port. A page that
// reached this computer's own server instead would show the wrong program.
func TestRemotePagesReachTheirHostNeverThisComputer(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NETWORK_TESTS") != "1" {
		t.Skip("set HEARTH_RUN_NETWORK_TESTS=1 to exercise the browser proxy")
	}
	local, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = local.Close() }()
	reachedLocal := make(chan struct{}, 8)
	go func() {
		for {
			conn, err := local.Accept()
			if err != nil {
				return
			}
			reachedLocal <- struct{}{}
			_ = conn.Close()
		}
	}()
	gateway, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = gateway.Close() }()
	server := socks.NewServer(
		socks.WithCredential(socks.StaticCredentials{"user": "secret"}),
		socks.WithResolver(deferBrowserDNS{}),
		socks.WithDial(func(_ context.Context, _, address string) (net.Conn, error) {
			host, page := net.Pipe()
			go func() {
				_, _ = io.WriteString(host, address)
				_ = host.Close()
			}()
			return &pipeConn{page}, nil
		}))
	go func() { _ = server.Serve(gateway) }()
	p, err := NewRemoteProxy(func(context.Context) (HostGateway, error) {
		return HostGateway{Port: gateway.Addr().(*net.TCPAddr).Port, User: "user", Secret: "secret"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	client, err := proxy.SOCKS5("tcp", p.listener.Addr().String(), nil, &net.Dialer{Timeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(local.Addr().String())
	for name, host := range map[string]string{
		"localhost": "localhost", "app.localhost": "localhost", "127.0.0.1": "127.0.0.1", "0.0.0.0": "localhost", "::1": "::1",
	} {
		conn, err := client.Dial("tcp", net.JoinHostPort(name, port))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		body, _ := io.ReadAll(conn)
		_ = conn.Close()
		if want := net.JoinHostPort(host, port); string(body) != want {
			t.Errorf("%s reached %q, want the host's %q", name, body, want)
		}
	}
	if len(reachedLocal) != 0 {
		t.Fatal("a page reached this computer's own server")
	}

	// Another program finds the proxy, but the host's ports are not its to use.
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	stranger := exec.Command(executable, "-test.run=^TestAnotherProgramUsesTheProxy$", "-test.v")
	stranger.Env = append(os.Environ(), "HEARTH_TEST_PROXY="+p.listener.Addr().String())
	if output, err := stranger.CombinedOutput(); err != nil || !strings.Contains(string(output), "refused") {
		t.Fatalf("another program reached the SSH host: %s %v", output, err)
	}
}

// TestAnotherProgramUsesTheProxy is the other program of the test above.
func TestAnotherProgramUsesTheProxy(t *testing.T) {
	address := os.Getenv("HEARTH_TEST_PROXY")
	if address == "" {
		t.Skip("runs only as a process of its own")
	}
	client, err := proxy.SOCKS5("tcp", address, nil, &net.Dialer{Timeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if conn, err := client.Dial("tcp", "localhost:5432"); err == nil {
		_ = conn.Close()
		t.Fatal("the proxy served it")
	}
	t.Log("refused")
}

// pipeConn has the TCP addresses the SOCKS server reports.
type pipeConn struct{ net.Conn }

func (*pipeConn) LocalAddr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)} }
