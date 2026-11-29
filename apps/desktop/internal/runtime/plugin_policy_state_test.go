package runtime

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"reflect"
	"sync"
	"testing"
)

// A queued invocation belongs to the desktop that created it, not the desktop
// that later drains the queue; use that owner's newest policy at dispatch time.
func TestPluginPoliciesKeepQueuedInvocationOwnership(t *testing.T) {
	t.Parallel()
	state := NewPluginPolicyState([]string{"plugin"}, func() []string { return []string{} }, true)
	a, err := state.WithPolicy(context.Background(), c.PluginPolicy{Owner: "a", Revision: 1, Disabled: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := state.WithPolicy(context.Background(), c.PluginPolicy{Owner: "b", Revision: 1, Disabled: []string{"plugin"}})
	if err != nil {
		t.Fatal(err)
	}
	state.BindInvocation(a, "thread-a")
	state.BindInvocation(b, "thread-b")
	if len(state.DisabledIDs(state.ForInvocation(b, "thread-a"))) != 0 {
		t.Fatal("draining caller replaced invocation owner")
	}
	if !reflect.DeepEqual(state.DisabledIDs(state.ForInvocation(a, "thread-b")), []string{"plugin"}) {
		t.Fatal("disabled invocation inherited another desktop")
	}
	updated := c.PluginPolicy{Owner: "a", Revision: 2, Disabled: []string{"plugin"}}
	if err := state.Sync(updated); err != nil {
		t.Fatal(err)
	}
	updated.Disabled[0] = "mutated-after-sync"
	for _, revision := range []uint64{1, 2} {
		if err := state.Sync(c.PluginPolicy{Owner: "a", Revision: revision, Disabled: []string{}}); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(state.DisabledIDs(state.ForInvocation(b, "thread-a")), []string{"plugin"}) {
		t.Fatal("queued invocation ignored newer policy")
	}
	if !reflect.DeepEqual(state.DisabledIDs(state.ForInvocation(a, "unknown-restored")), []string{"plugin"}) {
		t.Fatal("restored invocation inherited draining owner")
	}
	state.ReleaseInvocation("thread-a")
	if !reflect.DeepEqual(state.DisabledIDs(state.ForInvocation(a, "thread-a")), []string{"plugin"}) {
		t.Fatal("released invocation kept policy access")
	}
}

// Policy context must remain isolated across asynchronous work. Sync cannot
// overwrite shared local preferences, and a restarted relay starts fail-closed.
func TestPluginPolicyAsyncIsolationAndRestart(t *testing.T) {
	t.Parallel()
	local := []string{"local-disabled"}
	state := NewPluginPolicyState([]string{"plugin"}, func() []string { return local }, false)
	a, _ := state.WithPolicy(context.Background(), c.PluginPolicy{Owner: "a", Revision: 0, Disabled: []string{}})
	b, _ := state.WithPolicy(context.Background(), c.PluginPolicy{Owner: "b", Revision: 0, Disabled: []string{"plugin"}})
	var group sync.WaitGroup
	group.Add(2)
	go func() {
		defer group.Done()
		for i := 0; i < 100; i++ {
			if len(state.DisabledIDs(a)) != 0 {
				t.Error("owner a inherited owner b policy")
				return
			}
		}
	}()
	go func() {
		defer group.Done()
		for i := 0; i < 100; i++ {
			if !reflect.DeepEqual(state.DisabledIDs(b), []string{"plugin"}) {
				t.Error("owner b policy escaped")
				return
			}
		}
	}()
	group.Wait()
	if !reflect.DeepEqual(state.DisabledIDs(context.Background()), local) {
		t.Fatal("remote policy overwrote local preference")
	}
	result := state.DisabledIDs(b)
	result[0] = "caller mutation"
	if state.DisabledIDs(b)[0] != "plugin" {
		t.Fatal("returned policy exposed mutable state")
	}
	restarted := NewPluginPolicyState([]string{"plugin"}, func() []string { return nil }, true)
	if !reflect.DeepEqual(restarted.DisabledIDs(a), []string{"plugin"}) {
		t.Fatal("new registry reused another instance's policy context")
	}
	supplied, err := restarted.WithPolicy(context.Background(), c.PluginPolicy{Owner: "a", Revision: 0, Disabled: []string{}})
	if err != nil || len(restarted.DisabledIDs(supplied)) != 0 {
		t.Fatal("fresh desktop policy not applied", err)
	}
}

// Incoming policy affects only its dispatched operation. Explicit sync updates
// that owner's queued work without enabling policy-free requests on the relay.
func TestPluginPolicyRequestScopeAndSync(t *testing.T) {
	t.Parallel()
	state := NewPluginPolicyState([]string{"plugin"}, func() []string { return nil }, true)
	request := c.Request{Method: "fixture.bind", PluginPolicy: json.RawMessage(`{"owner":"desktop","revision":1,"disabled":[]}`)}
	result, err := state.Handle(context.Background(), request, func(ctx context.Context, _ c.Request) (any, error) {
		state.BindInvocation(ctx, "queued")
		return state.DisabledIDs(ctx), nil
	})
	if err != nil || len(result.([]string)) != 0 {
		t.Fatal(result, err)
	}
	if len(state.DisabledIDs(context.Background())) != 1 {
		t.Fatal("request policy escaped its scope")
	}
	_, err = state.Handle(context.Background(), c.Request{Method: "plugins.sync", Params: json.RawMessage(`{"owner":"desktop","revision":2,"disabled":["plugin"]}`)}, func(context.Context, c.Request) (any, error) { t.Fatal("sync bypassed policy owner"); return nil, nil })
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(state.DisabledIDs(state.ForInvocation(context.Background(), "queued")), []string{"plugin"}) {
		t.Fatal("sync did not reach queued invocation")
	}
	request.PluginPolicy = json.RawMessage(`{"owner":"desktop","revision":-1,"disabled":[]}`)
	if _, err := state.Handle(context.Background(), request, func(context.Context, c.Request) (any, error) { t.Fatal("invalid policy dispatched"); return nil, nil }); err == nil {
		t.Fatal("invalid policy accepted")
	}
}
