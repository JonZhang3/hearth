package runtime

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"reflect"
	"sync"
	"testing"
)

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
	// Work that outlives the request keeps its context.
	var queued context.Context
	result, err := state.Handle(context.Background(), request, func(ctx context.Context, _ c.Request) (any, error) {
		queued = ctx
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
	if !reflect.DeepEqual(state.DisabledIDs(queued), []string{"plugin"}) {
		t.Fatal("sync did not reach queued invocation")
	}
	request.PluginPolicy = json.RawMessage(`{"owner":"desktop","revision":-1,"disabled":[]}`)
	if _, err := state.Handle(context.Background(), request, func(context.Context, c.Request) (any, error) { t.Fatal("invalid policy dispatched"); return nil, nil }); err == nil {
		t.Fatal("invalid policy accepted")
	}
}
