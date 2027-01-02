package remotecontrol

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/shared/devicelink"
	"github.com/JonZhang3/hearth/shared/nearby"
	"github.com/JonZhang3/hearth/shared/relaylink"
)

func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	return listener.Addr().(*net.TCPAddr).Port
}

// ownSearches keeps the searches of a test away from others.
func ownSearches(t *testing.T) {
	t.Helper()
	before := searchPort
	searchPort = freePort(t)
	t.Cleanup(func() { searchPort = before })
}

// waiting opens a computer that takes devices of this network.
func waiting(t *testing.T, relay string, port int, file, name string) *computer {
	t.Helper()
	result := openComputerAt(t, relay, port, file, name)
	if err := result.Update(on(true)); err != nil {
		t.Fatal(err)
	}
	result.until(t, "the port", func(c.RemoteControlState) bool {
		result.mu.Lock()
		defer result.mu.Unlock()
		return result.port != 0
	})
	return result
}

func echo(t *testing.T, connection io.ReadWriter) {
	t.Helper()
	if _, err := connection.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	answer := make([]byte, 5)
	if _, err := io.ReadFull(connection, answer); err != nil || string(answer) != "hello" {
		t.Fatalf("answer %q: %v", answer, err)
	}
}

// Without any relay, a code is enough to find the other computer, also after it
// moved to another port.
func TestPairInTheSameNetwork(t *testing.T) {
	ownSearches(t)
	files := t.TempDir()
	studioFile := filepath.Join(files, "studio.json")
	laptop, studio := openComputerAt(t, "", 0, filepath.Join(files, "laptop.json"), "Laptop"), waiting(t, "", freePort(t), studioFile, "Studio")
	// A third computer in the network is no obstacle, even if it shows a code too.
	other := waiting(t, "", freePort(t), filepath.Join(files, "other.json"), "Other")
	if err := other.StartPairing(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	joined := pairComputers(t, laptop, studio)
	if joined.Name != "Studio" || joined.Relay != "" {
		t.Fatalf("joined %+v", joined)
	}
	if state := other.State(); state.Pairing == nil || state.Pairing.Ended || state.Pairing.Number != "" {
		t.Fatalf("the code of the third computer was used up: %+v", state.Pairing)
	}
	connection, err := laptop.Dial(t.Context(), joined.PairedComputer)
	if err != nil {
		t.Fatal(err)
	}
	echo(t, connection)
	device := <-studio.served
	if !laptop.Online(t.Context(), joined.PairedComputer) {
		t.Fatal("the connected computer is not online")
	}

	stranger := openComputerAt(t, "", 0, filepath.Join(files, "stranger.json"), "Stranger")
	if _, err := stranger.Dial(t.Context(), joined.PairedComputer); code(err) != "REMOTE_CONTROL_NOT_PAIRED" {
		t.Fatalf("a stranger got %v", err)
	}

	if err := studio.Update(on(false)); err != nil {
		t.Fatal(err)
	}
	if _, err := connection.Read(make([]byte, 1)); err == nil {
		t.Fatal("the connection goes on after the switch was turned off")
	}
	if _, err := laptop.Dial(t.Context(), joined.PairedComputer); code(err) != "REMOTE_COMPUTER_OFFLINE" {
		t.Fatalf("connected while it is off: %v", err)
	}
	if laptop.Online(t.Context(), joined.PairedComputer) {
		t.Fatal("online while it is off")
	}
	studio.Close()

	studio = waiting(t, "", freePort(t), studioFile, "Studio")
	if connection, err = laptop.Dial(t.Context(), joined.PairedComputer); err != nil {
		t.Fatalf("it was not found at its new port: %v", err)
	}
	echo(t, connection)
	if err := studio.Remove(device); err != nil {
		t.Fatal(err)
	}
	if _, err := connection.Read(make([]byte, 1)); err == nil {
		t.Fatal("the connection goes on after the device was removed")
	}
	if _, err := laptop.Dial(t.Context(), joined.PairedComputer); code(err) != "REMOTE_CONTROL_NOT_PAIRED" {
		t.Fatalf("a removed device got %v", err)
	}
}

// Where a network hides the computers from each other, a typed address helps.
func TestTypedAddress(t *testing.T) {
	ownSearches(t)
	files, port := t.TempDir(), freePort(t)
	studio := waiting(t, "", port, filepath.Join(files, "studio.json"), "Studio")
	searchPort = freePort(t) // Nobody listens there.
	laptop := openComputerAt(t, "", 0, filepath.Join(files, "laptop.json"), "Laptop")
	if err := studio.StartPairing(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	shown := studio.State().Pairing.Code
	if _, err := laptop.Join(t.Context(), shown, ""); code(err) != "REMOTE_CONTROL_NOT_FOUND" {
		t.Fatalf("a hidden computer gave %v", err)
	}
	address := "127.0.0.1:" + strconv.Itoa(port)
	if _, err := laptop.Join(t.Context(), "AAAAAAAA", address); code(err) != "REMOTE_CONTROL_CODE_INVALID" {
		t.Fatalf("a wrong code gave %v", err)
	}
	for _, wrong := range []string{"127.0.0.1:1", "192.0.2.1", "http://x/", "::"} {
		if _, err := laptop.Join(t.Context(), shown, wrong); code(err) != "REMOTE_CONTROL_NOT_FOUND" {
			t.Fatalf("%s gave %v", wrong, err)
		}
	}
	result := make(chan joinResult, 1)
	go func() {
		joined, err := laptop.Join(context.Background(), shown, address)
		result <- joinResult{joined, err}
	}()
	asked := studio.until(t, "the device", func(state c.RemoteControlState) bool { return state.Pairing != nil && state.Pairing.Number != "" })
	if err := studio.Answer(c.RemoteControlAnswer{Allow: true, Number: asked.Pairing.Number}); err != nil {
		t.Fatal(err)
	}
	done := <-result
	if done.err != nil {
		t.Fatal(done.err)
	}
	connection, err := laptop.Dial(t.Context(), done.joined.PairedComputer)
	if err != nil {
		t.Fatalf("the address was not remembered: %v", err)
	}
	echo(t, connection)
}

// Codes cannot be tried out.
func TestWrongCodesEndThePairing(t *testing.T) {
	ownSearches(t)
	port := freePort(t)
	studio := waiting(t, "", port, filepath.Join(t.TempDir(), "studio.json"), "Studio")
	if err := studio.StartPairing(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	for range maxWrongCodes {
		if _, err := nearby.Dial(t.Context(), "127.0.0.1:"+strconv.Itoa(port), relaylink.PairPath+"wrong"); err == nil {
			t.Fatal("a wrong room was opened")
		}
	}
	if state := studio.State(); state.Pairing == nil || !state.Pairing.Ended {
		t.Fatalf("the code still works: %+v", state.Pairing)
	}
}

// The same pairing works in the network and, from elsewhere, through the relay.
func TestRelayTakesOver(t *testing.T) {
	ownSearches(t)
	relay, files, port := relayForTest(t), t.TempDir(), freePort(t)
	studioFile := filepath.Join(files, "studio.json")
	laptop, studio := openComputerAt(t, relay, 0, filepath.Join(files, "laptop.json"), "Laptop"), waiting(t, relay, port, studioFile, "Studio")
	studio.untilRelay(t)
	joined := pairComputers(t, laptop, studio)
	connection, err := laptop.Dial(t.Context(), joined.PairedComputer)
	if err != nil {
		t.Fatal(err)
	}
	echo(t, connection)
	laptop.mu.Lock()
	known := laptop.saved.Addresses[joined.Key]
	laptop.mu.Unlock()
	if !slices.ContainsFunc(known, func(address string) bool { return netip.MustParseAddrPort(address).Port() == uint16(port) }) {
		t.Fatalf("the relay was used in the same network: %v", known)
	}
	studio.Close()

	studio = openComputerAt(t, relay, 0, studioFile, "Studio") // As if it were elsewhere.
	studio.untilRelay(t)
	if connection, err = laptop.Dial(t.Context(), joined.PairedComputer); err != nil {
		t.Fatal(err)
	}
	echo(t, connection)
	if !laptop.Online(t.Context(), joined.PairedComputer) {
		t.Fatal("it is not online through the relay")
	}
}

// A page in a browser of the network gets nowhere.
func TestPagesCannotConnect(t *testing.T) {
	ownSearches(t)
	port := freePort(t)
	studio := waiting(t, "", port, filepath.Join(t.TempDir(), "studio.json"), "Studio")
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(port)+relaylink.ConnectPath+relaylink.Address(studio.token), nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"Connection": "Upgrade", "Upgrade": "websocket", "Sec-WebSocket-Version": "13", "Sec-WebSocket-Key": "AAAAAAAAAAAAAAAAAAAAAA==", "Origin": "https://example.com"} {
		request.Header.Set(name, value)
	}
	response, err := http.DefaultTransport.RoundTrip(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("a page got %s", response.Status)
	}
}

func TestShownAddress(t *testing.T) {
	if got := shownAddress("192.168.1.8:7483"); got != "192.168.1.8" {
		t.Error(got)
	}
}

// A QR code leads to the computer by itself, proves which one it is and still
// needs the user's yes. Only the code that is shown works.
func TestScannedCode(t *testing.T) {
	ownSearches(t)
	port := freePort(t)
	studio := waiting(t, "", port, filepath.Join(t.TempDir(), "studio.json"), "Studio")
	if err := studio.StartPairing(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	typed := studio.State().Pairing.Code
	if err := studio.StartPairing(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	shown := studio.State().Pairing
	invitation, err := devicelink.ParseInvitation(shown.QR)
	if err != nil || shown.Code != "" || invitation.Relay != "" {
		t.Fatalf("shown %+v, read %+v: %v", shown, invitation, err)
	}
	// The machine of a test may have no address in a private network.
	own := ownAddresses(uint16(port))
	if own = own[:min(len(own), 3)]; !slices.Equal(own, invitation.Addresses) {
		t.Fatalf("it leads to %v instead of %v", invitation.Addresses, own)
	}
	address := "127.0.0.1:" + strconv.Itoa(port)
	if _, err := nearby.Dial(t.Context(), address, relaylink.PairPath+devicelink.Room(typed)); err == nil {
		t.Fatal("the earlier code still works")
	}
	link, err := nearby.Dial(t.Context(), address, relaylink.PairPath+devicelink.Room(invitation.Secret))
	if err != nil {
		t.Fatal(err)
	}
	phone, err := devicelink.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	pairing, err := devicelink.Pair(messages{link}, phone, invitation.Secret, devicelink.Greeting{Name: "Phone", Kind: devicelink.KindPhone}, false)
	if err != nil {
		t.Fatal(err)
	}
	if pairing.Key.Fingerprint() != invitation.Fingerprint {
		t.Fatal("the QR code names another computer")
	}
	asked := studio.until(t, "the phone", func(state c.RemoteControlState) bool { return state.Pairing != nil && state.Pairing.Number != "" })
	if asked.Pairing.Device != "Phone" || asked.Pairing.QR == "" || len(asked.Devices) != 0 {
		t.Fatalf("before the user answered: %+v", asked)
	}
	// Whoever else saw the QR code comes too late.
	if _, err := nearby.Dial(t.Context(), address, relaylink.PairPath+devicelink.Room(invitation.Secret)); err == nil {
		t.Fatal("the code works twice")
	}
	if err := studio.Answer(c.RemoteControlAnswer{Allow: true, Number: asked.Pairing.Number}); err != nil {
		t.Fatal(err)
	}
	if _, allowed, err := pairing.Wait(); err != nil || !allowed {
		t.Fatalf("allowed %v: %v", allowed, err)
	}
	if devices := studio.State().Devices; len(devices) != 1 || devices[0].Name != "Phone" {
		t.Fatalf("devices: %+v", devices)
	}
}
