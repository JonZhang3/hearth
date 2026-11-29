package runtime

import (
	"encoding/binary"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sshTrustWire(algorithm string) []byte {
	wire := make([]byte, 4+len(algorithm)+32)
	binary.BigEndian.PutUint32(wire, uint32(len(algorithm)))
	copy(wire[4:], algorithm)
	return wire
}
func TestSSHHostTrustCannotDowngradeChangedOrRevokedKeys(t *testing.T) {
	t.Parallel()
	wire := sshTrustWire("ssh-ed25519")
	key, err := DescribeSSHHostKey(&c.SSHResolvedConfig{Hostname: "host", Port: 22}, wire)
	if err != nil {
		t.Fatal(err)
	}
	line := "host " + key.Algorithm + " " + key.Key
	for _, test := range []struct {
		name         string
		contents     []string
		policy, code string
	}{
		{"changed", []string{"host ssh-ed25519 different"}, "no", "SSH_HOST_KEY_CHANGED"},
		{"revoked overrides trusted", []string{line, "@revoked " + line}, "no", "SSH_HOST_KEY_REVOKED"},
		{"unknown strict", nil, "yes", "SSH_HOST_KEY_REQUIRED"},
		{"authority requires OpenSSH", []string{"@cert-authority " + line}, "ask", "SSH_HOST_TRUST_UNSUPPORTED"},
		{"unsupported marker", []string{"@custom " + line}, "no", "SSH_HOST_TRUST_UNSUPPORTED"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := EvaluateSSHHostTrust(key, test.contents, test.policy)
			requireSSHCode(t, err, test.code)
		})
	}
	trust, err := EvaluateSSHHostTrust(key, []string{line, "host ssh-rsa other"}, "yes")
	if err != nil || trust.Status != "trusted" {
		t.Fatal("valid matching trust lost to other algorithm")
	}
	trust, err = EvaluateSSHHostTrust(key, []string{"*,!host ssh-ed25519 different"}, "ask")
	if err != nil || trust.Status != "unknown" {
		t.Fatal("negated host entry applied to excluded destination")
	}
}
func TestSSHConfirmationIsPrivateHashedAndSeparateFromUserTrust(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	userPath := filepath.Join(root, "user_known_hosts")
	original := "# user's unchanged trust file\n"
	if err := os.WriteFile(userPath, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}
	appPath := filepath.Join(root, "app", "known_hosts")
	store := NewSSHHostTrustStore(appPath)
	config := &c.SSHResolvedConfig{Hostname: "private-host.example", Port: 2222, UserKnownHostsFiles: []string{userPath, userPath}, StrictHostKeyChecking: "ask"}
	wire := sshTrustWire("ssh-ed25519")
	trust, err := store.Inspect(config, wire)
	if err != nil || trust.Status != "unknown" {
		t.Fatal("new host was not unknown")
	}
	if err = store.Confirm(trust.Key); err != nil {
		t.Fatal(err)
	}
	config.StrictHostKeyChecking = "yes"
	trust, err = store.Inspect(config, wire)
	if err != nil || trust.Status != "trusted" {
		t.Fatalf("confirmed hashed key not trusted: %v", err)
	}
	raw, err := os.ReadFile(appPath)
	if err != nil || strings.Contains(string(raw), config.Hostname) || !strings.HasPrefix(string(raw), "|1|") {
		t.Fatal("confirmation leaked cleartext host")
	}
	info, err := os.Stat(appPath)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("application trust file permissions are not private")
	}
	unchanged, err := os.ReadFile(userPath)
	if err != nil || string(unchanged) != original {
		t.Fatal("confirmation modified user trust store")
	}
	changed := append([]byte(nil), wire...)
	changed[len(changed)-1] = 1
	_, err = store.Inspect(config, changed)
	requireSSHCode(t, err, "SSH_HOST_KEY_CHANGED")
	alias := "stable-alias"
	config.HostKeyAlias = &alias
	key, err := DescribeSSHHostKey(config, wire)
	if err != nil || key.Lookup != alias {
		t.Fatal("HostKeyAlias incorrectly used port suffix")
	}
}
func TestSSHKnownHostsReadFailuresDoNotBecomeUnknownTrust(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	path := filepath.Join(root, "large")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = file.Truncate(8*1024*1024 + 1); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	store := NewSSHHostTrustStore(filepath.Join(root, "application"))
	config := &c.SSHResolvedConfig{Hostname: "host", Port: 22, UserKnownHostsFiles: []string{path}, StrictHostKeyChecking: "ask"}
	if _, err = store.Inspect(config, sshTrustWire("ssh-ed25519")); err == nil {
		t.Fatal("oversized trust source converted to unknown-key approval")
	}
	if err = store.Confirm(SSHHostKey{Lookup: "host\nother"}); err == nil {
		t.Fatal("line-injected host lookup persisted")
	}
	if _, err = os.Stat(filepath.Join(root, "application")); !os.IsNotExist(err) {
		t.Fatal("invalid confirmation created a trust file")
	}
}
