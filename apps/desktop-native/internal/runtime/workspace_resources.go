package runtime

import (
	"context"
	"errors"
	"maps"
	"sync"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// RemoteProjectRemoval owns remote inspection and unbinding on the SSH host.
type RemoteProjectRemoval interface {
	RemoteBlockers(context.Context, c.ProjectHostBinding) ([]string, error)
	Unbind(context.Context, c.ProjectHostBinding) error
}

// WorkspaceResources is the Runtime's live ownership ledger. Resources register
// before publication and release only after termination/close is confirmed. Saved
// tabs do not imply live processes. Remote operations fail closed until attached.
type WorkspaceResources struct {
	mu         sync.Mutex
	executions map[string]map[string]string
	files      map[string]map[string]func(context.Context) error
	navigation map[string]map[string]string
	processes  map[uint64]*workspaceProcess
	processSeq uint64
	remote     RemoteProjectRemoval
}

type workspaceProcess struct {
	workspace, kind, label string
	sequence               uint64
	pid                    func() int
}

// observeProcess records a local process until its owner releases it. PTYs can
// provide their PID once the underlying process starts after attach.
func (r *WorkspaceResources) observeProcess(workspace, kind, label string, pid func() int) func() {
	if r == nil || workspace == "" {
		return func() {}
	}
	r.mu.Lock()
	if r.processes == nil {
		r.processes = make(map[uint64]*workspaceProcess)
	}
	r.processSeq++
	sequence := r.processSeq
	r.processes[sequence] = &workspaceProcess{workspace: workspace, kind: kind, label: label, sequence: sequence, pid: pid}
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.processes, sequence)
	}
}

func (r *WorkspaceResources) processRoots() map[int]*workspaceProcess {
	r.mu.Lock()
	registrations := maps.Clone(r.processes)
	r.mu.Unlock()
	roots := make(map[int]*workspaceProcess, len(registrations))
	for _, owner := range registrations {
		if pid := owner.pid(); pid > 0 && (roots[pid] == nil || roots[pid].sequence < owner.sequence) {
			roots[pid] = owner
		}
	}
	return roots
}

func NewWorkspaceResources() *WorkspaceResources {
	return &WorkspaceResources{executions: map[string]map[string]string{}, files: map[string]map[string]func(context.Context) error{}, navigation: map[string]map[string]string{}}
}
func (r *WorkspaceResources) AttachRemote(owner RemoteProjectRemoval) {
	if owner == nil {
		panic("remote removal owner is required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.remote = owner
}

// RegisterExecution returns a release callback owned by the confirmed exit path.
// Both PTY sessions and script runs use running-terminal, as the source Runtime does.
func (r *WorkspaceResources) RegisterExecution(workspace, id, kind string) func() {
	if workspace == "" || id == "" || (kind != "terminal" && kind != "script") {
		panic("invalid Workspace execution ownership")
	}
	r.mu.Lock()
	if r.executions[workspace] == nil {
		r.executions[workspace] = map[string]string{}
	}
	if _, exists := r.executions[workspace][id]; exists {
		r.mu.Unlock()
		panic("duplicate execution owner")
	}
	r.executions[workspace][id] = kind
	r.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			delete(r.executions[workspace], id)
			if len(r.executions[workspace]) == 0 {
				delete(r.executions, workspace)
			}
		})
	}
}
func (r *WorkspaceResources) SetAgentActivity(workspace, id, activity string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.navigation[workspace] == nil {
		r.navigation[workspace] = map[string]string{}
	}
	r.navigation[workspace][id] = activity
}
func (r *WorkspaceResources) RegisterFile(workspace, id string, close func(context.Context) error) {
	if workspace == "" || id == "" || close == nil {
		panic("file resource requires ownership and a close operation")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.files[workspace] == nil {
		r.files[workspace] = map[string]func(context.Context) error{}
	}
	if r.files[workspace][id] != nil {
		panic("duplicate file owner")
	}
	r.files[workspace][id] = close
}
func (r *WorkspaceResources) ReleaseFile(workspace, id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.files[workspace], id)
	if len(r.files[workspace]) == 0 {
		delete(r.files, workspace)
	}
}
func (r *WorkspaceResources) Blockers(ctx context.Context, ids []string) ([]string, error) {
	return r.workspaceBlockers(ctx, ids, true)
}

// RelayUpgradeBlockers excludes completed plans, which already survive a restart.
func (r *WorkspaceResources) RelayUpgradeBlockers(ctx context.Context, ids []string) ([]string, error) {
	return r.workspaceBlockers(ctx, ids, false)
}

func (r *WorkspaceResources) workspaceBlockers(ctx context.Context, ids []string, includePlans bool) ([]string, error) {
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
func (r *WorkspaceResources) RemoteBlockers(ctx context.Context, binding c.ProjectHostBinding) ([]string, error) {
	r.mu.Lock()
	remote := r.remote
	r.mu.Unlock()
	if remote == nil {
		return nil, &c.RuntimeError{Code: "REMOTE_EXECUTION_REQUIRED", Message: "The SSH host must inspect its Project before removal."}
	}
	return remote.RemoteBlockers(ctx, binding)
}
func (r *WorkspaceResources) Unbind(ctx context.Context, binding c.ProjectHostBinding) error {
	r.mu.Lock()
	remote := r.remote
	r.mu.Unlock()
	if remote == nil {
		return &c.RuntimeError{Code: "REMOTE_EXECUTION_REQUIRED", Message: "The SSH host must release its Project binding."}
	}
	return remote.Unbind(ctx, binding)
}
func (r *WorkspaceResources) CloseWorkspaceFiles(ctx context.Context, ids []string) error {
	type resource struct {
		workspace, id string
		close         func(context.Context) error
	}
	pending := []resource{}
	r.mu.Lock()
	for _, workspace := range ids {
		for id, close := range r.files[workspace] {
			pending = append(pending, resource{workspace, id, close})
		}
	}
	r.mu.Unlock()
	failures := []error{}
	for _, file := range pending {
		if err := file.close(ctx); err != nil {
			failures = append(failures, err)
		} else {
			r.ReleaseFile(file.workspace, file.id)
		}
	}
	return errors.Join(failures...)
}
func (r *WorkspaceResources) ForgetNavigation(ids []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range ids {
		delete(r.navigation, id)
	}
}
