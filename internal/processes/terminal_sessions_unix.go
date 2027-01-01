//go:build darwin || linux

package processes

import (
	"context"
	"errors"
	"strings"

	"golang.org/x/sys/unix"
)

// TerminalSession identifies the Unix session created by the PTY launcher.
// Its ID remains reserved while another process in that session survives.
func TerminalSession(pid int) int { return pid }

// ActiveTerminalSessions checks all process groups in the requested sessions.
func ActiveTerminalSessions(ctx context.Context, sessions map[int]bool) (map[int]bool, error) {
	tasks, err := terminalSessionTasks(ctx, sessions)
	if err != nil {
		return nil, err
	}
	active := make(map[int]bool)
	for _, task := range tasks {
		active[task.Session] = true
	}
	return active, nil
}

// InspectTerminalTasks records identities eligible for a later stop attempt.
func InspectTerminalTasks(ctx context.Context, sessions map[int]bool) ([]TerminalTask, error) {
	return terminalSessionTasks(ctx, sessions)
}

func terminalSessionTasks(ctx context.Context, sessions map[int]bool) ([]TerminalTask, error) {
	output, _, err := command(ctx, "ps", []string{"-axo", "pid=,ppid=,stat="}, 4*1024*1024)
	if err != nil {
		return nil, err
	}
	var tasks []TerminalTask
	for line := range strings.SplitSeq(output, "\n") {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		fields := strings.Fields(line)
		if len(fields) != 3 || strings.HasPrefix(fields[2], "Z") {
			continue
		}
		id, ok := pid(fields[0], true)
		if !ok {
			continue
		}
		parent, ok := pid(fields[1], false)
		if !ok {
			continue
		}
		sid, err := unix.Getsid(id)
		if err != nil && !errors.Is(err, unix.ESRCH) {
			return nil, err
		}
		if err == nil && sessions[sid] {
			tasks = append(tasks, TerminalTask{PID: id, ParentPID: parent, Session: sid, StartedAt: terminalTaskStart(id)})
		}
	}
	return tasks, nil
}

// ForceTerminalTask stops only an unchanged task in the verified session.
func ForceTerminalTask(task TerminalTask) error {
	sid, err := unix.Getsid(task.PID)
	if err != nil || sid != task.Session || task.StartedAt == "" || terminalTaskStart(task.PID) != task.StartedAt {
		return nil
	}
	if err := unix.Kill(task.PID, unix.SIGKILL); err != nil && !errors.Is(err, unix.ESRCH) {
		return err
	}
	return nil
}
