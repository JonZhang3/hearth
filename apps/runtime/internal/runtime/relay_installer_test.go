//go:build !windows

package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// greetingHost runs commands on this machine as a host whose shell prints text
// before each of them.
type greetingHost struct {
	localShellTransport
	home string
}

func (h *greetingHost) Exec(command string) (SSHChannel, error) {
	return h.localShellTransport.Exec("HOME=" + posixQuote(h.home) + "; export HOME; echo 'Welcome to devbox'; printf 'load 1 2 '; echo; " + command)
}

var fakeRelayBuild = strings.Repeat("a", 64)

// fakeRelay packages a script that stands in for the relay.
func fakeRelay(t *testing.T, script string) *RelayInstaller {
	t.Helper()
	assets := t.TempDir()
	platform, arch := runtime.GOOS, runtime.GOARCH
	if arch == "amd64" {
		arch = "x64"
	}
	sum := sha256.Sum256([]byte(script))
	manifest, _ := json.Marshal(relayManifest{BuildID: fakeRelayBuild, Artifacts: []relayArtifact{{Platform: platform, Arch: arch, File: "relay", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(script))}}})
	for name, data := range map[string][]byte{"relay": []byte(script), "manifest.json": manifest} {
		if err := os.WriteFile(filepath.Join(assets, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return NewRelayInstaller(assets)
}

// What a host's shell prints at sign-in is not the relay's, so it must neither
// hide the host's platform nor break the relay's stream.
func TestRelayConnectsPastAShellGreeting(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("shasum"); err != nil {
		if _, err := exec.LookPath("sha256sum"); err != nil {
			t.Skip("no checksum tool")
		}
	}
	host := &greetingHost{home: t.TempDir()}
	greeting := relayTestHello()
	greeting.BuildID = fakeRelayBuild
	hello, err := EncodeRemoteFrame(greeting)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(host.home, "hello"), hello, 0600); err != nil {
		t.Fatal(err)
	}
	installer := fakeRelay(t, `#!/bin/sh
case "$1" in
-h) ;;
--attach) [ -f "$HOME/started" ] || exit 1; cat "$HOME/hello"; cat >/dev/null ;;
*) : >"$HOME/started" ;;
esac
`)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// An upload that was killed before it was moved into place is no relay.
	relay, err := os.ReadFile(filepath.Join(installer.assets, "relay"))
	if err != nil {
		t.Fatal(err)
	}
	unfinished := filepath.Join(host.home, ".hearth", "remote", "bin", fakeRelayBuild, "hearth-relay.upload.1")
	if err := errors.Join(os.MkdirAll(filepath.Dir(unfinished), 0700), os.WriteFile(unfinished, relay, 0600)); err != nil {
		t.Fatal(err)
	}
	client, err := installer.Connect(ctx, host)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if !client.BuildCompatible() {
		t.Fatal("the host's relay was mistaken for another build")
	}
}

// A host that cannot take the relay must say what to repair there: a full disk
// or a mount without execute permission is not an unsupported system.
func TestRelayInstallNamesWhatTheHostRefused(t *testing.T) {
	t.Parallel()
	for reason, code := range map[string]string{
		"relay: Permission denied":       "REMOTE_HOME_NOEXEC",
		"relay: No space left on device": "REMOTE_DISK_FULL",
		"version `GLIBC_2.34' not found": "REMOTE_PLATFORM_UNSUPPORTED",
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_, err := fakeRelay(t, "#!/bin/sh\necho "+posixQuote(reason)+" >&2\nexit 1\n").Connect(ctx, &greetingHost{home: t.TempDir()})
		cancel()
		requireSSHCode(t, err, code)
	}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".hearth"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	// A relay larger than a pipe holds, so the host stops reading midway.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := fakeRelay(t, "#!/bin/sh\n"+strings.Repeat("#\n", 1<<20)).Connect(ctx, &greetingHost{home: home})
	requireSSHCode(t, err, "REMOTE_HOME_UNWRITABLE")
}

// Two computers with different versions of Hearth may share a host. The older
// one cannot open the data a newer one has upgraded, so it must leave that
// service alone rather than end its work and then fail to start its own.
func TestRelayLeavesANewerServiceRunning(t *testing.T) {
	t.Parallel()
	host := &greetingHost{home: t.TempDir()}
	greeting := relayTestHello()
	greeting.BuildID = strings.Repeat("b", 64)
	greeting.DataVersion = sqliteCurrentVersion() + 1
	hello, err := EncodeRemoteFrame(greeting)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(host.home, "hello"), hello, 0600); err != nil {
		t.Fatal(err)
	}
	installer := fakeRelay(t, `#!/bin/sh
case "$1" in
-h) ;;
--attach) cat "$HOME/hello"; cat >"$HOME/asked"; : >"$HOME/ended" ;;
*) : >"$HOME/started" ;;
esac
`)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err = installer.Connect(ctx, host)
	requireSSHCode(t, err, "REMOTE_SERVICE_NEWER")
	for ctx.Err() == nil {
		if _, err := os.Stat(filepath.Join(host.home, "ended")); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(host.home, "started")); !os.IsNotExist(err) {
		t.Fatal("the older version started its own service", err)
	}
	if asked, _ := os.ReadFile(filepath.Join(host.home, "asked")); strings.Contains(string(asked), "stop") {
		t.Fatalf("the older version asked the newer service to stop: %s", asked)
	}
}

