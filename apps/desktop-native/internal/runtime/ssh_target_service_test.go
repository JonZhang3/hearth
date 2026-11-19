package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

type targetLifecycleFixture struct {
	idle, connection, forget func(string) error
	closed                   []string
}

func (f *targetLifecycleFixture) AssertPasswordlessIdle(id string) error    { return f.idle(id) }
func (f *targetLifecycleFixture) AssertConnectionRemovable(id string) error { return f.connection(id) }
func (f *targetLifecycleFixture) ForgetPasswordless(_ context.Context, id string) error {
	return f.forget(id)
}
func (f *targetLifecycleFixture) CloseBrowserHost(id string) { f.closed = append(f.closed, id) }
func targetServiceRequest(t *testing.T, method string, input any) c.Request {
	t.Helper()
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	return c.Request{Kind: "request", ID: "request", Method: method, Params: raw}
}

func TestSSHTargetRemovalRestoresProfileWhenAuthorizationCleanupFails(t *testing.T) {
	storage, _ := sqliteFixture(t)
	manager := NewSSHTargetManager(storage)
	identity := "/original/key"
	target, err := manager.Add(c.SSHTargetFields{Label: "Original", Source: "manual", Host: "host.invalid", Port: 22, Username: "user", IdentityFile: &identity})
	if err != nil {
		t.Fatal(err)
	}
	failure := errors.New("key metadata cleanup failed")
	trace := []string{}
	lifecycle := &targetLifecycleFixture{
		idle: func(id string) error {
			if id != target.ID {
				t.Fatal("checked wrong authorization owner")
			}
			trace = append(trace, "idle")
			return nil
		},
		connection: func(id string) error {
			if id != target.ID {
				t.Fatal("checked wrong connection")
			}
			trace = append(trace, "connection")
			return nil
		},
		forget: func(id string) error {
			trace = append(trace, "forget")
			value, err := storage.GetSSHTarget(id)
			if err != nil || value != nil {
				t.Fatal("cleanup did not follow target removal")
			}
			return failure
		},
	}
	service := NewSSHTargetService(manager, NewSSHConfigDiscovery(filepath.Join(t.TempDir(), "config")), lifecycle)
	request := targetServiceRequest(t, "sshTarget.remove", map[string]string{"id": target.ID})
	_, err = service.Handle(context.Background(), request)
	if !errors.Is(err, failure) {
		t.Fatalf("lost cleanup failure: %v", err)
	}
	restored, err := manager.Require(target.ID)
	if err != nil || !reflect.DeepEqual(restored, target) {
		t.Fatal("failed cleanup did not restore the exact profile")
	}
	if len(lifecycle.closed) != 0 || !reflect.DeepEqual(trace, []string{"idle", "connection", "forget"}) {
		t.Fatal("cleanup order changed or Browser ownership closed on failure")
	}
	lifecycle.forget = func(id string) error {
		if id != target.ID {
			t.Fatal("cleanup owner changed")
		}
		return nil
	}
	result, err := service.Handle(context.Background(), request)
	if err != nil || !result.(c.SSHTargetRemoveResult).Removed || len(lifecycle.closed) != 1 || lifecycle.closed[0] != target.ID {
		t.Fatal("successful removal did not close the Browser owner")
	}
}

func TestSSHTargetMutationGuardsPreventWritesAndConfigImports(t *testing.T) {
	storage, _ := sqliteFixture(t)
	manager := NewSSHTargetManager(storage)
	target, err := manager.Add(c.SSHTargetFields{Label: "Original", Source: "manual", Host: "host.invalid", Port: 22, Username: "user"})
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "config")
	if err = os.WriteFile(config, []byte("Host new-import\n"), 0600); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("active authentication")
	lifecycle := &targetLifecycleFixture{idle: func(string) error { return failure }, connection: func(string) error { t.Fatal("connection guard reached after authentication rejection"); return nil }, forget: func(string) error { t.Fatal("cleanup reached after rejection"); return nil }}
	service := NewSSHTargetService(manager, NewSSHConfigDiscovery(config), lifecycle)
	for _, request := range []c.Request{
		targetServiceRequest(t, "sshTarget.update", map[string]any{"id": target.ID, "patch": map[string]string{"host": "wrong.invalid"}}),
		targetServiceRequest(t, "sshTarget.remove", map[string]string{"id": target.ID}),
		targetServiceRequest(t, "sshTarget.importConfig", map[string]any{"aliases": []string{"new-import"}}),
	} {
		if _, err = service.Handle(context.Background(), request); !errors.Is(err, failure) {
			t.Fatalf("guard failure lost: %v", err)
		}
	}
	saved, err := manager.Require(target.ID)
	if err != nil || !reflect.DeepEqual(saved, target) {
		t.Fatal("rejected operation changed original target")
	}
	all, err := manager.List()
	if err != nil || len(all) != 1 {
		t.Fatal("guarded import created a target")
	}
	lifecycle.idle = func(string) error { return nil }
	lifecycle.connection = func(string) error { return failure }
	_, err = service.Handle(context.Background(), targetServiceRequest(t, "sshTarget.remove", map[string]string{"id": target.ID}))
	if !errors.Is(err, failure) {
		t.Fatal("connected target was removable")
	}
}

func TestSSHTargetRPCRejectsMalformedSelectionBeforeLifecycleEffects(t *testing.T) {
	storage, _ := sqliteFixture(t)
	manager := NewSSHTargetManager(storage)
	lifecycle := &targetLifecycleFixture{idle: func(string) error { t.Fatal("invalid request reached lifecycle"); return nil }, connection: func(string) error { t.Fatal("invalid request reached connection"); return nil }, forget: func(string) error { t.Fatal("invalid request reached cleanup"); return nil }}
	service := NewSSHTargetService(manager, NewSSHConfigDiscovery(filepath.Join(t.TempDir(), "absent")), lifecycle)
	aliases := make([]string, 101)
	for i := range aliases {
		aliases[i] = "host"
	}
	for _, request := range []c.Request{
		targetServiceRequest(t, "sshTarget.importConfig", map[string]any{"aliases": aliases}),
		targetServiceRequest(t, "sshTarget.importConfig", map[string]any{"aliases": nil}),
		targetServiceRequest(t, "sshTarget.update", map[string]any{"id": "host", "patch": map[string]any{"host": nil}}),
		targetServiceRequest(t, "sshTarget.remove", map[string]string{"id": ""}),
	} {
		if _, err := service.Handle(context.Background(), request); err == nil {
			t.Fatal("invalid target mutation accepted")
		}
	}
}
