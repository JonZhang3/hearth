package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func errorCode(err error) string {
	var failure *c.RuntimeError
	if errors.As(err, &failure) {
		return failure.Code
	}
	return ""
}

func noRequests(context.Context, c.Request) (any, error) { return nil, errors.New("not expected") }

// pairForTest connects a computer named laptop to one that owns folder. It
// carries files of up to a megabyte.
func pairForTest(t *testing.T, folder string, handle func(context.Context, c.Request) (any, error)) *computerTransport {
	t.Helper()
	return pairDeviceForTest(t, handle, func(access *RemoteAccess, session io.ReadWriteCloser) {
		access.ServeComputer("laptop", session, 1<<20, func(path string) bool { return path == folder })
	})
}

// pairDeviceForTest connects a device that serve answers.
func pairDeviceForTest(t *testing.T, handle func(context.Context, c.Request) (any, error), serve func(*RemoteAccess, io.ReadWriteCloser)) *computerTransport {
	t.Helper()
	receipts, err := OpenRemoteOperationStore(filepath.Join(t.TempDir(), "receipts.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = receipts.Close() })
	server, err := NewRemoteRelayServer(relayTestHello(), receipts, handle)
	if err != nil {
		t.Fatal(err)
	}
	server.EnableLifecycle(func() ([]string, error) { return []string{}, nil })
	access := NewRemoteAccess(t.TempDir(), server)
	t.Cleanup(access.Close)
	near, far := net.Pipe()
	go serve(access, far)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	transport, err := newComputerTransport(ctx, near)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(transport.Close)
	return transport
}

func TestPairedComputerMayOnlyWork(t *testing.T) {
	devices := make(chan string, 8)
	transport := pairForTest(t, "", func(ctx context.Context, _ c.Request) (any, error) {
		devices <- remoteDevice(ctx)
		return []c.ProjectWithWorktrees{}, nil
	})
	client, err := transport.attach(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := client.Request(t.Context(), "project.list", json.RawMessage(`{}`), RemoteRPCOptions{}); err != nil {
		t.Fatal(err)
	}
	if device := <-devices; device != "laptop" {
		t.Fatalf("the request came from %q", device)
	}
	for _, method := range []string{
		"provider.update", "provider.accounts.add", "provider.accounts.remove", "provider.accounts.select", "sshRelay.stopIfIdle", "runtime.activity",
		"sshTarget.list", c.RemoteControlPairMethod, c.RemoteControlAnswerMethod, "provider.mcp.save", "plugins.install", "something.new",
	} {
		if pairedComputerMethod(method) {
			t.Errorf("%s is allowed", method)
		}
	}
	// These are known to the client, so they reach the other computer.
	for method, params := range map[string]string{"sshRelay.stopIfIdle": `{}`, "provider.accounts.cancelAdd": `{"providerInstanceId":"claude"}`} {
		if _, err := client.Request(t.Context(), method, json.RawMessage(params), RemoteRPCOptions{}); errorCode(err) != "REMOTE_CONTROL_NOT_ALLOWED" {
			t.Errorf("%s: %v", method, err)
		}
	}
	if len(devices) != 0 {
		t.Fatal("a refused request ran")
	}
	if _, err := transport.Exec("true"); err == nil {
		t.Fatal("a command ran")
	}
}

// A phone works with Chats, and gets nothing else of the computer.
func TestPairedPhoneOnlyReachesChats(t *testing.T) {
	transport := pairDeviceForTest(t, func(context.Context, c.Request) (any, error) { return []c.ProjectWithWorktrees{}, nil },
		func(access *RemoteAccess, session io.ReadWriteCloser) { access.ServePhone("phone", session, 1<<20) })
	client, err := transport.attach(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := client.Request(t.Context(), "project.list", json.RawMessage(`{}`), RemoteRPCOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Request(t.Context(), "project.directory.list", json.RawMessage(`{"path":"/"}`), RemoteRPCOptions{}); errorCode(err) != "REMOTE_CONTROL_NOT_ALLOWED" {
		t.Errorf("listed a folder: %v", err)
	}
	for _, method := range []string{"chat.turn.start", "chat.approval.respond", c.ChatRemoteAdoptMethod, "worktree.create"} {
		if !pairedPhoneMethod(method) {
			t.Errorf("%s is refused", method)
		}
	}
	for _, method := range []string{"terminal.create", "files.read", "git.commit", "script.run.start", "project.add", "worktree.update", "provider.accounts.list", c.SSHHostPortsMethod} {
		if pairedPhoneMethod(method) {
			t.Errorf("%s is allowed", method)
		}
	}
	for _, open := range []func() (SSHChannel, error){
		func() (SSHChannel, error) { return transport.Forward("127.0.0.1", 80) },
		func() (SSHChannel, error) { return transport.archive(fileArchiveJob{Root: "/"}) },
	} {
		channel, err := open()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := channel.Read(make([]byte, 1)); err == nil || errors.Is(err, io.EOF) {
			t.Errorf("a phone got a channel: %v", err)
		}
		_ = channel.Close()
	}
}

func TestPairedComputerForwardsOnlyItsOwnPorts(t *testing.T) {
	transport := pairForTest(t, "", noRequests)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	go func() {
		connection, err := listener.Accept()
		if err == nil {
			_, _ = io.WriteString(connection, "hello")
			_ = connection.Close()
		}
	}()
	channel, err := transport.Forward("127.0.0.1", listener.Addr().(*net.TCPAddr).Port)
	if err != nil {
		t.Fatal(err)
	}
	if text, err := io.ReadAll(channel); err != nil || string(text) != "hello" {
		t.Fatalf("read %q: %v", text, err)
	}
	refused, err := transport.Forward("192.0.2.1", 80)
	if err == nil {
		_, _ = io.ReadAll(refused)
		err = refused.Wait()
	}
	if err == nil {
		t.Fatal("a port of another computer was reached")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	transport.probe(ctx)
	if ctx.Err() != nil {
		t.Fatal("nobody answered")
	}
}

func TestPairedComputerTransfersFilesOfItsFolders(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "small"), []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "large"), make([]byte, 1<<20+1), 0o600); err != nil {
		t.Fatal(err)
	}
	transport := pairForTest(t, folder, noRequests)
	read := func(job fileArchiveJob) (string, error) {
		channel, err := transport.archive(job)
		if err != nil {
			return "", err
		}
		_ = channel.CloseWrite()
		data, err := io.ReadAll(channel)
		if err == nil {
			err = channel.Wait()
		}
		return string(data), err
	}
	if data, err := read(fileArchiveJob{Root: folder, Path: "small", Send: true}); err != nil || !strings.Contains(data, "content") {
		t.Fatalf("%d bytes arrived: %v", len(data), err)
	}
	if data, _ := read(fileArchiveJob{Root: folder, Path: "large", Send: true}); len(data) > 1<<20 {
		t.Fatal("a file over the limit was sent")
	}
	// Too much is refused before any of it is sent.
	if data, err := read(fileArchiveJob{Root: folder, Bytes: 2 << 20}); err != nil || !strings.Contains(data, "maxBytes") {
		t.Fatalf("a large upload gave %q, %v", data, err)
	}
	if data, err := read(fileArchiveJob{Root: filepath.Dir(folder), Path: filepath.Base(folder) + "/small", Send: true}); err == nil || strings.Contains(data, "content") {
		t.Fatal("a folder of no Project was read")
	}
}

func TestRemovedComputerLosesItsConnection(t *testing.T) {
	transport := pairForTest(t, "", noRequests)
	ended := make(chan struct{})
	transport.OnClose(func() { close(ended) })
	transport.Close()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the end was not told")
	}
	if _, err := transport.attach(t.Context()); err == nil {
		t.Fatal("the connection still works")
	}
}

// A request goes on when the computer that sent it is gone. Its late answer
// must not take the Runtime down.
func TestRequestOutlivesItsPairedComputer(t *testing.T) {
	started, finish, handled := make(chan struct{}), make(chan struct{}), make(chan struct{})
	transport := pairForTest(t, "", func(context.Context, c.Request) (any, error) {
		defer close(handled)
		close(started)
		<-finish
		return []c.ProjectWithWorktrees{}, nil
	})
	client, err := transport.attach(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	go func() { _, _ = client.Request(t.Context(), "project.list", json.RawMessage(`{}`), RemoteRPCOptions{}) }()
	<-started
	transport.Close()
	time.Sleep(200 * time.Millisecond) // The handler of the channel returns.
	close(finish)
	<-handled
	time.Sleep(200 * time.Millisecond) // The answer is tried, which would end this process.
}
