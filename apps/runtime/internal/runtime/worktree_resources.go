package runtime

import (
	"context"
	"errors"
	"maps"
	"strconv"
	"sync"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// RemoteProjectRemoval owns remote inspection and unbinding on the SSH host.
type RemoteProjectRemoval interface {
	RemoteBlockers(context.Context, c.ProjectHostBinding) ([]string, error)
	Unbind(context.Context, c.ProjectHostBinding) error
}

// WorktreeResources is the Runtime's live ownership ledger. Resources register
// before publication and release only after termination/close is confirmed. Saved
// tabs do not imply live processes. Remote operations fail closed until attached.
type WorktreeResources struct {
	mu         sync.Mutex
	executions map[string]map[string]string
	files      map[string]map[string]func(context.Context) error
	navigation map[string]map[string]string
	processes  map[uint64]*worktreeProcess
	processSeq uint64
	remote     RemoteProjectRemoval
	// releaseChats ends the Provider processes idle Chats keep in Worktrees,
	// with any work still running in them.
	releaseChats func(ids []string)
}

type worktreeProcess struct {
	worktree, kind, label string
	// thread is the Chat a Provider process answers, whose title can change
	// while the process runs.
	thread string
	// service is set instead of sequence for a command a Chat left running. It
	// names the command's first process, so the command stays one source
	// whether or not the Chat's own process still runs.
	service  string
	sequence uint64
	pid      func() int
}

// groupID names the process's source in resource usage and its ports.
func (p *worktreeProcess) groupID() string {
	if p.service != "" {
		return "service:" + p.service
	}
	return strconv.FormatUint(p.sequence, 10)
}

// observeProcess records a local process until its owner releases it. PTYs can
// provide their PID once the underlying process starts after attach. A process
// without a Worktree, such as an app-server Chats of several Worktrees share,
// is counted in Hearth's own usage as a group of its own.
func (r *WorktreeResources) observeProcess(worktree, kind, label string, pid func() int) func() {
	return r.observe(&worktreeProcess{worktree: worktree, kind: kind, label: label, pid: pid})
}

// observeChat records the Provider process that answers one Chat.
func (r *WorktreeResources) observeChat(thread c.ChatThread, pid func() int) func() {
	return r.observe(&worktreeProcess{worktree: thread.WorktreeID, kind: "chat", label: thread.Title, thread: thread.ID, pid: pid})
}

func (r *WorktreeResources) observe(process *worktreeProcess) func() {
	if r == nil {
		return func() {}
	}
	r.mu.Lock()
	if r.processes == nil {
		r.processes = make(map[uint64]*worktreeProcess)
	}
	r.processSeq++
	sequence := r.processSeq
	process.sequence = sequence
	r.processes[sequence] = process
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.processes, sequence)
	}
}

func (r *WorktreeResources) processRoots() map[int]*worktreeProcess {
	r.mu.Lock()
	registrations := maps.Clone(r.processes)
	r.mu.Unlock()
	roots := make(map[int]*worktreeProcess, len(registrations))
	for _, owner := range registrations {
		if pid := owner.pid(); pid > 0 && (roots[pid] == nil || roots[pid].sequence < owner.sequence) {
			roots[pid] = owner
		}
	}
	return roots
}

