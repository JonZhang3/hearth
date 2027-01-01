package main

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/internal/relaylink"
	"github.com/coder/websocket"
)

// A relay that could read what it carries would need these packages.
func TestRelayCannotReadWhatItCarries(t *testing.T) {
	output, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range strings.Fields(string(output)) {
		if strings.HasSuffix(name, "internal/devicelink") || strings.Contains(name, "flynn/noise") || strings.Contains(name, "hearth/apps/") && !strings.HasSuffix(name, "apps/relay") {
			t.Errorf("the relay imports %s", name)
		}
	}
}

func startRelay(t *testing.T, options options) (string, context.Context) {
	t.Helper()
	server := httptest.NewServer(newRelay(options).handler())
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return server.URL, ctx
}

func waitAsHost(t *testing.T, ctx context.Context, address, token string) *websocket.Conn {
	t.Helper()
	host, err := relaylink.Dial(ctx, address, relaylink.HostPath, token)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.CloseNow() })
	ready, err := relaylink.Receive(ctx, host)
	if err != nil || ready.Kind != relaylink.KindReady || ready.MaxFileBytes != 5 {
		t.Fatalf("first message: %+v, %v", ready, err)
	}
	return host
}

// take accepts the next device as the computer behind host.
func take(t *testing.T, ctx context.Context, address string, host *websocket.Conn, pairing bool) *websocket.Conn {
	t.Helper()
	message, err := relaylink.Receive(ctx, host)
	if err != nil || message.Kind != relaylink.KindConnection || message.Pairing != pairing {
		t.Fatalf("message about a device: %+v, %v", message, err)
	}
	connection, err := relaylink.Dial(ctx, address, relaylink.AcceptPath+message.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.CloseNow() })
	if _, err := relaylink.Dial(ctx, address, relaylink.AcceptPath+message.ID, ""); !errors.Is(err, relaylink.ErrOffline) {
		t.Fatalf("a device was taken twice: %v", err)
	}
	return connection
}

func exchange(t *testing.T, ctx context.Context, from, to *websocket.Conn) {
	t.Helper()
	sent := bytes.Repeat([]byte{7}, relaylink.MaxMessage)
	if err := from.Write(ctx, websocket.MessageBinary, sent); err != nil {
		t.Fatal(err)
	}
	if kind, got, err := to.Read(ctx); err != nil || kind != websocket.MessageBinary || !bytes.Equal(got, sent) {
		t.Fatalf("carried %d bytes: %v", len(got), err)
	}
}

const token = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"

func TestRelayJoinsDevices(t *testing.T) {
	address, ctx := startRelay(t, options{maxFileBytes: 5})
	computer := relaylink.Address(token)
	if online, err := relaylink.Online(ctx, address, computer); online || err != nil {
		t.Fatalf("online before it came: %v, %v", online, err)
	}
	if _, err := relaylink.Dial(ctx, address, relaylink.ConnectPath+computer, ""); !errors.Is(err, relaylink.ErrOffline) {
		t.Fatalf("connected to nobody: %v", err)
	}
	host := waitAsHost(t, ctx, address, token)
	if online, err := relaylink.Online(ctx, address, computer); !online || err != nil {
		t.Fatalf("not online: %v, %v", online, err)
	}
	device, err := relaylink.Dial(ctx, address, relaylink.ConnectPath+computer, "")
	if err != nil {
		t.Fatal(err)
	}
	taken := take(t, ctx, address, host, false)
	exchange(t, ctx, device, taken)
	exchange(t, ctx, taken, device)
	// The end of one side is the end of the other.
	_ = device.Close(websocket.StatusNormalClosure, "")
	if _, _, err := taken.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("the other side goes on: %v", err)
	}
	_ = host.CloseNow()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if online, _ := relaylink.Online(ctx, address, computer); !online {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the computer stays online after it left")
		}
	}
}

