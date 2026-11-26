package runtime

import (
	"context"
	"errors"
	"os"
	"slices"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/processes"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

type nativeTerminalBatch struct {
	done   chan struct{}
	result c.NativeTerminalBatchResult
	err    error
}

func (s *NativeTerminalService) terminalInventory() ([]c.NativeTerminalTarget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	worktrees, err := s.sessions.ListWorktrees()
	if err != nil {
		return nil, err
	}
	targets := []c.NativeTerminalTarget{}
	for _, worktree := range worktrees {
		if AssertLocalWorktree(s.storage, worktree.WorktreeID) != nil {
			continue
		}
		for _, item := range worktree.Tabs {
			tab, ok := item.(*c.TerminalTab)
			if ok && !c.IsScriptRunTab(tab.ID) && !s.retired.Contains(worktree.WorktreeID, tab.ID) &&
				!slices.ContainsFunc(tab.Panes, func(pane c.TerminalPaneConfig) bool { return pane.Target.Kind != "local" }) {
				targets = append(targets, c.NativeTerminalTarget{WorktreeID: worktree.WorktreeID, TabID: tab.ID, Title: tab.Title})
			}
		}
	}
	return append(targets, s.commandTargetsLocked()...), nil
}

// terminateAllTerminals captures the current inventory with admission locked,
// including tabs without live PTYs. A remote or unavailable tab is reported
// as remaining when its owning host cannot be reached through this service.
func (s *NativeTerminalService) terminateAllTerminals(ctx context.Context) (c.NativeTerminalBatchResult, error) {
	if err := ctx.Err(); err != nil {
		return c.NativeTerminalBatchResult{}, err
	}
	s.mu.Lock()
	if s.shutdownDone != nil {
		s.mu.Unlock()
		return c.NativeTerminalBatchResult{}, errors.New("terminal service is shutting down")
	}
	batch := s.batch
	if batch == nil {
		batch = &nativeTerminalBatch{done: make(chan struct{})}
		s.batch = batch
		s.mu.Unlock()
		return s.runTerminalBatch(batch)
	}
	s.mu.Unlock()
	select {
	case <-batch.done:
		return batch.result, batch.err
	case <-ctx.Done():
		return c.NativeTerminalBatchResult{}, ctx.Err()
	}
}

type terminalExit struct {
	done              <-chan struct{}
	session           int
	tasks             []processes.TerminalTask
	live              bool
	provider, account string
}

type terminalRetirement struct {
	exits []terminalExit
}

func (r *terminalRetirement) confirmed(activeSessions map[int]bool) (int, bool) {
	count := 0
	for _, exit := range r.exits {
		if exit.session > 0 && (activeSessions == nil || activeSessions[exit.session]) {
			return 0, false
		}
		select {
		case <-exit.done:
			if exit.live {
				count++
			}
		default:
			return 0, false
		}
	}
	return count, true
}

func (s *NativeTerminalService) runTerminalBatch(batch *nativeTerminalBatch) (c.NativeTerminalBatchResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	result, err := s.closeTerminalInventory(ctx)
	s.mu.Lock()
	batch.result, batch.err = result, err
	s.batch = nil
	close(batch.done)
	s.mu.Unlock()
	return result, err
}

func (s *NativeTerminalService) closeTerminalInventory(ctx context.Context) (c.NativeTerminalBatchResult, error) {
	result := c.NativeTerminalBatchResult{ClosedTabs: []c.NativeTerminalTarget{}}
	s.mu.Lock()
	worktrees, err := s.sessions.ListWorktrees()
	if err != nil {
		s.mu.Unlock()
		return result, err
	}
	targets := make(map[nativeTerminalKey]*terminalRetirement)
	retries := make(map[nativeTerminalKey]*terminalRetirement)
	for key, pending := range s.stopping {
		targets[key] = pending
		retries[key] = pending
	}
	launch, cancel := context.WithTimeout(ctx, time.Second)
	// Running commands stop with every Terminal, whether or not a view shows them.
	for _, target := range s.commandTargetsLocked() {
		key := nativeTerminalKey{worktree: target.WorktreeID, tab: target.TabID}
		if targets[key] != nil {
			continue
		}
		if pending, err := s.closeTabProcessesLocked(launch, key); err != nil {
			result.RemainingTabs++
		} else {
			targets[key] = pending
		}
	}
	for _, worktree := range worktrees {
		for _, item := range worktree.Tabs {
			tab, ok := item.(*c.TerminalTab)
			if !ok || c.IsScriptRunTab(tab.ID) {
				continue
			}
			key := nativeTerminalKey{worktree: worktree.WorktreeID, tab: tab.ID}
			if targets[key] != nil {
				continue
			}
			pending, err := s.beginTerminalRetirement(launch, key)
			if err != nil {
				result.RemainingTabs++
				continue
			}
			targets[key] = pending
		}
	}
	cancel()
	s.mu.Unlock()

	retryTerminalTasks(ctx, retries)
	activeSessions := waitForTerminalRetirements(ctx, targets)

	s.mu.Lock()
	defer s.mu.Unlock()
	for key, pending := range targets {
		count, exited := pending.confirmed(activeSessions)
		if !exited || s.finishTerminalRetirement(key) != nil {
			result.RemainingTabs++
			continue
		}
		result.ExitedSessions += count
		result.ClosedTabs = append(result.ClosedTabs, c.NativeTerminalTarget{WorktreeID: key.worktree, TabID: key.tab})
	}
	result.PersistencePending = s.sessions.Flush() != nil
	return result, nil
}

func waitForTerminalRetirements(ctx context.Context, targets map[nativeTerminalKey]*terminalRetirement) map[int]bool {
	// Every tab shares one deadline. Unconfirmed PTYs and their saved tabs
	// remain available for the next termination request.
	wait, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
waitForPanes:
	for _, pending := range targets {
		for _, exit := range pending.exits {
			select {
			case <-exit.done:
			case <-wait.Done():
				break waitForPanes
			}
		}
	}
	return inspectTerminalRetirements(ctx, targets)
}

func inspectTerminalRetirements(ctx context.Context, targets map[nativeTerminalKey]*terminalRetirement) map[int]bool {
	sessions := make(map[int]bool)
	for _, pending := range targets {
		for _, exit := range pending.exits {
			if exit.session > 0 {
				sessions[exit.session] = true
			}
		}
	}
	if len(sessions) == 0 {
		return sessions
	}
	active, _ := processes.ActiveTerminalSessions(ctx, sessions)
	return active
}

type terminalLaunch interface {
	ProcessID() int
	Done() <-chan struct{}
}

// The launcher publishes the PID before Done for a successful start, but an
// early Close can hide that PID. Await the outcome while the pane still owns it.
func awaitTerminalLaunch(ctx context.Context, term terminalLaunch) (int, error) {
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		if pid := term.ProcessID(); pid > 0 {
			return pid, nil
		}
		select {
		case <-term.Done():
			return term.ProcessID(), nil
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-tick.C:
		}
	}
}

