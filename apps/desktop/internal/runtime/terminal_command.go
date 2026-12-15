package runtime

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo/plugins/terminal"
)

// commandShell runs a command line the way the user's login shell would.
func commandShell(command string) []string {
	if goruntime.GOOS == "windows" {
		shell := os.Getenv("ComSpec")
		if shell == "" {
			shell = "cmd.exe"
		}
		return []string{shell, "/C", command}
	}
	return []string{DefaultLoginShell(), "-l", "-c", command}
}

// DefaultLoginShell is the user's shell on Unix: $SHELL when it is an
// absolute path, else the system's default.
func DefaultLoginShell() string {
	if shell := strings.TrimSpace(os.Getenv("SHELL")); filepath.IsAbs(shell) {
		return shell
	}
	if goruntime.GOOS == "darwin" {
		return "/bin/zsh"
	}
	return "/bin/sh"
}

// startCommand runs a Project command as the Worktree's process for that
// command, independently of any view. An exited run is replaced; a live one
// is an error, since a Worktree runs each command once at a time.
func (s *TerminalService) startCommand(worktree, scriptID, title, dir, command string) (*terminal.Terminal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shutdownDone != nil || s.batch != nil {
		return nil, errors.New("Terminal is shutting down")
	}
	tab := c.ScriptRunTabID(scriptID)
	if s.stopping[terminalKey{worktree: worktree, tab: tab}] != nil {
		return nil, &c.RuntimeError{Code: "SCRIPT_STOPPING", Message: "The command is still stopping."}
	}
	key := scriptRunKey{worktree, scriptID}
	if old := s.commands[key]; old != nil {
		select {
		case <-old.term.Done():
			old.close()
			delete(s.commands, key)
		default:
			return nil, &c.RuntimeError{Code: "SCRIPT_RUNNING", Message: "The command is already running."}
		}
	}
	options := terminal.Options{
		Command: commandShell(command), Dir: dir, Env: terminalShellEnvironment(), CleanEnv: true,
		Scrollback: c.TerminalScrollbackBytes, NoClipboardWrite: true, ImageLimit: -1, Theme: terminalTheme(nil),
	}
	pane := &terminalPane{title: title, cwd: dir, cellWidth: 8, cellHeight: 16}
	var err error
	if pane.term, err = terminal.New(options); err != nil {
		return nil, err
	}
	// A running command blocks removing its Worktree, like any Terminal.
	s.trackPane(worktree, "terminal", title, pane)
	s.commands[key] = pane
	return pane.term, nil
}

// stopCommand ends a command's process group, forcing any child that ignores
// the hangup, and waits up to timeout for it to exit.
func (s *TerminalService) stopCommand(ctx context.Context, worktree, scriptID string, timeout time.Duration) error {
	key := terminalKey{worktree: worktree, tab: c.ScriptRunTabID(scriptID)}
	launch, cancel := context.WithTimeout(ctx, time.Second)
	s.mu.Lock()
	pending, err := s.closeTabProcessesLocked(launch, key)
	s.mu.Unlock()
	cancel()
	if err != nil {
		return err
	}
	if !awaitTerminalExit(ctx, key, pending, timeout) {
		return &c.RuntimeError{Code: "SCRIPT_STOP_TIMEOUT", Message: "The command did not stop."}
	}
	s.mu.Lock()
	delete(s.stopping, key)
	s.mu.Unlock()
	return nil
}

