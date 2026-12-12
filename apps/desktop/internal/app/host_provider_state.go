package app

import (
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"sync"
)

// HostProviderAPI routes both requests to the explicit execution host.
// Account lists must be renderer-safe summaries validated by the transport.
type HostProviderAPI interface {
	ListHostProviders(context.Context, c.ExecutionHost) ([]c.ProviderSettingsEntry, error)
	ListHostProviderAccounts(context.Context, c.ExecutionHost) ([]c.ProviderAccountState, error)
}
type hostProviderLoad struct {
	done chan struct{}
	err  error
}

// HostProviderState owns the original per-host coalescing and revision
// retry loop. Project ownership is resolved again when responses commit.
type HostProviderState struct {
	mu       sync.Mutex
	ctx      context.Context
	api      HostProviderAPI
	projects func() []c.ProjectWithWorktrees
	state    ProviderEventState
	accounts map[string][]c.ProviderAccountState
	pending  map[string]*hostProviderLoad
}

func NewHostProviderState(ctx context.Context, api HostProviderAPI, projects func() []c.ProjectWithWorktrees) *HostProviderState {
	if ctx == nil || api == nil || projects == nil {
		panic("worktree Provider dependencies are required")
	}
	return &HostProviderState{ctx: ctx, api: api, projects: projects, state: ProviderEventState{WorktreeEntries: map[string][]c.ProviderSettingsEntry{}, HostRevisions: map[string]uint64{}}, accounts: map[string][]c.ProviderAccountState{}, pending: map[string]*hostProviderLoad{}}
}

// ApplyChanged commits discovery before starting the original best-effort reload.
func (s *HostProviderState) ApplyChanged(event c.ProviderChangedEvent) {
	projects := s.projects()
	s.mu.Lock()
	var reload *c.Worktree
	s.state, reload = ApplyProviderChanged(s.state, projects, event)
	s.mu.Unlock()
	if reload != nil {
		s.beginLoad(*reload)
	}
}
func (s *HostProviderState) Snapshot() (ProviderEventState, map[string][]c.ProviderAccountState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneProviderEventData(s.state), cloneProviderEventData(s.accounts)
}

// Load joins an existing host load. Canceling one waiter does not cancel shared
// work needed by other worktrees; the owner's context controls its lifetime.
func (s *HostProviderState) Load(ctx context.Context, worktree c.Worktree) error {
	load := s.beginLoad(worktree)
	if load == nil {
		return nil
	}
	select {
	case <-load.done:
		return load.err
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (s *HostProviderState) beginLoad(worktree c.Worktree) *hostProviderLoad {
	var host *c.ExecutionHost
	for _, project := range s.projects() {
		if project.Project.ID != worktree.ProjectID || project.HostBindings == nil || worktree.BindingID == nil {
			continue
		}
		for _, binding := range *project.HostBindings {
			if binding.ID == *worktree.BindingID && binding.Host.Kind == "ssh" {
				copy := cloneProviderEventData(binding.Host)
				host = &copy
				break
			}
		}
		break
	}
	if host == nil {
		return nil
	}
	id := *host.ConnectionProfileID
	s.mu.Lock()
	load := s.pending[id]
	if load == nil {
		load = &hostProviderLoad{done: make(chan struct{})}
		s.pending[id] = load
		go s.loadHost(*host, load)
	}
	s.mu.Unlock()
	return load
}
func (s *HostProviderState) loadHost(host c.ExecutionHost, load *hostProviderLoad) {
	id := *host.ConnectionProfileID
	finished := false
	defer func() {
		if !finished {
			s.mu.Lock()
			delete(s.pending, id)
			close(load.done)
			s.mu.Unlock()
		}
	}()
	for {
		if err := s.ctx.Err(); err != nil {
			load.err = err
			return
		}
		s.mu.Lock()
		revision := s.state.HostRevisions[id]
		s.mu.Unlock()
		type entriesResult struct {
			entries []c.ProviderSettingsEntry
			err     error
		}
		type accountsResult struct {
			accounts []c.ProviderAccountState
			err      error
		}
		entriesCh, accountsCh := make(chan entriesResult, 1), make(chan accountsResult, 1)
		go func() { entries, err := s.api.ListHostProviders(s.ctx, host); entriesCh <- entriesResult{entries, err} }()
		go func() {
			accounts, err := s.api.ListHostProviderAccounts(s.ctx, host)
			accountsCh <- accountsResult{accounts, err}
		}()
		var entries []c.ProviderSettingsEntry
		var accounts []c.ProviderAccountState
		for i := 0; i < 2; i++ {
			select {
			case result := <-entriesCh:
				if result.err != nil {
					load.err = result.err
					return
				}
				entries = result.entries
				entriesCh = nil
			case result := <-accountsCh:
				if result.err != nil {
					load.err = result.err
					return
				}
				accounts = result.accounts
				accountsCh = nil
			case <-s.ctx.Done():
				load.err = s.ctx.Err()
				return
			}
		}
		projects := s.projects()
		s.mu.Lock()
		if revision != s.state.HostRevisions[id] {
			s.mu.Unlock()
			continue
		}
		for _, project := range projects {
			for _, worktree := range project.Worktrees {
				if worktreeBelongsToProviderHost(project, worktree, id) {
					s.state.WorktreeEntries[worktree.ID] = cloneProviderEventData(entries)
					s.accounts[worktree.ID] = cloneProviderEventData(accounts)
				}
			}
		}
		// Commit and release the shared load atomically so a later discovery
		// starts a new reload rather than joining an already committed response.
		delete(s.pending, id)
		close(load.done)
		finished = true
		s.mu.Unlock()
		return
	}
}