func (s *NativeTerminalService) beginTerminalRetirement(ctx context.Context, key nativeTerminalKey) (*terminalRetirement, error) {
	// A command's output Terminal may show in no view; it is stopped, never
	// retired, so the command can run again.
	if !c.IsScriptRunTab(key.tab) {
		if err := s.checkTerminalRetirement(key); err != nil {
			return nil, err
		}
	}
	return s.closeTabProcessesLocked(ctx, key)
}

// closeTabProcessesLocked closes a Tab's panes and records each process
// group it must see exit, so a stubborn child can still be forced to stop.
func (s *NativeTerminalService) closeTabProcessesLocked(ctx context.Context, key nativeTerminalKey) (*terminalRetirement, error) {
	pending := &terminalRetirement{}
	panes := s.tabPanesLocked(key)
	sessions := make(map[int]bool)
	for _, pane := range panes {
		done := pane.term.Done()
		pid, err := awaitTerminalLaunch(ctx, pane.term)
		if err != nil {
			return nil, errors.New("terminal is still starting")
		}
		exit := terminalExit{done: done, session: processes.TerminalSession(pid), provider: pane.provider}
		if pane.account != nil {
			exit.account = *pane.account
		}
		select {
		case <-done:
		default:
			exit.live = pid > 0
		}
		pending.exits = append(pending.exits, exit)
		if exit.session > 0 {
			sessions[exit.session] = true
		}
	}
	if len(sessions) != 0 {
		tasks, err := processes.InspectTerminalTasks(ctx, sessions)
		if err != nil {
			return nil, err
		}
		for i := range pending.exits {
			exit := &pending.exits[i]
			// Trust membership only while the session leader is still our
			// child. A numeric session ID by itself can be reused.
			owned := slices.ContainsFunc(tasks, func(task processes.TerminalTask) bool {
				return task.PID == exit.session && task.Session == exit.session && task.ParentPID == os.Getpid() && task.StartedAt != ""
			})
			if owned {
				for _, task := range tasks {
					if task.Session == exit.session && task.StartedAt != "" {
						exit.tasks = append(exit.tasks, task)
					}
				}
			}
		}
	}
	for owner, pane := range panes {
		pane.close()
		s.forgetPaneLocked(owner)
	}
	if s.stopping == nil {
		s.stopping = make(map[nativeTerminalKey]*terminalRetirement)
	}
	s.stopping[key] = pending
	return pending, nil
}

