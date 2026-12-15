package main

import (
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A command's ports are offered only for the run that listens on them: once
// it ends, another server may take the port, and opening it from the next run
// would reach that server.
func TestCommandPortsDoNotOutliveTheirRun(t *testing.T) {
	t.Parallel()
	d := &desktop{}
	run := func(state, started string) {
		d.acceptCommandRun(c.ScriptRun{WorktreeID: "w", ScriptID: "dev", State: state, StartedAt: started})
	}
	read := []c.ScriptRunPorts{{ScriptID: "dev", Ports: []c.ListeningPort{{Port: 5173, Host: "localhost"}}}}
	shown := func() int { return len(d.commandRuns.ports["w"]["dev"]) }
	run("running", "1")
	d.commandRuns.acceptPorts("w", map[string]string{"dev": "1"}, read)
	run("running", "1")
	if shown() != 1 {
		t.Fatal("a running command lost its port")
	}
	run("running", "2")
	if shown() != 0 {
		t.Fatal("a restarted command offered its previous run's port")
	}
	// A read that began before the restart ends after it.
	d.commandRuns.acceptPorts("w", map[string]string{"dev": "1"}, read)
	if shown() != 0 {
		t.Fatal("a late read gave the new run its previous run's port")
	}
	d.commandRuns.acceptPorts("w", map[string]string{"dev": "2"}, read)
	run("exited", "2")
	if shown() != 0 {
		t.Fatal("an ended command still offered its port")
	}
}
