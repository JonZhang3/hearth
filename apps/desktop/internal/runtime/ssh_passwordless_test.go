package runtime

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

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
	connections := NewSSHConnectionManager(targets, events, "unused", OpenSSHConnector("unused", nil))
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