func retryTerminalTasks(ctx context.Context, targets map[nativeTerminalKey]*terminalRetirement) {
	sent := false
	for _, pending := range targets {
		for _, exit := range pending.exits {
			for _, task := range exit.tasks {
				if ctx.Err() != nil {
					return
				}
				// A failed or mismatched signal is handled by the exit
				// check. The tab stays pending while any task remains.
				_ = processes.ForceTerminalTask(task)
				sent = true
			}
		}
	}
	if !sent {
		return
	}
	wait, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for len(inspectTerminalRetirements(wait, targets)) > 0 {
		select {
		case <-wait.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *NativeTerminalService) terminateTerminalTargets(ctx context.Context, targets []c.NativeTerminalTarget) ([]c.NativeTerminalTermination, error) {
	if len(targets) > 1024 {
		return nil, errors.New("Too many terminals in one operation")
	}
	s.mu.Lock()
	if s.batch != nil || s.shutdownDone != nil {
		s.mu.Unlock()
		return nil, errors.New("terminal termination is already in progress")
	}
	results := make([]c.NativeTerminalTermination, len(targets))
	pending := make(map[nativeTerminalKey]*terminalRetirement)
	retries := make(map[nativeTerminalKey]*terminalRetirement)
	launch, cancel := context.WithTimeout(ctx, time.Second)
	for i, target := range targets {
		results[i].NativeTerminalTarget = target
		key := nativeTerminalKey{worktree: target.WorktreeID, tab: target.TabID}
		if err := ctx.Err(); err != nil {
			results[i].Error = err.Error()
			continue
		}
		retirement := s.stopping[key]
		if retirement == nil {
			var err error
			retirement, err = s.beginTerminalRetirement(launch, key)
			if err != nil {
				results[i].Error = err.Error()
				continue
			}
		} else if pending[key] == nil {
			retries[key] = retirement
		}
		pending[key] = retirement
	}
	cancel()
	s.mu.Unlock()
	retryTerminalTasks(ctx, retries)
	activeSessions := waitForTerminalRetirements(ctx, pending)
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, result := range results {
		if result.Error != "" {
			continue
		}
		key := nativeTerminalKey{worktree: result.WorktreeID, tab: result.TabID}
		if _, exited := pending[key].confirmed(activeSessions); !exited {
			results[i].Error = "terminal process has not stopped"
		} else if err := s.finishTerminalRetirement(key); err != nil {
			results[i].Error = err.Error()
		}
	}
	return results, nil
}

func (s *NativeTerminalService) checkTerminalRetirement(key nativeTerminalKey) error {
	if err := AssertLocalWorktree(s.storage, key.worktree); err != nil {
		return err
	}
	if s.retired.Contains(key.worktree, key.tab) {
		return nil
	}
	tab, err := s.savedTab(key)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(tab.Panes, func(pane c.TerminalPaneConfig) bool { return pane.Target.Kind != "local" }) {
		return errors.New("cannot terminate a non-local terminal")
	}
	return nil
}

func (s *NativeTerminalService) finishTerminalRetirement(key nativeTerminalKey) error {
	if c.IsScriptRunTab(key.tab) {
		delete(s.stopping, key)
		return nil
	}
	if !s.retired.Contains(key.worktree, key.tab) {
		if err := s.storage.deleteTerminalRecovery(key); err != nil {
			return err
		}
		if s.hooks != nil {
			if err := os.RemoveAll(s.hooks.tabSpool(key)); err != nil {
				return err
			}
		}
		s.retired.Record(key.worktree, key.tab)
	}
	if err := s.retired.PersistWorktree(s.sessions, key.worktree); err != nil {
		return err
	}
	delete(s.stopping, key)
	return nil
}

func (s *NativeTerminalService) retireLocalTerminal(key nativeTerminalKey) error {
	key = nativeTerminalKey{worktree: key.worktree, tab: key.tab}
	if err := s.checkTerminalRetirement(key); err != nil {
		return err
	}
	if pending := s.stopping[key]; pending != nil {
		if s.batch != nil {
			return errors.New("terminal termination is in progress")
		}
		active := inspectTerminalRetirements(context.Background(), map[nativeTerminalKey]*terminalRetirement{key: pending})
		if _, exited := pending.confirmed(active); !exited {
			return errors.New("terminal process has not stopped")
		}
	}
	if !s.retired.Contains(key.worktree, key.tab) {
		s.closeTabPanes(key)
	}
	return s.finishTerminalRetirement(key)
}

func (s *NativeTerminalService) closeTabPanes(key nativeTerminalKey) {
	for owner, pane := range s.panes {
		if owner.worktree == key.worktree && owner.tab == key.tab {
			pane.close()
			delete(s.panes, owner)
		}
	}
}

// CloseAccountTerminals waits for every PTY using the account before removal proceeds.
func (s *NativeTerminalService) CloseAccountTerminals(provider, account string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.closeAccountTerminals(ctx, provider, account)
}

func (s *NativeTerminalService) closeAccountTerminals(ctx context.Context, provider, account string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	active := make(map[nativeTerminalKey]bool)
	for key, pane := range s.panes {
		if pane.provider == provider && pane.account != nil && *pane.account == account {
			active[nativeTerminalKey{worktree: key.worktree, tab: key.tab}] = true
		}
	}
	for key := range active {
		if _, err := s.beginTerminalRetirement(ctx, key); err != nil {
			return err
		}
	}
	// Bulk termination moves PTYs out of panes before their Done channels close.
	for key, pending := range s.stopping {
		owned := &terminalRetirement{}
		for _, exit := range pending.exits {
			if exit.account == "" || exit.provider != provider || exit.account != account {
				continue
			}
			owned.exits = append(owned.exits, exit)
			select {
			case <-exit.done:
			default:
				select {
				case <-exit.done:
				case <-ctx.Done():
					return errors.New("terminal process has not stopped")
				}
			}
		}
		if active[key] || len(owned.exits) != 0 {
			running := inspectTerminalRetirements(ctx, map[nativeTerminalKey]*terminalRetirement{key: pending})
			if _, confirmed := owned.confirmed(running); !confirmed {
				return errors.New("terminal tasks have not stopped")
			}
			if _, confirmed := pending.confirmed(running); confirmed {
				if err := s.finishTerminalRetirement(key); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
