package runtime

import (
	"bytes"
	"context"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSSHAskpassChild(t *testing.T) {
	t.Parallel()
	if os.Args[len(os.Args)-1] != "ssh-askpass-child" {
		return
	}
	err := RunSSHAskpassHelper(context.Background(), os.Getenv("HEARTH_ASKPASS_PORT"), os.Getenv("HEARTH_ASKPASS_TOKEN"), os.Getenv("SSH_ASKPASS_PROMPT"), os.Getenv("HEARTH_TEST_PROMPT"), os.Stdout)
	if err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

// Credentials belong to one live transport; failed commands must not cause a
// later channel to silently reuse rejected credentials.
func TestOpenSSHSecretOwnership(t *testing.T) {
	t.Parallel()
	var cache openSSHSecrets
	ctx := context.Background()
	password := SSHQuestion{Kind: "password", Message: "Password:"}
	answer := "first"
	ask := func(context.Context, SSHQuestion) (string, error) { return answer, nil }
	if value, _ := cache.ask(ctx, password, ask); value != "first" {
		t.Fatal(value)
	}
	answer = "replacement"
	cache.childExited(true)
	if value, _ := cache.ask(ctx, password, ask); value != "first" {
		t.Fatal("successful command discarded authentication")
	}
	cache.childExited(false)
	if value, _ := cache.ask(ctx, password, ask); value != "replacement" {
		t.Fatal("failed command retained rejected credential")
	}
	for _, kind := range []string{"host-key", "challenge"} {
		question := SSHQuestion{Kind: kind, Message: password.Message}
		answer = "fresh " + kind
		if value, _ := cache.ask(ctx, question, ask); value != answer {
			t.Fatal("non-reusable answer used password cache")
		}
	}
	cache.childExited(false)
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		_, _ = cache.ask(ctx, password, func(context.Context, SSHQuestion) (string, error) {
			close(started)
			<-release
			return "late credential", nil
		})
	}()
	<-started
	cache.close()
	close(release)
	<-done
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if len(cache.values) != 0 {
		t.Fatal("closed transport retained late credentials")
	}
}

// A local caller without this child's token must never display authentication or
// receive credentials; the real helper process must preserve the accepted value.
func TestSSHAskpassAuthenticatesLoopbackRequestsAndNativeChild(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	server, err := StartSSHAskpassServer(func(ctx context.Context, question SSHQuestion) (string, error) {
		calls.Add(1)
		if question.Kind != "password" || question.Message != "Password for isolated host:" {
			return "", errors.New("wrong question")
		}
		return "isolated secret with spaces", nil
	}, func() string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var rejected bytes.Buffer
	err = RunSSHAskpassHelper(ctx, server.Port(), "wrong-token", "", "Password for isolated host:", &rejected)
	if err == nil || calls.Load() != 0 || rejected.Len() != 0 {
		t.Fatal("unauthenticated caller reached the prompt or received secret output")
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(ctx, executable, "-test.run=^TestSSHAskpassChild$", "--", "ssh-askpass-child")
	child.Env = append(os.Environ(), "HEARTH_ASKPASS_PORT="+server.Port(), "HEARTH_ASKPASS_TOKEN="+server.Token(), "HEARTH_TEST_PROMPT=Password for isolated host:", "SSH_ASKPASS_PROMPT=")
	output, err := child.Output()
	if err != nil {
		t.Fatal(err)
	}
	if string(output) != "isolated secret with spaces\n" || calls.Load() != 1 {
		t.Fatal("native helper changed credential bytes or authentication ownership")
	}
}

func TestSSHAskpassRequiresFingerprintAndPreservesPromptKind(t *testing.T) {
	t.Parallel()
	request := func(hint, prompt string) []byte { return []byte("token\n" + hint + "\n" + prompt + "\x00") }
	if _, err := ParseSSHAskpassRequest(request("confirm", "Trust host?"), "token", ""); err == nil {
		t.Fatal("host trust prompt accepted without server fingerprint")
	}
	question, err := ParseSSHAskpassRequest(request("confirm", "Trust host?"), "token", "debug SHA256:Abc123+/ more")
	if err != nil || question.Kind != "host-key" || question.Fingerprint == nil || *question.Fingerprint != "SHA256:Abc123+/" {
		t.Fatal("host confirmation lost actual fingerprint")
	}
	for prompt, kind := range map[string]string{"Enter passphrase for key": "passphrase", "Password:": "password", "Verification code:": "challenge"} {
		q, err := ParseSSHAskpassRequest(request("", prompt), "token", "")
		if err != nil || q.Kind != kind {
			t.Fatal("authentication method changed")
		}
	}
	if _, err = ParseSSHAskpassRequest(request("", strings.Repeat("😀", 4097)), "token", ""); err == nil {
		t.Fatal("oversized UTF-16 prompt accepted")
	}
}

func TestSSHAskpassShutdownClosesPendingSocketsAndCancelsOwner(t *testing.T) {
	t.Parallel()
	entered := make(chan struct{})
	finished := make(chan struct{})
	server, err := StartSSHAskpassServer(func(ctx context.Context, _ SSHQuestion) (string, error) {
		close(entered)
		<-ctx.Done()
		close(finished)
		return "", ctx.Err()
	}, func() string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	socket, err := net.Dial("tcp4", net.JoinHostPort("127.0.0.1", server.Port()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = socket.Close() }()
	if _, err := io.WriteString(socket, server.Token()+"\n\nPassword:\x00"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("prompt not reached")
	}
	server.Close()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("authentication owner not canceled")
	}
	if err := socket.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(socket)
	if err != nil || len(raw) != 0 {
		t.Fatal("closed child retained socket or secret output")
	}
}

// EOF is not evidence of success: a remote process can close stdout and then
// fail. Consumers must receive the eventual failure, not commit a successful job.
func TestOpenSSHChannelEOFAwaitsExit(t *testing.T) {
	t.Parallel()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	ch := &OpenSSHChannel{stdout: reader, done: make(chan struct{})}
	_ = writer.Close()
	result := make(chan error, 1)
	go func() { _, err := io.ReadAll(ch); result <- err }()
	select {
	case err := <-result:
		t.Fatalf("premature EOF: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	failure := errors.New("remote failed after closing stdout")
	ch.err = failure
	close(ch.done)
	if err := <-result; !errors.Is(err, failure) {
		t.Fatal(err)
	}
}

// Exercise real process start, pipe draining, exit, and transport ownership
// without DNS, a remote host, or a Provider request.
func TestOpenSSHTransportLocalProcessLifecycle(t *testing.T) {
	t.Parallel()
	if FindSystemSSH() == "" {
		t.Skip("system OpenSSH unavailable")
	}
	for _, success := range []bool{true, false} {
		args := []string{"-G", "-F", "none", "hearth-channel.invalid"}
		if !success {
			args = []string{"-o", "HearthInvalidOption=yes", "hearth-channel.invalid"}
		}
		transport, err := NewOpenSSHTransport(SSHExecutionTarget{}, c.SSHResolvedConfig{}, t.TempDir()+"/known_hosts", "/unused-native-askpass", func(context.Context, SSHQuestion) (string, error) {
			t.Error("unexpected authentication")
			return "", errors.New("unexpected authentication")
		}, args)
		if err != nil {
			t.Fatal(err)
		}
		ch, err := transport.Exec("")
		if err != nil {
			t.Fatal(err)
		}
		output, readErr := io.ReadAll(ch)
		if success {
			if readErr != nil || !strings.Contains(string(output), "hostname hearth-channel.invalid") {
				t.Fatalf("successful output lost: %v", readErr)
			}
		} else if readErr == nil {
			t.Fatal("failed process reported successful EOF")
		}
		if waitErr := ch.Wait(); (waitErr == nil) != success {
			t.Fatal(waitErr)
		}
		_ = ch.Close()
		transport.mu.Lock()
		remaining := len(transport.children)
		transport.mu.Unlock()
		if remaining != 0 {
			t.Fatal("exited child still owned by transport")
		}
		closed := 0
		transport.OnClose(func() { closed++ })
		transport.Close()
		transport.Close()
		if closed != 1 {
			t.Fatal("transport close was not terminal")
		}
		if _, err := transport.Exec(""); err == nil {
			t.Fatal("closed transport launched a process")
		}
	}
}

func TestOpenSSHTrustIdentifiesPromptedHost(t *testing.T) {
	t.Parallel()
	message := "The authenticity of host '[jump.example]:2222' can't be established.\nED25519 key fingerprint is SHA256:Abc123.\nContinue connecting (yes/no)?"
	prompt, err := ParseSSHAskpassRequest([]byte("token\nconfirm\n"+message+"\x00"), "token", "")
	if err != nil || prompt.Message != message || prompt.Algorithm == nil || *prompt.Algorithm != "ED25519" || prompt.Fingerprint == nil || *prompt.Fingerprint != "SHA256:Abc123" {
		t.Fatal("host trust evidence lost", err)
	}
}

func TestOpenSSHRetryReplacesRejectedAnswer(t *testing.T) {
	t.Parallel()
	var cache openSSHSecrets
	q := SSHQuestion{Kind: "password", Message: "Password:"}
	next := "wrong"
	child := cache.childPrompt(func(context.Context, SSHQuestion) (string, error) { return next, nil })
	if v, _ := child(context.Background(), q); v != "wrong" {
		t.Fatal("missing initial answer")
	}
	next = "correct"
	if v, _ := child(context.Background(), q); v != "correct" {
		t.Fatal("resent rejected password")
	}
}

// One sign-in must serve every channel of a connection, so a host that asks for
// a one-time code asks once. Losing that sign-in must end the connection rather
// than let a later channel sign in again on its own.
func TestOpenSSHChannelsShareOneSignIn(t *testing.T) {
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" || runtime.GOOS == "windows" {
		t.Skip("set HEARTH_RUN_NATIVE_RUNTIME_TESTS=1 to run against a loopback sshd")
	}
	sshd, keygen := "/usr/sbin/sshd", "ssh-keygen"
	if _, err := os.Stat(sshd); err != nil || FindSystemSSH() == "" {
		t.Skip("system OpenSSH server or client unavailable")
	}
	dir := t.TempDir()
	for _, name := range []string{"host", "client"} {
		if output, err := exec.Command(keygen, "-q", "-t", "ed25519", "-N", "", "-f", filepath.Join(dir, name)).CombinedOutput(); err != nil {
			t.Fatal(string(output), err)
		}
	}
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(data))
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	logPath := filepath.Join(dir, "sshd.log")
	config := strings.Join([]string{
		"Port " + strconv.Itoa(port), "ListenAddress 127.0.0.1", "HostKey " + filepath.Join(dir, "host"),
		"PidFile " + filepath.Join(dir, "sshd.pid"), "AuthorizedKeysFile " + filepath.Join(dir, "client.pub"),
		"StrictModes no", "UsePAM no", "PasswordAuthentication no", "KbdInteractiveAuthentication no",
		"PubkeyAuthentication yes", "AllowTcpForwarding yes", "LogLevel VERBOSE",
	}, "\n") + "\n"
	if err = os.WriteFile(filepath.Join(dir, "sshd_config"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	server := exec.Command(sshd, "-D", "-f", filepath.Join(dir, "sshd_config"), "-E", logPath)
	if err = server.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Process.Kill(); _ = server.Wait() }()
	for deadline := time.Now().Add(5 * time.Second); ; {
		if conn, err := net.Dial("tcp4", "127.0.0.1:"+strconv.Itoa(port)); err == nil {
			_ = conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("sshd did not start: " + read("sshd.log"))
		}
		time.Sleep(50 * time.Millisecond)
	}
	signIns := func() int { return strings.Count(read("sshd.log"), "Accepted publickey") }

	trust := filepath.Join(dir, "known_hosts")
	if err = os.WriteFile(trust, []byte("[127.0.0.1]:"+strconv.Itoa(port)+" "+read("host.pub")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	account, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	identity, agent := filepath.Join(dir, "client"), "none"
	target := SSHExecutionTarget{Target: c.SSHTarget{SSHTargetFields: c.SSHTargetFields{Source: "manual", Host: "127.0.0.1", Port: port, Username: account.Username, IdentityFile: &identity, IdentityAgent: &agent}}}
	transport, err := NewOpenSSHTransport(target, c.SSHResolvedConfig{}, trust, "/unused-native-askpass", func(context.Context, SSHQuestion) (string, error) {
		t.Error("a trusted key login asked a question")
		return "", errors.New("unexpected question")
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer transport.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err = transport.Start(ctx); err != nil {
		t.Fatal(err, read("sshd.log"))
	}

	for i := 0; i < 3; i++ {
		output, err := relayCommand(ctx, transport, "echo hearth-"+strconv.Itoa(i), nil)
		if err != nil || strings.TrimSpace(string(output)) != "hearth-"+strconv.Itoa(i) {
			t.Fatalf("exec channel %d: %q %v", i, output, err)
		}
	}
	echo, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = echo.Close() }()
	go func() {
		for {
			conn, err := echo.Accept()
			if err != nil {
				return
			}
			go func() { defer func() { _ = conn.Close() }(); _, _ = io.Copy(conn, conn) }()
		}
	}()
	for i := 0; i < 2; i++ {
		forward, err := transport.Forward("127.0.0.1", echo.Addr().(*net.TCPAddr).Port)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = forward.Write([]byte("ping\n")); err != nil {
			t.Fatal(err)
		}
		reply := make([]byte, 5)
		if _, err = io.ReadFull(forward, reply); err != nil || string(reply) != "ping\n" {
			t.Fatalf("forward %d: %q %v", i, reply, err)
		}
		_ = forward.Close()
	}
	if count := signIns(); count != 1 {
		t.Fatalf("expected one sign-in for every channel, got %d", count)
	}

	closed := make(chan struct{})
	transport.OnClose(func() { close(closed) })
	transport.mu.Lock()
	master := transport.master
	transport.mu.Unlock()
	_ = master.command.Process.Kill()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("losing the sign-in did not end the connection")
	}
	if _, err = transport.Exec("echo after"); err == nil {
		t.Fatal("a closed connection opened a channel")
	}
	if _, err = os.Stat(master.dir); !os.IsNotExist(err) {
		t.Fatal("control socket directory outlived the connection")
	}
	time.Sleep(200 * time.Millisecond)
	if count := signIns(); count != 1 {
		t.Fatalf("connection signed in again after losing its master: %d", count)
	}
}
