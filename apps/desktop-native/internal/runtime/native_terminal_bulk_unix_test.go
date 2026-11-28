//go:build darwin || linux

package runtime

import (
	"context"
	"io"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/processes"
)

func TestTerminalRetirementKeepsASurvivingJobInAnotherProcessGroup(t *testing.T) {
	t.Parallel()
	switch os.Args[len(os.Args)-1] {
	case "pty-session-leader":
		job := exec.Command(os.Args[0], "-test.run=^TestTerminalRetirementKeepsASurvivingJobInAnotherProcessGroup$", "--", "pty-session-job")
		job.Stdin = os.Stdin
		job.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := job.Start(); err != nil {
			os.Exit(2)
		}
		os.Exit(0)
	case "pty-session-job":
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}

	gate, release, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = release.Close()
		_ = gate.Close()
	}()
	leader := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestTerminalRetirementKeepsASurvivingJobInAnotherProcessGroup$", "--", "pty-session-leader")
	leader.Stdin = gate
	leader.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := leader.Run(); err != nil {
		t.Fatal(err)
	}
	shellDone := make(chan struct{})
	close(shellDone)
	pending := &terminalRetirement{exits: []terminalExit{{done: shellDone, session: processes.TerminalSession(leader.Process.Pid), live: true}}}
	targets := map[nativeTerminalKey]*terminalRetirement{{tab: "terminal"}: pending}
	if active := waitForTerminalRetirements(t.Context(), targets); active == nil || !active[leader.Process.Pid] {
		t.Fatalf("the remaining job was not observed: %v", active)
	} else if _, confirmed := pending.confirmed(active); confirmed {
		t.Fatal("the session was confirmed closed while its job still held the gate")
	}
	tasks, err := processes.InspectTerminalTasks(t.Context(), map[int]bool{leader.Process.Pid: true})
	if err != nil || len(tasks) != 1 || tasks[0].StartedAt == "" {
		t.Fatalf("the test job did not have a verifiable identity: %v, %v", tasks, err)
	}
	wrong := tasks[0]
	wrong.StartedAt = "different-process"
	pending.exits[0].tasks = []processes.TerminalTask{wrong}
	retryTerminalTasks(t.Context(), targets)
	if _, confirmed := pending.confirmed(waitForTerminalRetirements(t.Context(), targets)); confirmed {
		t.Fatal("retry stopped a process with a mismatched start identity")
	}
	pending.exits[0].tasks = tasks
	retryTerminalTasks(t.Context(), targets)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		if count, confirmed := pending.confirmed(waitForTerminalRetirements(ctx, targets)); confirmed {
			if count != 1 {
				t.Fatalf("retry lost the exited session: %d", count)
			}
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("retry did not confirm the session after its job exited")
		case <-tick.C:
		}
	}
}