// One session stands in for every sign-in, so it must keep its channels as
// separate as sign-ins of their own: a command that fails is not mistaken for
// one that worked, bytes arrive whole, and one that waits holds up no other.
func TestSharedSessionKeepsItsChannelsApart(t *testing.T) {
	t.Parallel()
	host, desktop := net.Pipe()
	served := make(chan error, 1)
	go func() { served <- ServeRemoteChannels(host) }()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	channels, err := newRemoteChannels(ctx, desktop)
	if err != nil {
		t.Fatal(err)
	}
	open := func(channel SSHChannel, err error) SSHChannel {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		context.AfterFunc(ctx, func() { _ = channel.Close() })
		return channel
	}
	waiting := open(channels.exec("cat"))
	stuck := open(channels.exec("cat /dev/zero")) // Nobody reads what it prints.
	if _, err := waiting.Write([]byte("before")); err != nil {
		t.Fatal(err)
	}
	for range 8 { // Nobody on the host reads what is sent to these.
		unread := open(channels.exec("sleep 30"))
		go func() { _, _ = io.WriteString(unread, strings.Repeat("x", 4<<20)) }()
	}
	contents := strings.Repeat("0123456789abcdef", 1<<18)
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			channel, err := channels.exec("cat; exit 0")
			if err != nil {
				t.Error(err)
				return
			}
			go func() { _, _ = io.WriteString(channel, contents); _ = channel.CloseWrite() }()
			if output, err := io.ReadAll(channel); err != nil || string(output) != contents {
				t.Error("a command's input came back changed", len(output), err)
			}
		})
	}
	group.Wait()
	failed := open(channels.exec("echo partial; exit 3"))
	if output, err := io.ReadAll(failed); err == nil || string(output) != "partial\n" {
		t.Fatalf("a failed command looked complete: %q %v", output, err)
	}
	echo, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			conn, err := echo.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(conn, conn); _ = conn.Close() }()
		}
	}()
	forward := open(channels.forward(echo.Addr().String()))
	go func() { _, _ = io.WriteString(forward, contents); _ = forward.CloseWrite() }()
	if output, err := io.ReadAll(forward); err != nil || string(output) != contents {
		t.Fatal("a forwarded connection lost data", len(output), err)
	}
	_ = echo.Close()
	if _, err := io.ReadAll(open(channels.forward(echo.Addr().String()))); err == nil {
		t.Fatal("a port that nothing serves looked like an empty reply")
	}
	_ = stuck.Close()
	_ = waiting.CloseWrite()
	if output, err := io.ReadAll(waiting); err != nil || string(output) != "before" {
		t.Fatalf("a channel that waited lost its data: %q %v", output, err)
	}
	_ = desktop.Close()
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("the host's side outlived the session")
	}
	if _, err := io.ReadAll(open(channels.exec("echo again"))); err == nil {
		t.Fatal("a channel opened without its session")
	}
}

