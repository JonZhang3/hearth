package runtime

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"sync"
)

type pluginPolicyContextKey struct{ state *PluginPolicyState }
type pluginPolicyOwner struct {
	state *PluginPolicyState
	owner string
}

// PluginPolicyState ports the per-desktop policy and invocation ownership of
// PluginRegistry. It never persists received policies as shared preferences.
// Provider/queue code must propagate the returned context, including goroutines.
type PluginPolicyState struct {
	mu             sync.Mutex
	policies       map[string]c.PluginPolicy
	invocations    map[string]string
	allIDs         []string
	localDisabled  func() []string
	requiresPolicy bool
}

func NewPluginPolicyState(ids []string, localDisabled func() []string, requiresPolicy bool) *PluginPolicyState {
	if localDisabled == nil {
		panic("plugin policy requires a local preference reader")
	}
	return &PluginPolicyState{policies: map[string]c.PluginPolicy{}, invocations: map[string]string{}, allIDs: append([]string{}, ids...), localDisabled: localDisabled, requiresPolicy: requiresPolicy}
}

// Sync accepts only newer revisions for a given desktop; equal or older policy
// cannot re-enable a plugin disabled while its invocation was waiting in a queue.
func (s *PluginPolicyState) Sync(policy c.PluginPolicy) error {
	raw, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	value, err := c.ParsePluginPolicy(raw)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, exists := s.policies[value.Owner]
	if !exists || current.Revision < value.Revision {
		s.policies[value.Owner] = *value
	}
	return nil
}
func (s *PluginPolicyState) WithPolicy(ctx context.Context, policy c.PluginPolicy) (context.Context, error) {
	if err := s.Sync(policy); err != nil {
		return nil, err
	}
	return context.WithValue(ctx, pluginPolicyContextKey{state: s}, pluginPolicyOwner{state: s, owner: policy.Owner}), nil
}
func (s *PluginPolicyState) owner(ctx context.Context) string {
	value, _ := ctx.Value(pluginPolicyContextKey{state: s}).(pluginPolicyOwner)
	if value.state != s {
		return ""
	}
	return value.owner
}
func (s *PluginPolicyState) BindInvocation(ctx context.Context, id string) {
	owner := s.owner(ctx)
	if owner == "" {
		return
	}
	s.mu.Lock()
	s.invocations[id] = owner
	s.mu.Unlock()
}

// ForInvocation deliberately shadows any draining caller's policy when the
// invocation is unknown/restored. Remote work must not inherit another desktop.
func (s *PluginPolicyState) ForInvocation(ctx context.Context, id string) context.Context {
	s.mu.Lock()
	owner := s.invocations[id]
	s.mu.Unlock()
	return context.WithValue(ctx, pluginPolicyContextKey{state: s}, pluginPolicyOwner{state: s, owner: owner})
}
func (s *PluginPolicyState) ReleaseInvocation(id string) {
	s.mu.Lock()
	delete(s.invocations, id)
	s.mu.Unlock()
}
func (s *PluginPolicyState) DisabledIDs(ctx context.Context) []string {
	owner := s.owner(ctx)
	s.mu.Lock()
	if owner != "" {
		policy, exists := s.policies[owner]
		if exists {
			result := append([]string{}, policy.Disabled...)
			s.mu.Unlock()
			return result
		}
		result := append([]string{}, s.allIDs...)
		s.mu.Unlock()
		return result
	}
	if s.requiresPolicy {
		result := append([]string{}, s.allIDs...)
		s.mu.Unlock()
		return result
	}
	s.mu.Unlock()
	return append([]string{}, s.localDisabled()...)
}

// Handle scopes one validated request like RuntimeHost's PluginRegistry.run.
// Environment initialization remains the host's responsibility before this call.
func (s *PluginPolicyState) Handle(ctx context.Context, request c.Request, dispatch func(context.Context, c.Request) (any, error)) (any, error) {
	if dispatch == nil {
		panic("plugin policy requires Runtime dispatch")
	}
	if len(request.PluginPolicy) > 0 {
		policy, err := c.ParsePluginPolicy(request.PluginPolicy)
		if err != nil {
			return nil, err
		}
		ctx, err = s.WithPolicy(ctx, *policy)
		if err != nil {
			return nil, err
		}
	}
	if request.Method == "plugins.sync" {
		policy, err := c.ParsePluginPolicy(request.Params)
		if err != nil {
			return nil, err
		}
		return nil, s.Sync(*policy)
	}
	return dispatch(ctx, request)
}
