package remotecontrol

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// startRelay runs the real relay, which this package cannot import.
var startRelay = sync.OnceValues(func() (string, error) {
	directory, err := os.MkdirTemp("", "hearth-relay")
	if err != nil {
		return "", err
	}
	program := filepath.Join(directory, "relay")
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	if output, err := exec.Command("go", "build", "-o", program, "github.com/JonZhang3/hearth/apps/relay").CombinedOutput(); err != nil {
		return "", errors.New(string(output))
	}
	return program, nil
})

func relayForTest(t *testing.T) string {
	t.Helper()
	program, err := startRelay()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(program)
	command.Env = append(os.Environ(), "HEARTH_RELAY_LISTEN=127.0.0.1:0", "HEARTH_RELAY_MAX_FILE_MB=1")
	output, err := command.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill(); _ = command.Wait() })
	line, err := bufio.NewReader(output).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = io.Copy(io.Discard, output) }()
	_, address, _ := strings.Cut(strings.TrimSpace(line), "address=")
	return "http://" + address
}

// computer is one Service with what it reported.
type computer struct {
	*Service
	changed chan struct{}
	served  chan string
	removed chan string
}

func openComputer(t *testing.T, relay, file, name string) *computer {
	t.Helper()
	return openComputerAt(t, relay, 0, file, name)
}