// The shell that installs the relay reads its commands from the same input as
// the files. What a failed upload leaves there must never run as a command.
func TestSharedSessionNeverRunsWhatItUploads(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	host := &localShellTransport{}
	channel, err := host.Exec("cd " + posixQuote(dir) + " && echo 'Linux greeting' && uname -sm && echo " + posixSessionReady + " && exec /bin/sh")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	shell, err := openSharedShell(ctx, channel)
	if err != nil {
		t.Fatal(err)
	}
	upload := []byte(strings.Repeat("\n: >ran\n", 1<<17))
	if output, err := shell.run(ctx, "/bin/sh -c 'echo refused; exit 7'", upload); err == nil || string(output) != "refused\n" {
		t.Fatalf("a refused upload was not reported: %q %v", output, err)
	}
	if output, err := shell.run(ctx, "cat >stored; echo stored", upload); err != nil || string(output) != "stored\n" {
		t.Fatalf("the shell did not go on after a refused upload: %q %v", output, err)
	}
	if stored, err := os.ReadFile(filepath.Join(dir, "stored")); err != nil || string(stored) != string(upload) {
		t.Fatal("an upload was stored changed", len(stored), err)
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the shell ran an upload", err)
	}
}

// A client that cannot share a sign-in by itself, as on Windows, must still ask
// for a one-time code once: installing the relay, commands and port forwards all
// use the same session, and nothing signs in again after it is lost.
func TestSharedSessionSignsInOnce(t *testing.T) {
	t.Parallel()
	dir, port, target, read := loopbackSSHD(t)
	trust := filepath.Join(dir, "known_hosts")
	if err := os.WriteFile(trust, []byte("[127.0.0.1]:"+strconv.Itoa(port)+" "+read("host.pub")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	relays := fakeRelay(t, `#!/bin/sh
case "$1" in
-h) ;;
--channels) exec `+posixQuote(executable)+` '-test.run=^TestRemoteChannelsChild$' -- remote-channels-child ;;
esac
`+strings.Repeat("# padding\n", 1<<18))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	connect := func() *OpenSSHTransport {
		t.Helper()
		transport, err := NewOpenSSHTransport(target, c.SSHResolvedConfig{}, trust, "/unused-native-askpass", func(context.Context, SSHQuestion) (string, error) {
			t.Error("a trusted key login asked a question")
			return "", errors.New("unexpected question")
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		transport.unshared = true
		t.Cleanup(transport.Close)
		if err = transport.Start(ctx, relays); err != nil {
			t.Fatal(err)
		}
		return transport
	}
	transport := connect()
	installed := filepath.Join(dir, ".hearth", "remote", "bin", fakeRelayBuild, "hearth-relay")
	first, err := os.Stat(installed)
	if err != nil {
		t.Fatal("the relay was not installed", err)
	}
	for range 3 {
		if output, err := relayCommand(ctx, transport, "echo \"$HOME\"; cat", strings.NewReader("input")); err != nil || string(output) != dir+"\ninput" {
			t.Fatalf("command over the session: %q %v", output, err)
		}
	}
	forward, err := transport.Forward("127.0.0.1", port)
	if err != nil {
		t.Fatal(err)
	}
	banner := make([]byte, 4)
	if _, err = io.ReadFull(forward, banner); err != nil || string(banner) != "SSH-" {
		t.Fatalf("forward over the session: %q %v", banner, err)
	}
	_ = forward.Close()
	signIns := func() int { return strings.Count(read("sshd.log"), "Accepted publickey") }
	if count := signIns(); count != 1 {
		t.Fatalf("expected one sign-in for every channel, got %d", count)
	}
	closed := make(chan struct{})
	transport.OnClose(func() { close(closed) })
	transport.mu.Lock()
	for channel := range transport.children {
		_ = channel.command.Process.Kill()
	}
	transport.mu.Unlock()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("losing the session did not end the connection")
	}
	if _, err = transport.Exec("echo after"); err == nil || signIns() != 1 {
		t.Fatal("a lost connection signed in again", err)
	}
	connect()
	if again, err := os.Stat(installed); err != nil || !os.SameFile(first, again) || signIns() != 2 {
		t.Fatal("a host that has the relay was sent it again", err, signIns())
	}
}
