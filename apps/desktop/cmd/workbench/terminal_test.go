package main

import (
	"errors"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A Terminal on an SSH host comes back by itself after an interruption. One
// whose stream breaks each time it attaches must not keep asking the host, and
// its failure stays for the person to act on until the host is back anew.
func TestBrokenTerminalStreamDoesNotRepeat(t *testing.T) {
	d := &desktop{}
	d.sshAuth.connections = map[string]c.SSHConnectionState{"host": {Status: "connected"}}
	attached := time.Now()
	view := &desktopTerminal{attached: attached, attachEpoch: d.connectionEpoch("host")}
	view.streamBroke(errors.New("unreadable frame"), attached.Add(time.Second))
	if d.terminalReturns("host", view) {
		t.Fatal("a stream that broke at once was attached again")
	}
	d.hostEpochs = map[string]uint64{"host": 1}
	if !d.terminalReturns("host", view) {
		t.Fatal("the Terminal stayed broken after its host came back")
	}
	view.attachEpoch = d.connectionEpoch("host")
	view.streamBroke(errors.New("interrupted"), attached.Add(time.Hour))
	if !d.terminalReturns("host", view) {
		t.Fatal("a Terminal that worked did not return after an interruption")
	}
	d.sshAuth.connections["host"] = c.SSHConnectionState{Status: "connecting"}
	if d.terminalReturns("host", view) {
		t.Fatal("the Terminal asked a host that is away")
	}
}
