package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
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
	t.Parallel()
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
	t.Parallel()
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
	} {
		if _, err = service.Handle(context.Background(), request); !errors.Is(err, failure) {
			t.Fatalf("guard failure lost: %v", err)
		}
	}
	saved, err := manager.Require(target.ID)
	if err != nil || !reflect.DeepEqual(saved, target) {
		t.Fatal("rejected operation changed original target")
	}
	request := targetServiceRequest(t, "sshTarget.importConfig", map[string]any{"aliases": []string{"NEW-IMPORT"}})
	if _, err = service.Handle(t.Context(), request); err != nil {
		t.Fatalf("unrelated busy manual profile blocked a new alias: %v", err)
	}
	if err = os.WriteFile(config, []byte("Host fresh\nHost new-import\n HostName changed.invalid\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Handle(t.Context(), targetServiceRequest(t, "sshTarget.importConfig", map[string]any{})); !errors.Is(err, failure) {
		t.Fatalf("busy selected profile allowed import: %v", err)
	}
	all, err := manager.List()
	if err != nil || len(all) != 2 {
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
	t.Parallel()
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

// A restart after remote installation must preserve enough information to revoke
// exactly the interrupted key, without enabling it or accepting another profile's ID.
func TestSSHPasswordlessInterruptedAuthorizationRecovery(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	targets := NewSSHTargetManager(storage)
	target, err := targets.Add(c.SSHTargetFields{Label: "Host", Host: "isolated.invalid", Username: "owner", Port: 22, Source: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	events, _ := NewRuntimeEventBus("ssh-recovery")
	connections := NewSSHConnectionManager(targets, events, "unused", OpenSSHConnector("unused"))
	defer connections.Close()
	root := t.TempDir()
	manager := NewSSHPasswordless(root, "unused", targets, connections)
	op, phase := uuid.NewString(), "verification"
	r := sshKeyRecord{SSHPasswordlessAuthorization: c.SSHPasswordlessAuthorization{ID: uuid.NewString(), ConnectionProfileID: target.ID, Host: target.Host, Port: 22, Username: "owner", Status: "configuring", OperationID: &op, Phase: &phase, RemoteMayContainKey: true}, Target: *target, AuthorizationPath: "/home/owner/.ssh/authorized_keys", PublicKey: "fixture"}
	if err = manager.save(r); err != nil {
		t.Fatal(err)
	}
	manager.Close()
	recovered := NewSSHPasswordless(root, "unused", targets, connections)
	defer recovered.Close()
	records := recovered.forHost(target.ID)
	if len(records) != 1 || records[0].Status != "failed" || records[0].Enabled || records[0].OperationID != nil || !records[0].RemoteMayContainKey || records[0].AuthorizationPath != r.AuthorizationPath || records[0].PublicKey != r.PublicKey {
		t.Fatalf("lost interrupted authorization %#v", records)
	}
	if err = recovered.Run(context.Background(), target.ID, "revoke", uuid.NewString()); err == nil {
		t.Fatal("accepted a different authorization ID")
	}
	if records, err := recovered.List(); err != nil || len(records) != 1 {
		t.Fatal("discarded original recovery record")
	}
}

// A damaged public-key sidecar must not change the key that gets installed, and
// replacing a private key must not transfer an existing remote authorization.
func TestSSHPasswordlessKeyOwnershipSurvivesRetry(t *testing.T) {
	t.Parallel()
	if FindSystemSSH() == "" {
		t.Skip("system OpenSSH unavailable")
	}
	dir := t.TempDir()
	record := sshKeyRecord{SSHPasswordlessAuthorization: c.SSHPasswordlessAuthorization{ID: uuid.NewString()}}
	if err := prepareManagedKey(context.Background(), dir, &record); err != nil {
		t.Fatal(err)
	}
	original := record.PublicKey
	if err := os.WriteFile(filepath.Join(dir, "identity.pub"), []byte("unrelated public key"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := prepareManagedKey(context.Background(), dir, &record); err != nil || record.PublicKey != original {
		t.Fatal("changed the remote key on retry", err)
	}
	other := t.TempDir()
	replacement := sshKeyRecord{SSHPasswordlessAuthorization: c.SSHPasswordlessAuthorization{ID: uuid.NewString()}}
	if err := prepareManagedKey(context.Background(), other, &replacement); err != nil {
		t.Fatal(err)
	}
	if err := prepareManagedKey(context.Background(), other, &record); err == nil || record.PublicKey != original {
		t.Fatal("adopted another private key")
	}
}
