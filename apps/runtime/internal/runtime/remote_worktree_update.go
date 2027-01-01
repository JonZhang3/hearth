package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"strings"
	"sync"
	"time"
)

// RemoteWorktreeStatus shares error recovery state across remote operations.
// Successful routing clears only a previously reported error for that Worktree.
type RemoteWorktreeStatus struct {
	mu         sync.Mutex
	events     *RuntimeEventBus
	failed     map[string]bool
	effects    []c.SSHConnectionEvent
	delivering bool
}

func NewRemoteWorktreeStatus(events *RuntimeEventBus) *RemoteWorktreeStatus {
	if events == nil {
		panic("remote status requires Runtime events")
	}
	return &RemoteWorktreeStatus{events: events, failed: map[string]bool{}}
}
func (s *RemoteWorktreeStatus) finish(worktree, host string, handled bool, err error) {
	var detail *c.SSHError
	if err != nil {
		var runtimeErr *c.RuntimeError
		if !errors.As(err, &runtimeErr) || (!strings.HasPrefix(runtimeErr.Code, "SSH_") && !strings.HasPrefix(runtimeErr.Code, "REMOTE_")) {
			return
		}
		detail = &c.SSHError{Code: runtimeErr.Code, Message: runtimeErr.Message}
	}
	s.mu.Lock()
	if detail == nil {
		if !handled || !s.failed[worktree] {
			s.mu.Unlock()
			return
		}
		delete(s.failed, worktree)
	} else {
		s.failed[worktree] = true
	}
	event := c.SSHConnectionEvent{Type: "ssh.worktree.status", WorktreeID: worktree, ConnectionProfileID: host, Error: detail}
	s.effects = append(s.effects, event)
	if s.delivering {
		s.mu.Unlock()
		return
	}
	s.delivering = true
	for len(s.effects) > 0 {
		next := s.effects[0]
		s.effects = s.effects[1:]
		s.mu.Unlock()
		if _, publishErr := s.events.Publish(c.RuntimeEvent{Type: next.Type, SSH: &next}); publishErr != nil {
			panic(publishErr)
		}
		s.mu.Lock()
	}
	s.delivering = false
	s.mu.Unlock()
}

type RemoteWorktreeUpdateStorage interface {
	WorktreeExecutionStorage
	UpdateWorktreeDisplayName(string, string) (*c.Worktree, error)
}

// RemoteWorktreeUpdateRouter is the worktree.update branch of the original
// remote router. Relay lookup remains owned by the shared host connection layer.
type RemoteWorktreeUpdateRouter struct {
	storage RemoteWorktreeUpdateStorage
	relay   func(context.Context, string) (*RemoteRPCClient, error)
	status  *RemoteWorktreeStatus
}

func NewRemoteWorktreeUpdateRouter(storage RemoteWorktreeUpdateStorage, relay func(context.Context, string) (*RemoteRPCClient, error), status *RemoteWorktreeStatus) *RemoteWorktreeUpdateRouter {
	if storage == nil || relay == nil || status == nil {
		panic("remote Worktree updates require storage, Relay and status owners")
	}
	return &RemoteWorktreeUpdateRouter{storage, relay, status}
}
func (r *RemoteWorktreeUpdateRouter) RouteWorktreeUpdate(ctx context.Context, request c.Request) (worktree *c.Worktree, handled bool, err error) {
	if request.Method != "worktree.update" {
		return nil, false, errors.New("unsupported remote Worktree update")
	}
	input, err := c.ParseWorktreeUpdateInput(request.Params)
	if err != nil {
		return nil, false, err
	}
	binding, err := r.storage.ResolveWorktreeBinding(input.WorktreeID)
	if err != nil {
		return nil, false, err
	}
	if binding.Host.Kind == "ssh" {
		defer func() { r.status.finish(input.WorktreeID, *binding.Host.ConnectionProfileID, handled, err) }()
	}
	if len(request.Host) > 0 {
		var requested c.ExecutionHost
		if json.Unmarshal(request.Host, &requested) != nil {
			return nil, false, errors.New("invalid requested execution host")
		}
		if requested.Kind != binding.Host.Kind || executionHostKey(requested) != executionHostKey(binding.Host) {
			return nil, false, sshPromptError("WORKTREE_HOST_MISMATCH", "The requested host differs from the Worktree owner.")
		}
	}
	if binding.Host.Kind != "ssh" {
		return nil, false, nil
	}
	client, err := r.relay(ctx, *binding.Host.ConnectionProfileID)
	if err != nil {
		return nil, false, err
	}
	params, err := json.Marshal(input)
	if err != nil {
		return nil, false, err
	}
	timeout := 120 * time.Second
	result, err := client.Request(ctx, "worktree.update", params, RemoteRPCOptions{ID: &request.ID, Timeout: &timeout, PluginPolicy: request.PluginPolicy})
	if err != nil {
		return nil, false, err
	}
	// Revalidate the translated result before touching a local mirror, just as
	// mirrorWorktree parses the host value before replacing Project ownership.
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, false, err
	}
	remote, err := c.ParseWorktree(raw)
	if err != nil {
		return nil, false, err
	}
	worktree, err = MirrorRemoteWorktree(*binding, *remote)
	if err != nil {
		return nil, false, err
	}
	name := ""
	if worktree.DisplayName != nil && *worktree.DisplayName != nil {
		name = **worktree.DisplayName
	}
	if _, err = r.storage.UpdateWorktreeDisplayName(worktree.ID, name); err != nil {
		return nil, false, err
	}
	return worktree, true, nil
}
