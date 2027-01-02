package runtimeclient

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// Two Runtimes meet through the real relay, which goes away for a while.
func TestPairedComputersThroughTheRelay(t *testing.T) {
	relayProgram := buildProgram(t, "./apps/relay")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	startRelay := func() (stop func()) {
		t.Helper()
		relay := exec.Command(relayProgram)
		relay.Env = append(os.Environ(), "HEARTH_RELAY_LISTEN="+address)
		if err := relay.Start(); err != nil {
			t.Fatal(err)
		}
		return func() { _ = relay.Process.Kill(); _ = relay.Wait() }
	}
	stopRelay := startRelay()
	defer func() { stopRelay() }()
	// Port 0 leaves only the relay.
	testPairedComputers(t, "relay = \"http://"+address+"\"\nport = 0\n", func(_ context.Context, _ *Client, away bool) {
		if away {
			stopRelay()
		} else {
			stopRelay = startRelay()
		}
	})
}

// Two Runtimes meet in their network without a relay, and the switch that allows
// it is turned off for a while.
func TestPairedComputersInOneNetwork(t *testing.T) {
	testPairedComputers(t, "relay = \"\"\n", func(ctx context.Context, studio *Client, away bool) {
		enabled := !away
		if _, err := studio.UpdateRemoteControl(ctx, c.RemoteControlUpdate{Enabled: &enabled}); err != nil {
			t.Fatal(err)
		}
	})
}

// testPairedComputers pairs two Runtimes with config. One uses a folder of the
// other, finds it again after interrupt, and loses it when removed.
func testPairedComputers(t *testing.T, config string, interrupt func(ctx context.Context, studio *Client, away bool)) {
	executable := buildRuntime(t)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()

	open := func(name string) *Client {
		t.Helper()
		data := t.TempDir()
		if err := os.WriteFile(filepath.Join(data, "config.toml"), []byte("[remote_control]\n"+config), 0o600); err != nil {
			t.Fatal(err)
		}
		client, err := Connect(Options{Executable: executable, DataRoot: data})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(client.Close)
		if _, err := client.UpdateRemoteControl(ctx, c.RemoteControlUpdate{Name: &name}); err != nil {
			t.Fatal(err)
		}
		return client
	}
	laptop, studio := open("Laptop"), open("Studio")
	// eventually waits until done holds.
	eventually := func(what string, done func() bool) {
		t.Helper()
		for !done() {
			select {
			case <-ctx.Done():
				t.Fatal("never happened: ", what)
			case <-time.After(50 * time.Millisecond):
			}
		}
	}

	if _, err := studio.StartPairing(ctx, false); err == nil {
		t.Fatal("paired although remote control is off")
	}
	enabled := true
	if _, err := studio.UpdateRemoteControl(ctx, c.RemoteControlUpdate{Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	state, err := studio.StartPairing(ctx, false)
	if err != nil || state.Pairing == nil {
		t.Fatal(state.Pairing, err)
	}
	type joined struct {
		target *c.SSHTarget
		err    error
	}
	join := make(chan joined, 1)
	go func() {
		target, err := laptop.JoinComputer(ctx, state.Pairing.Code, state.Pairing.Address)
		join <- joined{target, err}
	}()
	eventually("the number on both sides", func() bool {
		there, err := studio.RemoteControl(ctx)
		if err != nil {
			t.Fatal(err)
		}
		here, err := laptop.RemoteControl(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if there.Pairing == nil || there.Pairing.Number == "" || here.Joining == nil || here.Joining.Number == "" {
			return false
		}
		if there.Pairing.Number != here.Joining.Number || there.Pairing.Device != "Laptop" || here.Joining.Computer != "Studio" {
			t.Fatalf("%+v, %+v", there.Pairing, here.Joining)
		}
		state = there
		return true
	})
	if err := studio.AnswerPairing(ctx, true, state.Pairing.Number); err != nil {
		t.Fatal(err)
	}
	pair := <-join
	if pair.err != nil {
		t.Fatal(pair.err)
	}

	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "hello.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	input, _ := json.Marshal(c.ProjectAddInput{Path: folder, Mode: "folder"})
	added, err := laptop.AddRemoteProject(ctx, c.RemoteProjectAddInput{
		ConnectionProfileID: pair.target.ID, OperationID: uuid.NewString(), Source: c.RemoteProjectAddSource{Kind: "existing", Input: input},
	})
	if err != nil {
		t.Fatal(err)
	}
	worktree := added.Project.Worktrees[0].ID
	list := func() error {
		limited, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		entries, err := laptop.ListDirectory(limited, worktree, "")
		if err == nil && (len(entries) != 1 || entries[0].Name != "hello.txt") {
			t.Fatalf("%+v", entries)
		}
		return err
	}
	if err := list(); err != nil {
		t.Fatal(err)
	}

	interrupt(ctx, studio, true)
	eventually("the lost connection", func() bool { return list() != nil })
	interrupt(ctx, studio, false)
	eventually("the connection after the interruption", func() bool { return list() == nil })

	state, err = studio.RemoteControl(ctx)
	if err != nil || len(state.Devices) != 1 || !state.Devices[0].Connected {
		t.Fatalf("%+v %v", state.Devices, err)
	}
	if err := studio.RemoveDevice(ctx, state.Devices[0].ID); err != nil {
		t.Fatal(err)
	}
	eventually("the end of the access", func() bool { return list() != nil })
	if _, err := laptop.ConnectSSH(ctx, pair.target.ID); err == nil {
		t.Fatal("a removed device connected again")
	}
}
