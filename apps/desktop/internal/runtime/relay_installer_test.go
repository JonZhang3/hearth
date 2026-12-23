//go:build !windows

package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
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