func NewWorktreeResources() *WorktreeResources {
	return &WorktreeResources{executions: map[string]map[string]string{}, files: map[string]map[string]func(context.Context) error{}, navigation: map[string]map[string]string{}}
}
func (r *WorktreeResources) AttachRemote(owner RemoteProjectRemoval) {
	if owner == nil {
		panic("remote removal owner is required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.remote = owner
}

// RegisterExecution returns a release callback owned by the confirmed exit path.
// Both PTY sessions and script runs use running-terminal, as the source Runtime does.
func (r *WorktreeResources) RegisterExecution(worktree, id, kind string) func() {
	if worktree == "" || id == "" || (kind != "terminal" && kind != "script") {
		panic("invalid Worktree execution ownership")
	}
	r.mu.Lock()
	if r.executions[worktree] == nil {
		r.executions[worktree] = map[string]string{}
	}
	if _, exists := r.executions[worktree][id]; exists {
		r.mu.Unlock()
		panic("duplicate execution owner")
	}
	r.executions[worktree][id] = kind
	r.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			delete(r.executions[worktree], id)
			if len(r.executions[worktree]) == 0 {
				delete(r.executions, worktree)
			}
		})
	}
}
func (r *WorktreeResources) SetAgentActivity(worktree, id, activity string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.navigation[worktree] == nil {
		r.navigation[worktree] = map[string]string{}
	}
	r.navigation[worktree][id] = activity
}
func (r *WorktreeResources) RegisterFile(worktree, id string, close func(context.Context) error) {
	if worktree == "" || id == "" || close == nil {
		panic("file resource requires ownership and a close operation")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.files[worktree] == nil {
		r.files[worktree] = map[string]func(context.Context) error{}
	}
	if r.files[worktree][id] != nil {
		panic("duplicate file owner")
	}
	r.files[worktree][id] = close
}
func (r *WorktreeResources) ReleaseFile(worktree, id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.files[worktree], id)
	if len(r.files[worktree]) == 0 {
		delete(r.files, worktree)
	}
}
func (r *WorktreeResources) Blockers(ctx context.Context, ids []string) ([]string, error) {
	return r.worktreeBlockers(ctx, ids, true)
}

// RelayUpgradeBlockers excludes completed plans, which already survive a restart.
func (r *WorktreeResources) RelayUpgradeBlockers(ctx context.Context, ids []string) ([]string, error) {
	return r.worktreeBlockers(ctx, ids, false)
}

func (r *WorktreeResources) worktreeBlockers(ctx context.Context, ids []string, includePlans bool) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	terminal, agent := false, false
	for _, id := range ids {
		terminal = terminal || len(r.executions[id]) > 0
		for _, activity := range r.navigation[id] {
			switch activity {
			case "working", "connecting", "waiting-permission", "waiting-input":
				agent = true
			case "plan-ready":
				agent = agent || includePlans
			}
		}
	}
	result := []string{}
	if terminal {
		result = append(result, "running-terminal")
	}
	if agent {
		result = append(result, "running-agent")
	}
	return result, nil
}
func (r *WorktreeResources) RemoteBlockers(ctx context.Context, binding c.ProjectHostBinding) ([]string, error) {
	r.mu.Lock()
	remote := r.remote
	r.mu.Unlock()
	if remote == nil {
		return nil, &c.RuntimeError{Code: "REMOTE_EXECUTION_REQUIRED", Message: "The SSH host must inspect its Project before removal."}
	}
	return remote.RemoteBlockers(ctx, binding)
}
func (r *WorktreeResources) Unbind(ctx context.Context, binding c.ProjectHostBinding) error {
	r.mu.Lock()
	remote := r.remote
	r.mu.Unlock()
	if remote == nil {
		return &c.RuntimeError{Code: "REMOTE_EXECUTION_REQUIRED", Message: "The SSH host must release its Project binding."}
	}
	return remote.Unbind(ctx, binding)
}
func (r *WorktreeResources) CloseWorktreeFiles(ctx context.Context, ids []string) error {
	type resource struct {
		worktree, id string
		close        func(context.Context) error
	}
	pending := []resource{}
	r.mu.Lock()
	for _, worktree := range ids {
		for id, close := range r.files[worktree] {
			pending = append(pending, resource{worktree, id, close})
		}
	}
	r.mu.Unlock()
	failures := []error{}
	for _, file := range pending {
		if err := file.close(ctx); err != nil {
			failures = append(failures, err)
		} else {
			r.ReleaseFile(file.worktree, file.id)
		}
	}
	if err := errors.Join(failures...); err != nil {
		return err
	}
	r.ReleaseChats(ids)
	return nil
}

// ReleaseChats ends what idle Chats still run in Worktrees being removed.
func (r *WorktreeResources) ReleaseChats(ids []string) {
	r.mu.Lock()
	release := r.releaseChats
	r.mu.Unlock()
	if release != nil {
		release(ids)
	}
}

func (r *WorktreeResources) ForgetNavigation(ids []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range ids {
		delete(r.navigation, id)
	}
}