// awaitTerminalExit waits up to timeout for a closed Tab's processes to
// exit, forcing any that ignore the hangup.
func awaitTerminalExit(ctx context.Context, key terminalKey, pending *terminalRetirement, timeout time.Duration) bool {
	wait, done := context.WithTimeout(ctx, timeout)
	defer done()
	targets := map[terminalKey]*terminalRetirement{key: pending}
	for {
		if _, exited := pending.confirmed(inspectTerminalRetirements(wait, targets)); exited {
			return true
		}
		retryTerminalTasks(wait, targets)
		select {
		case <-wait.Done():
			return false
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// terminalReleaseTimeout bounds how long ending a deleted Chat's Terminal
// waits for its processes.
const terminalReleaseTimeout = 5 * time.Second

// endReleasedTerminals ends the Terminals of a deleted Chat view and retires
// them, so they are neither relaunched nor recovered. A Terminal on an SSH
// host is left to that host's Relay. One that does not stop stays listed
// among the Terminals stopped before quitting.
func (s *TerminalService) endReleasedTerminals(tabs []releasedTerminal) {
	for _, item := range tabs {
		if slices.ContainsFunc(item.tab.Panes, func(pane c.TerminalPaneConfig) bool { return pane.Target.Kind != "local" }) {
			continue
		}
		key := terminalKey{worktree: item.worktree, tab: item.tab.ID}
		launch, cancel := context.WithTimeout(context.Background(), time.Second)
		s.mu.Lock()
		if s.shutdownDone != nil || s.batch != nil || s.stopping[key] != nil {
			s.mu.Unlock()
			cancel()
			continue
		}
		pending, err := s.closeTabProcessesLocked(launch, key)
		s.mu.Unlock()
		cancel()
		if err != nil {
			log.Printf("Terminal of a deleted Chat could not be closed: %v", err)
			continue
		}
		if !awaitTerminalExit(context.Background(), key, pending, terminalReleaseTimeout) {
			log.Printf("Terminal of a deleted Chat did not stop")
			continue
		}
		s.mu.Lock()
		if err := s.finishTerminalRetirement(key); err != nil {
			log.Printf("Terminal of a deleted Chat could not be retired: %v", err)
		}
		s.mu.Unlock()
	}
}

// commandTargetsLocked lists live command processes for the list shown
// before quitting.
// commandProcesses maps the process of each command running in the
// Worktree to that command.
func (s *TerminalService) commandProcesses(worktree string) map[int]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	processes := map[int]string{}
	for key, pane := range s.commands {
		if key.worktree != worktree {
			continue
		}
		select {
		case <-pane.term.Done():
		default:
			if pid := pane.term.ProcessID(); pid > 0 {
				processes[pid] = key.script
			}
		}
	}
	return processes
}

func (s *TerminalService) commandTargetsLocked() []c.TerminalTarget {
	targets := []c.TerminalTarget{}
	for key, pane := range s.commands {
		select {
		case <-pane.term.Done():
		default:
			targets = append(targets, c.TerminalTarget{WorktreeID: key.worktree, TabID: c.ScriptRunTabID(key.script), Title: pane.title})
		}
	}
	return targets
}

// inspectChatTerminals lists the Terminals still running processes in the
// views a Chat's archive or removal takes with it: its own and those of the
// other versions of its conversation.
func (s *TerminalService) inspectChatTerminals(ctx context.Context, worktree, thread string) ([]c.TerminalBusyTab, error) {
	if worktree == "" || thread == "" {
		return nil, errors.New("choose a Chat")
	}
	snapshot, err := s.storage.ReadChatSnapshot(thread, 1, nil)
	if err != nil {
		return nil, err
	}
	members, err := chatBranchMembers(s.storage, snapshot.Thread)
	if err != nil {
		return nil, err
	}
	var tabs []*c.TerminalTab
	for _, member := range members {
		held, err := s.sessions.ChatTerminals(worktree, member.ID)
		if err != nil {
			return nil, err
		}
		for _, tab := range held {
			// Versions shown in one view share its Terminals.
			if !slices.ContainsFunc(tabs, func(seen *c.TerminalTab) bool { return seen.ID == tab.ID }) {
				tabs = append(tabs, tab)
			}
		}
	}
	busy := []c.TerminalBusyTab{}
	for _, tab := range tabs {
		title := tab.Title
		if tab.CustomTitle != nil && *tab.CustomTitle != "" {
			title = *tab.CustomTitle
		}
		runs := tab.RunsIn(worktree)
		item := c.TerminalBusyTab{TerminalTarget: c.TerminalTarget{WorktreeID: runs, TabID: tab.ID, Title: title}}
		s.mu.Lock()
		var panes []*terminalPane
		for key, pane := range s.panes {
			if key.worktree == runs && key.tab == tab.ID {
				panes = append(panes, pane)
			}
		}
		s.mu.Unlock()
		for _, pane := range panes {
			if process, running := pane.inspectClose(ctx); running {
				item.Processes = append(item.Processes, process)
			}
		}
		if len(item.Processes) > 0 {
			busy = append(busy, item)
		}
	}
	return busy, ctx.Err()
}
