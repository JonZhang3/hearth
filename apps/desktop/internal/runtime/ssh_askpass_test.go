package runtime

import (
	"bufio"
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
	"slices"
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
	// OpenSSH asks again in the same process only when it refused the answer.
	// The person must be told, and the refused one must not be sent again.
	var asked []bool
	child := cache.childPrompt(func(_ context.Context, q SSHQuestion) (string, error) {
		asked = append(asked, q.Rejected)
		return "retyped", nil
	})
	if value, _ := child(ctx, password); value != "replacement" || len(asked) != 0 {
		t.Fatal("a new channel did not reuse the accepted password", asked)
	}
	if value, _ := child(ctx, password); value != "retyped" || !slices.Equal(asked, []bool{true}) {
		t.Fatal("a refused password was sent again or not reported", value, asked)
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
		if question.Kind != "password" {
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

func TestSSHAskpassHostTrustRequiresFingerprint(t *testing.T) {
	t.Parallel()
	request := func(hint, prompt string) []byte { return []byte("token\n" + hint + "\n" + prompt + "\x00") }
	if _, err := ParseSSHAskpassRequest(request("confirm", "Trust host?"), "token", ""); err == nil {
		t.Fatal("host trust prompt accepted without server fingerprint")
	}
	question, err := ParseSSHAskpassRequest(request("confirm", "Trust host?"), "token", "debug SHA256:Abc123+/ more")
	if err != nil || question.Kind != "host-key" || question.Fingerprint == nil || *question.Fingerprint != "SHA256:Abc123+/" {
		t.Fatal("host confirmation lost actual fingerprint")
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

type pipeChannel struct{ net.Conn }

func (pipeChannel) CloseWrite() error { return nil }
func (pipeChannel) Wait() error       { return nil }

// A shell such as dash takes whatever has arrived along with the line it runs.
// What is sent before the relay has the session is lost, and the connection then
// signs in, and asks for a one-time code, for every channel.
func TestSharedSessionSendsNothingBeforeItsRelayListens(t *testing.T) {
	t.Parallel()
	host, desktop := net.Pipe()
	defer func() { _ = host.Close() }()
	go func() {
		shell := &sharedShell{channel: pipeChannel{desktop}, output: bufio.NewReader(desktop), platform: "linux"}
		if stream, err := shell.become("relay"); err == nil {
			_, _ = newRemoteChannels(context.Background(), stream)
		}
	}()
	input := make([]byte, 64)
	if n, err := host.Read(input); err != nil || string(input[:n]) != "exec relay\n" {
		t.Fatalf("the shell was told %q %v", input[:n], err)
	}
	_ = host.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	if n, err := host.Read(input); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("the shell could take %q from the relay, %v", input[:n], err)
	}
	_ = host.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(host, "greeting\n"+relayStreamStart); err != nil {
		t.Fatal(err)
	}
	if n, err := host.Read(input); err != nil || !strings.HasPrefix(string(input[:n]), "PRI * HTTP/2.0") {
		t.Fatalf("the relay received %q %v", input[:n], err)
	}
}

// A Runtime that crashes closes nothing itself. The process that holds a host's
// sign-in must end with it, or it stays signed in with no one to end it.
func TestSSHSignInEndsWithItsRuntime(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows OpenSSH keeps no shared sign-in")
	}
	if pid := os.Getenv("HEARTH_TEST_SIGN_IN_PID"); pid != "" {
		// The Runtime: it watches the process, then dies without cleaning up.
		id, _ := strconv.Atoi(pid)
		if _, err := endWithRuntime(id); err != nil {
			t.Fatal(err)
		}
		self, _ := os.FindProcess(os.Getpid())
		_ = self.Kill()
		select {}
	}
	signIn := exec.Command("/bin/sleep", "60")
	if err := signIn.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { _ = signIn.Wait(); close(ended) }()
	defer func() { _ = signIn.Process.Kill() }()
	crashing := exec.Command(os.Args[0], "-test.run=^TestSSHSignInEndsWithItsRuntime$")
	crashing.Env = append(os.Environ(), "HEARTH_TEST_SIGN_IN_PID="+strconv.Itoa(signIn.Process.Pid))
	if err := crashing.Run(); err == nil {
		t.Fatal("the Runtime did not crash")
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("a crashed Runtime left its host signed in")
	}
}

// loopbackSSHD runs the system's sshd for one test, with a profile that signs
// in to it. read returns a file the server uses, such as its log.
func loopbackSSHD(t *testing.T) (dir string, port int, target SSHExecutionTarget, read func(string) string) {
	t.Helper()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" || runtime.GOOS == "windows" {
		t.Skip("set HEARTH_RUN_NATIVE_RUNTIME_TESTS=1 to run against a loopback sshd")
	}
	sshd, keygen := "/usr/sbin/sshd", "ssh-keygen"
	if _, err := os.Stat(sshd); err != nil || FindSystemSSH() == "" {
		t.Skip("system OpenSSH server or client unavailable")
	}
	dir = t.TempDir()
	for _, name := range []string{"host", "client"} {
		if output, err := exec.Command(keygen, "-q", "-t", "ed25519", "-N", "", "-f", filepath.Join(dir, name)).CombinedOutput(); err != nil {
			t.Fatal(string(output), err)
		}
	}
	read = func(name string) string {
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
	port = listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	logPath := filepath.Join(dir, "sshd.log")
	config := strings.Join([]string{
		"Port " + strconv.Itoa(port), "ListenAddress 127.0.0.1", "HostKey " + filepath.Join(dir, "host"),
		"PidFile " + filepath.Join(dir, "sshd.pid"), "AuthorizedKeysFile " + filepath.Join(dir, "client.pub"),
		"StrictModes no", "UsePAM no", "PasswordAuthentication no", "KbdInteractiveAuthentication no",
		"PubkeyAuthentication yes", "AllowTcpForwarding yes", "LogLevel VERBOSE", "SetEnv HOME=" + dir,
	}, "\n") + "\n"
	if err = os.WriteFile(filepath.Join(dir, "sshd_config"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	server := exec.Command(sshd, "-D", "-f", filepath.Join(dir, "sshd_config"), "-E", logPath)
	if err = server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Process.Kill(); _ = server.Wait() })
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
	account, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	identity, agent := filepath.Join(dir, "client"), "none"
	target = SSHExecutionTarget{Target: c.SSHTarget{SSHTargetFields: c.SSHTargetFields{Source: "manual", Host: "127.0.0.1", Port: port, Username: account.Username, IdentityFile: &identity, IdentityAgent: &agent}}}
	return dir, port, target, read
}

// One sign-in must serve every channel of a connection, so a host that asks for
// a one-time code asks once. Losing that sign-in must end the connection rather
// than let a later channel sign in again on its own.
func TestOpenSSHChannelsShareOneSignIn(t *testing.T) {
	t.Parallel()
	dir, port, target, read := loopbackSSHD(t)
	signIns := func() int { return strings.Count(read("sshd.log"), "Accepted publickey") }

	trust := filepath.Join(dir, "known_hosts")
	if err := os.WriteFile(trust, []byte("[127.0.0.1]:"+strconv.Itoa(port)+" "+read("host.pub")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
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
	if err = transport.Start(ctx, nil); err != nil {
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

	// A jump host signs in with the same profile: its key, and the host keys
	// confirmed for it. The person's own keys and trust are never touched.
	hop := target.Target.Username + "@127.0.0.1:" + strconv.Itoa(port)
	route := hop + "," + hop
	behind := target
	behind.Target.ProxyJump = &route
	jumped, err := NewOpenSSHTransport(behind, c.SSHResolvedConfig{}, trust, "/unused-native-askpass", func(_ context.Context, q SSHQuestion) (string, error) {
		t.Error("a jump host asked about a host that is trusted", q.Message)
		return "", errors.New("unexpected question")
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer jumped.Close()
	if err = jumped.Start(ctx, nil); err != nil {
		t.Fatal("a jump host refused the profile's key", err)
	}
	if output, err := relayCommand(ctx, jumped, "echo jumped", nil); err != nil || strings.TrimSpace(string(output)) != "jumped" {
		t.Fatalf("command behind two jump hosts: %q %v", output, err)
	}
}

// TestRemoteChannelsChild is the relay of TestSharedSessionSignsInOnce.
func TestRemoteChannelsChild(_ *testing.T) {
	if os.Args[len(os.Args)-1] != "remote-channels-child" {
		return
	}
	if ServeRemoteChannels(StandardStreams{}) != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

// Programs on a host can sign in elsewhere as this person through a forwarded
// agent, so only a host whose configuration allows it may reach the agent, and
// only the agent named there.
func TestSSHAgentReachesOnlyAHostConfiguredForIt(t *testing.T) {
	dir, port, target, read := loopbackSSHD(t)
	trust := filepath.Join(dir, "known_hosts")
	if err := os.WriteFile(trust, []byte("[127.0.0.1]:"+strconv.Itoa(port)+" "+read("host.pub")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	private, err := os.MkdirTemp("/tmp", "hearth-agent-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(private) }()
	socket := filepath.Join(private, "my agent")
	agent := exec.Command("ssh-agent", "-D", "-a", socket)
	if err = agent.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = agent.Process.Kill(); _ = agent.Wait() }()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if _, err = os.Stat(socket); err == nil {
			break
		}
	}
	t.Setenv("SSH_AUTH_SOCK", socket)
	if output, err := exec.Command("ssh-add", "-q", filepath.Join(dir, "client")).CombinedOutput(); err != nil {
		t.Fatal(string(output), err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	target.Target.IdentityAgent = nil
	for _, test := range []struct {
		configured, ambient string
		reaches             bool
	}{{"", socket, false}, {"no", socket, false}, {"yes", socket, true}, {socket, filepath.Join(private, "other"), true}} {
		t.Setenv("SSH_AUTH_SOCK", test.ambient)
		transport, err := NewOpenSSHTransport(target, c.SSHResolvedConfig{ForwardAgent: test.configured}, trust, "/unused-native-askpass", func(context.Context, SSHQuestion) (string, error) {
			return "", errors.New("unexpected question")
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = transport.Start(ctx, nil); err != nil {
			t.Fatal(err)
		}
		output, err := relayCommand(ctx, transport, "ssh-add -L 2>/dev/null; exit 0", nil)
		transport.Close()
		reached := strings.Contains(string(output), strings.Fields(read("client.pub"))[1])
		if err != nil || reached != test.reaches {
			t.Fatalf("agent reached=%v with ForwardAgent %q: %q %v", reached, test.configured, output, err)
		}
	}
}

// A Terminal or Agent on a host outlives the connection it started under, and
// its Git must find the agent again after a reconnect. Once the person stops
// offering the agent, new programs get what the host had before.
func TestForwardedAgentFollowsTheLatestConnection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no host runs Windows")
	}
	root, err := os.MkdirTemp("/tmp", "hearth-agent-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(root) }()
	t.Setenv("SSH_AUTH_SOCK", "/host/own")
	serve := func(name string) string {
		listener, err := net.Listen("unix", filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = listener.Close() })
		go func() {
			for {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				_, _ = io.WriteString(conn, name)
				_ = conn.Close()
			}
		}()
		return filepath.Join(root, name)
	}
	reach := func(address string) string {
		conn, err := net.Dial("unix", address)
		if err != nil {
			return ""
		}
		defer func() { _ = conn.Close() }()
		name, _ := io.ReadAll(conn)
		return string(name)
	}
	agent := newForwardedSSHAgent(root)
	agent.attach("")()
	if os.Getenv("SSH_AUTH_SOCK") != "/host/own" {
		t.Fatal("a desktop that offers no agent took the host's own away")
	}
	leaveFirst := agent.attach(serve("first"))
	address := os.Getenv("SSH_AUTH_SOCK")
	leaveSecond := agent.attach(serve("second"))
	if reach(address) != "second" {
		t.Fatal("a program does not reach the latest agent")
	}
	leaveSecond()
	if reach(address) != "first" {
		t.Fatal("a desktop that left took the agent of another with it")
	}
	leaveFirst()
	if reach(address) != "" {
		t.Fatal("an agent stayed reachable without its connection")
	}
	leaveFirst = agent.attach(serve("third"))
	if reach(address) != "third" {
		t.Fatal("a running program lost the agent after a reconnect")
	}
	// The host may notice the old connection's end only after the new one.
	agent.attach("")
	if reach(os.Getenv("SSH_AUTH_SOCK")) != "third" {
		t.Fatal("a desktop that offers no agent took another's away")
	}
	leaveFirst()
	if os.Getenv("SSH_AUTH_SOCK") != "/host/own" {
		t.Fatal("new programs keep an agent that is no longer offered")
	}
}

// Without a shared sign-in a channel that cannot sign in must say so: only a host that is out of reach is dialed again. What a remote command
// prints about its own permissions says nothing about the sign-in.
func TestChannelSigningInByItselfReportsARefusal(t *testing.T) {
	t.Parallel()
	dir, port, target, read := loopbackSSHD(t)
	trust := filepath.Join(dir, "known_hosts")
	if err := os.WriteFile(trust, []byte("[127.0.0.1]:"+strconv.Itoa(port)+" "+read("host.pub")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	run := func(identity, command string) error {
		t.Helper()
		target.Target.IdentityFile = &identity
		transport, err := NewOpenSSHTransport(target, c.SSHResolvedConfig{}, trust, "/unused-native-askpass", func(context.Context, SSHQuestion) (string, error) {
			return "", errors.New("unexpected question")
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer transport.Close()
		_, err = relayCommand(ctx, transport, command, nil) // Not started, so it signs in alone.
		return err
	}
	requireSSHCode(t, run(filepath.Join(dir, "host"), "true"), "SSH_AUTHENTICATION_FAILED")
	requireSSHCode(t, run(filepath.Join(dir, "client"), "echo 'Permission denied (os error 13)' >&2; exit 1"), "SSH_CONNECTION_FAILED")
}

// A private key that OpenSSH left unused is this computer's fault, although the
// host is what refuses the sign-in in the end. Blaming the host or the
// credentials sends the person to the wrong place.
func TestUnprotectedKeyIsNotBlamedOnTheHost(t *testing.T) {
	t.Parallel()
	const refused = "dev@127.0.0.1: Permission denied (publickey).\r\n"
	for name, scenario := range map[string]struct{ diagnostic, file, account string }{
		"Windows names the account": {
			"Bad permissions. Try removing permissions for user: BUILTIN\\\\Users (S-1-5-32-545) on file C:/keys/2024/id.\r\nThis private key will be ignored.\r\nLoad key \"C:\\\\keys\\\\2024\\\\id\": bad permissions\r\n" + refused,
			`C:\keys\2024\id`, `BUILTIN\Users`,
		},
		"a path that is not ASCII": {
			"\r\nLoad key \"C:\\\\\\351\\222\\245 \\345\\214\\231\": bad permissions\r\n" + refused, `C:\钥 匙`, "",
		},
		"elsewhere": {"Load key \"/home/dev/.ssh/id\": bad permissions\n" + refused, "/home/dev/.ssh/id", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := openSSHFailure(scenario.diagnostic)
			requireSSHCode(t, err, c.SSHKeyUnprotected)
			var failure *c.RuntimeError
			_ = errors.As(err, &failure)
			account, _ := failure.Details["account"].(string)
			if failure.Details["file"] != scenario.file || account != scenario.account {
				t.Fatalf("reported %v", failure.Details)
			}
		})
	}
	requireSSHCode(t, openSSHFailure(refused), "SSH_AUTHENTICATION_FAILED")
	// The person signed in with a password instead. A connection lost after that
	// must still come back by itself.
	lost := openSSHFailure("Load key \"/home/dev/.ssh/id\": bad permissions\nTimeout, server 127.0.0.1 not responding.\n")
	if !retryableSSHFailure(lost) {
		t.Fatalf("a lost connection reported %v", lost)
	}
}

// Hearth offers to replace a changed key only in the trust it keeps itself, never
// in the person's own files. OpenSSH escapes the path that tells them apart, and
// prints no more than its first 100 bytes.
func TestChangedHostKeyIsRenewableOnlyInOwnTrust(t *testing.T) {
	t.Parallel()
	long := "/" + strings.Repeat("a", 98) + "钥/known_hosts" // Shortened within the character.
	for _, scenario := range []struct {
		printed, trust string
		own            bool
	}{
		{`/Users/dev/Hearth/ssh/known_hosts`, "/Users/dev/Hearth/ssh/known_hosts", true},
		{`C:\\Users\\dev\\Hearth\\ssh\\known_hosts`, `C:\Users\dev\Hearth\ssh\known_hosts`, true},
		{`C:\\Users\\\351\222\245\\known_hosts`, "C:\\Users\\钥\\known_hosts", true},
		{"/" + strings.Repeat("a", 98) + `\351`, long, true},
		{`C:\\Users\\dev\\.ssh\\known_hosts`, `C:\Users\dev\Hearth\ssh\known_hosts`, false},
	} {
		err := openSSHFailure("@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @\r\nAdd correct host key in " + scenario.printed + " to get rid of this message.\r\nHost key for example has changed and you have requested strict checking.\r\nHost key verification failed.\r\n")
		var change *sshHostKeyChange
		if !errors.As(err, &change) || change.renewable(scenario.trust) != scenario.own {
			t.Errorf("%s: own trust = %v wanted, got %v", scenario.printed, scenario.own, err)
		}
	}
}

// A changed host key can mean that someone impersonates the host. Only a person
// confirming the key it presents may replace the trusted one, and nothing else
// Hearth trusts may change with it.
func TestChangedHostKeyIsReplacedOnlyOnceConfirmed(t *testing.T) {
	t.Parallel()
	dir, port, target, read := loopbackSSHD(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(dir, "askpass")
	script := "#!/bin/sh\nHEARTH_TEST_PROMPT=\"$1\" exec " + posixQuote(executable) + " '-test.run=^TestSSHAskpassChild$' -- ssh-askpass-child\n"
	if err = os.WriteFile(helper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	name := "[127.0.0.1]:" + strconv.Itoa(port)
	key := func(file string) string { return strings.Join(strings.Fields(read(file))[:2], " ") }
	other, meanwhile := "other.example "+key("client.pub"), "meanwhile.example "+key("client.pub")
	trust := filepath.Join(dir, "known_hosts")
	stale := other + "\n" + name + " " + key("client.pub") + "\n"
	if err = os.WriteFile(trust, []byte(stale), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	connect := func() error {
		transport, err := OpenSSHConnector(helper, nil)(ctx, target, c.SSHResolvedConfig{}, trust, func(context.Context, SSHQuestion) (string, error) {
			t.Error("connecting asked to trust the host")
			return "", errors.New("unexpected question")
		})
		if err == nil {
			transport.Close()
		}
		return err
	}
	var change *sshHostKeyChange
	if err = connect(); !errors.As(err, &change) || change.name != name || !change.renewable(trust) {
		t.Fatal("a changed key was not refused as one", err)
	}
	renew := OpenSSHHostKeyRenewal(helper)
	canceled := sshPromptError("SSH_AUTHENTICATION_CANCELED", "canceled")
	err = renew(ctx, target, c.SSHResolvedConfig{}, trust, name, func(context.Context, SSHQuestion) (string, error) { return "", canceled })
	if !isSSHCode(err, "SSH_AUTHENTICATION_CANCELED") || read("known_hosts") != strings.TrimSpace(stale) {
		t.Fatal("declining the new key changed what is trusted", err, read("known_hosts"))
	}
	presented, err := exec.Command("ssh-keygen", "-lf", filepath.Join(dir, "host.pub")).Output()
	if err != nil {
		t.Fatal(err)
	}
	err = renew(ctx, target, c.SSHResolvedConfig{}, trust, name, func(_ context.Context, q SSHQuestion) (string, error) {
		if !q.Changed || q.Fingerprint == nil || !strings.Contains(string(presented), *q.Fingerprint) {
			t.Error("the person was not shown the key that replaces the trusted one", q)
		}
		// Another host is trusted while the person decides.
		if err := os.WriteFile(trust, []byte(stale+meanwhile+"\n"), 0o600); err != nil {
			t.Error(err)
		}
		return "yes", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := read("known_hosts"); got != other+"\n"+meanwhile+"\n"+name+" "+key("host.pub") {
		t.Fatal("replacing one key changed more than that host's trust", got)
	}
	if err = connect(); err != nil {
		t.Fatal("the confirmed key is still refused", err)
	}
}