func TestRoomOpensForOneDevice(t *testing.T) {
	address, ctx := startRelay(t, options{maxFileBytes: 5})
	host := waitAsHost(t, ctx, address, token)
	room := strings.Repeat("ab", 16)
	open := func(from *websocket.Conn, name string) string {
		t.Helper()
		if err := relaylink.Send(ctx, from, relaylink.Message{Kind: relaylink.KindRoom, Room: name}); err != nil {
			t.Fatal(err)
		}
		answer, err := relaylink.Receive(ctx, from)
		if err != nil || answer.Kind != relaylink.KindRoom || answer.Room != name {
			t.Fatalf("answer about a room: %+v, %v", answer, err)
		}
		return answer.Error
	}
	if refusal := open(host, room); refusal != "" {
		t.Fatal(refusal)
	}
	other := waitAsHost(t, ctx, address, strings.Repeat("0", 64))
	if open(other, room) == "" {
		t.Fatal("another computer took over an open room")
	}
	device, err := relaylink.Dial(ctx, address, relaylink.PairPath+room, "")
	if err != nil {
		t.Fatal(err)
	}
	taken := take(t, ctx, address, host, true)
	exchange(t, ctx, device, taken)
	if _, err := relaylink.Dial(ctx, address, relaylink.PairPath+room, ""); !errors.Is(err, relaylink.ErrOffline) {
		t.Fatalf("a room opened twice: %v", err)
	}
	if refusal := open(host, room); refusal != "" {
		t.Fatal(refusal)
	}
	open(host, "")
	if _, err := relaylink.Dial(ctx, address, relaylink.PairPath+room, ""); !errors.Is(err, relaylink.ErrOffline) {
		t.Fatalf("a closed room opened: %v", err)
	}
}

func TestComputerComesBack(t *testing.T) {
	address, ctx := startRelay(t, options{maxFileBytes: 5})
	first := waitAsHost(t, ctx, address, token)
	second := waitAsHost(t, ctx, address, token)
	if _, err := relaylink.Receive(ctx, first); err == nil {
		t.Fatal("the earlier connection goes on")
	}
	device, err := relaylink.Dial(ctx, address, relaylink.ConnectPath+relaylink.Address(token), "")
	if err != nil {
		t.Fatal(err)
	}
	exchange(t, ctx, device, take(t, ctx, address, second, false))
}

func TestLimits(t *testing.T) {
	attempts := newCounter(2)
	now := time.Now().Truncate(time.Minute)
	for i, want := range []bool{true, true, false} {
		if attempts.allow("a", now) != want {
			t.Fatalf("attempt %d", i)
		}
	}
	if !attempts.allow("b", now) || !attempts.allow("a", now.Add(time.Minute)) {
		t.Fatal("others or the next minute are limited too")
	}
	speed := &pace{perSecond: 1000}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // So waiting shows as an error.
	if speed.wait(ctx, 1000, now) != nil {
		t.Fatal("what a second allows had to wait")
	}
	if speed.wait(ctx, 1000, now) == nil {
		t.Fatal("more than that did not wait")
	}
	if speed.wait(ctx, 500, now.Add(time.Minute)) != nil {
		t.Fatal("a quiet connection had to wait")
	}
	// A sender is told to come back later.
	address, ctx := startRelay(t, options{})
	for range pairingsPerMinute {
		_, _ = relaylink.Dial(ctx, address, relaylink.PairPath+strings.Repeat("ab", 16), "")
	}
	if _, err := relaylink.Dial(ctx, address, relaylink.PairPath+strings.Repeat("ab", 16), ""); err == nil || errors.Is(err, relaylink.ErrOffline) {
		t.Fatalf("pairing codes can be tried without end: %v", err)
	}
}

func TestParseRelay(t *testing.T) {
	for address, want := range map[string]bool{
		"https://relay.example.com": true, "https://example.com/relay/": true, "http://127.0.0.1:7482": true, "http://localhost:1": true,
		"http://relay.example.com": false, "relay.example.com": false, "": false, "https://a@example.com": false, "https://example.com?x": false,
	} {
		if _, err := relaylink.ParseRelay(address); (err == nil) != want {
			t.Errorf("%q: %v", address, err)
		}
	}
}