// openComputerAt also waits for devices in this network at port.
func openComputerAt(t *testing.T, relay string, port int, file, name string) *computer {
	t.Helper()
	result := &computer{changed: make(chan struct{}, 1), served: make(chan string, 8), removed: make(chan string, 8)}
	service, err := Open(Options{
		File: file, Name: name, Relay: func() string { return relay }, Port: func() int { return port },
		// An echo stands in for the Runtime.
		Serve: func(device, _ string, connection io.ReadWriteCloser, maxFileBytes int64) {
			if port == 0 && maxFileBytes != 1<<20 {
				t.Errorf("the relay's limit arrived as %d", maxFileBytes)
			}
			result.served <- device
			_, _ = io.Copy(connection, connection)
		},
		Removed: func(device string) { result.removed <- device },
		Changed: func() {
			select {
			case result.changed <- struct{}{}:
			default:
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	result.Service = service
	t.Cleanup(service.Close)
	return result
}

// until waits for a state that fits.
func (p *computer) until(t *testing.T, what string, fits func(c.RemoteControlState) bool) c.RemoteControlState {
	t.Helper()
	deadline := time.After(20 * time.Second)
	for {
		if state := p.State(); fits(state) {
			return state
		}
		select {
		case <-p.changed:
		case <-time.After(50 * time.Millisecond):
		case <-deadline:
			t.Fatalf("waited for %s: %+v", what, p.State())
		}
	}
}

// untilRelay waits until the relay knows the computer.
func (p *computer) untilRelay(t *testing.T) {
	t.Helper()
	p.until(t, "the relay", func(c.RemoteControlState) bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.relay != nil
	})
}

func code(err error) string {
	var failure *c.RuntimeError
	if errors.As(err, &failure) {
		return failure.Code
	}
	return ""
}

func on(value bool) c.RemoteControlUpdate { return c.RemoteControlUpdate{Enabled: &value} }

type joinResult struct {
	joined *Joined
	err    error
}

func join(from *computer, code string) <-chan joinResult {
	result := make(chan joinResult, 1)
	go func() {
		joined, err := from.Join(context.Background(), code, "")
		result <- joinResult{joined, err}
	}()
	return result
}

// pairComputers lets laptop control studio.
func pairComputers(t *testing.T, laptop, studio *computer) *Joined {
	t.Helper()
	if err := studio.StartPairing(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	result := join(laptop, studio.State().Pairing.Code)
	asked := studio.until(t, "the device", func(state c.RemoteControlState) bool { return state.Pairing != nil && state.Pairing.Number != "" })
	shown := laptop.until(t, "the number", func(state c.RemoteControlState) bool { return state.Joining != nil && state.Joining.Number != "" })
	if asked.Pairing.Number != shown.Joining.Number || asked.Pairing.Device != "Laptop" || shown.Joining.Computer != "Studio" {
		t.Fatalf("the computers show %+v and %+v", asked.Pairing, shown.Joining)
	}
	if err := studio.Answer(c.RemoteControlAnswer{Allow: true, Number: "nothing"}); code(err) != "REMOTE_CONTROL_PAIRING_ENDED" {
		t.Fatalf("an answer about another device counted: %v", err)
	}
	if err := studio.Answer(c.RemoteControlAnswer{Allow: true, Number: asked.Pairing.Number}); err != nil {
		t.Fatal(err)
	}
	done := <-result
	if done.err != nil {
		t.Fatal(done.err)
	}
	studio.until(t, "the end of the pairing", func(state c.RemoteControlState) bool { return state.Pairing == nil })
	return done.joined
}

func TestPairControlAndRemove(t *testing.T) {
	relay := relayForTest(t)
	files := t.TempDir()
	studioFile := filepath.Join(files, "studio.json")
	laptop, studio := openComputer(t, relay, filepath.Join(files, "laptop.json"), "Laptop"), openComputer(t, relay, studioFile, "Studio")
	if err := studio.StartPairing(t.Context(), false); code(err) != "REMOTE_CONTROL_OFF" {
		t.Fatalf("paired while it is off: %v", err)
	}
	if err := studio.Update(on(true)); err != nil {
		t.Fatal(err)
	}
	studio.untilRelay(t)
	joined := pairComputers(t, laptop, studio)
	if joined.Name != "Studio" || joined.Relay != relay {
		t.Fatalf("joined %+v", joined)
	}
	if info, err := os.Stat(studioFile); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("others can read the key: %v, %v", info, err)
	}

	connect := func() io.ReadWriteCloser {
		t.Helper()
		connection, err := laptop.Dial(t.Context(), joined.PairedComputer)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := connection.Write([]byte("hello")); err != nil {
			t.Fatal(err)
		}
		answer := make([]byte, 5)
		if _, err := io.ReadFull(connection, answer); err != nil || string(answer) != "hello" {
			t.Fatalf("answer %q: %v", answer, err)
		}
		return connection
	}
	connection := connect()
	device := <-studio.served
	if state := studio.State(); len(state.Devices) != 1 || !state.Devices[0].Connected || state.Devices[0].ID != device || state.Devices[0].Name != "Laptop" {
		t.Fatalf("devices: %+v", state.Devices)
	}
	if laptop.LastReached(joined.Key) == "" {
		t.Fatal("the laptop does not remember when it was connected")
	}

	// A stranger who knows the address, but was never paired.
	stranger := openComputer(t, relay, filepath.Join(files, "stranger.json"), "Stranger")
	if _, err := stranger.Dial(t.Context(), joined.PairedComputer); code(err) != "REMOTE_CONTROL_NOT_PAIRED" {
		t.Fatalf("a stranger got %v", err)
	}

	// Turning the switch off ends the connection, and on lets the device back in.
	if err := studio.Update(on(false)); err != nil {
		t.Fatal(err)
	}
	if _, err := connection.Read(make([]byte, 1)); err == nil {
		t.Fatal("the connection goes on after the switch was turned off")
	}
	if _, err := laptop.Dial(t.Context(), joined.PairedComputer); code(err) != "REMOTE_COMPUTER_OFFLINE" {
		t.Fatalf("connected while it is off: %v", err)
	}
	studio.Close()
	studio = openComputer(t, relay, studioFile, "Other")
	if state := studio.State(); state.Enabled || len(state.Devices) != 1 || state.Name != "Studio" {
		t.Fatalf("after a restart: %+v", state)
	}
	if err := studio.Update(on(true)); err != nil {
		t.Fatal(err)
	}
	studio.untilRelay(t)
	connection = connect()

	// Removing the device takes effect at once.
	if err := studio.Remove(device); err != nil {
		t.Fatal(err)
	}
	if _, err := connection.Read(make([]byte, 1)); err == nil {
		t.Fatal("the connection goes on after the device was removed")
	}
	if got := <-studio.removed; got != device {
		t.Fatalf("removed %q", got)
	}
	if _, err := laptop.Dial(t.Context(), joined.PairedComputer); code(err) != "REMOTE_CONTROL_NOT_PAIRED" {
		t.Fatalf("a removed device got %v", err)
	}
}

func TestPairingCodeWorksOnce(t *testing.T) {
	// A Hearth that runs on this computer could answer otherwise.
	ownSearches(t)
	relay := relayForTest(t)
	files := t.TempDir()
	laptop, studio := openComputer(t, relay, filepath.Join(files, "laptop.json"), "Laptop"), openComputer(t, relay, filepath.Join(files, "studio.json"), "Studio")
	if err := studio.Update(on(true)); err != nil {
		t.Fatal(err)
	}
	studio.untilRelay(t)
	if err := studio.StartPairing(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	used := studio.State().Pairing.Code
	result := join(laptop, used)
	asked := studio.until(t, "the device", func(state c.RemoteControlState) bool { return state.Pairing != nil && state.Pairing.Number != "" })
	// Somebody else with the same code, while the first device waits.
	if _, err := openComputer(t, relay, filepath.Join(files, "other.json"), "Other").Join(t.Context(), used, ""); code(err) != "REMOTE_CONTROL_NOT_FOUND" {
		t.Fatalf("a used code gave %v", err)
	}
	if err := studio.Answer(c.RemoteControlAnswer{Allow: false, Number: asked.Pairing.Number}); err != nil {
		t.Fatal(err)
	}
	if done := <-result; code(done.err) != "REMOTE_CONTROL_REFUSED" {
		t.Fatalf("a refused device got %v", done.err)
	}
	if state := studio.State(); len(state.Devices) != 0 {
		t.Fatalf("a refused device was saved: %+v", state.Devices)
	}

	// A canceled code no longer works.
	if err := studio.StartPairing(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	canceled := studio.State().Pairing.Code
	studio.CancelPairing()
	for deadline := time.Now().Add(10 * time.Second); ; {
		_, err := laptop.Join(t.Context(), canceled, "")
		if code(err) == "REMOTE_CONTROL_NOT_FOUND" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("a canceled code gave %v", err)
		}
	}
	if _, err := laptop.Join(t.Context(), "AAAA", ""); code(err) != "REMOTE_CONTROL_CODE_INVALID" {
		t.Fatalf("half a code gave %v", err)
	}

	// The device gives up while the user there has not decided.
	if err := studio.StartPairing(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	result = join(laptop, studio.State().Pairing.Code)
	studio.until(t, "the device", func(state c.RemoteControlState) bool { return state.Pairing != nil && state.Pairing.Number != "" })
	laptop.until(t, "the number", func(state c.RemoteControlState) bool { return state.Joining != nil && state.Joining.Number != "" })
	laptop.CancelJoin()
	if done := <-result; !errors.Is(done.err, context.Canceled) {
		t.Fatalf("a canceled join gave %v", done.err)
	}
	studio.until(t, "the end of the pairing", func(state c.RemoteControlState) bool { return state.Pairing == nil })
}

// The computer comes back by itself after the relay was gone.
func TestRelayComesBack(t *testing.T) {
	target, err := url.Parse(relayForTest(t))
	if err != nil {
		t.Fatal(err)
	}
	proxy := httptest.NewServer(httputil.NewSingleHostReverseProxy(target))
	t.Cleanup(proxy.Close)
	delays := retryDelays
	retryDelays = []time.Duration{10 * time.Millisecond}
	files := t.TempDir()
	studio := openComputer(t, proxy.URL, filepath.Join(files, "studio.json"), "Studio")
	t.Cleanup(func() { studio.Close(); retryDelays = delays })
	if err := studio.Update(on(true)); err != nil {
		t.Fatal(err)
	}
	studio.untilRelay(t)
	studio.mu.Lock()
	relay := studio.relay
	studio.mu.Unlock()
	_ = relay.CloseNow()
	studio.until(t, "another connection", func(state c.RemoteControlState) bool {
		studio.mu.Lock()
		defer studio.mu.Unlock()
		return studio.relay != nil && studio.relay != relay
	})
}

func TestDamagedFileIsKept(t *testing.T) {
	file := filepath.Join(t.TempDir(), "studio.json")
	if err := os.WriteFile(file, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(Options{File: file}); err == nil {
		t.Fatal("a damaged file was replaced")
	}
	if raw, err := os.ReadFile(file); err != nil || !slices.Equal(raw, []byte("{")) {
		t.Fatalf("the file changed: %q, %v", raw, err)
	}
}
