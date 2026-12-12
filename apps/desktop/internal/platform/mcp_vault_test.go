package platform

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeKeyring is a host key store whose availability a test controls.
type fakeKeyring struct {
	err error
	key []byte
}

func (f *fakeKeyring) keyring() mcpKeyring {
	return mcpKeyring{
		key: func(_, _ string, create bool) ([]byte, error) {
			if f.err != nil {
				return nil, f.err
			}
			if f.key == nil {
				if !create {
					return nil, errors.New("missing")
				}
				f.key = bytes.Repeat([]byte{7}, 32)
			}
			return bytes.Clone(f.key), nil
		},
		present: func() error { return f.err },
	}
}

func vaultCall(t *testing.T, vault func(string, string) (string, error), operation, value string) string {
	t.Helper()
	result, err := vault(operation, value)
	if err != nil {
		t.Fatalf("%s: %v", operation, err)
	}
	return result
}

// Without any keyring service, MCP secrets are sealed with a private local
// key, and the settings page can say so. When a keyring appears later, new
// secrets go to it, and what the local key sealed still opens.
func TestMcpVaultUsesLocalKeyOnlyWithoutKeyringAndKeepsItsSecrets(t *testing.T) {
	root := t.TempDir()
	keyring := &fakeKeyring{err: errMcpKeyringAbsent}
	vault := newMcpVault(root, nil, keyring.keyring())
	if status := vaultCall(t, vault, "status", ""); status != "local" {
		t.Fatalf("status without a keyring is %q", status)
	}
	sealed := vaultCall(t, vault, "encrypt", "token")
	if !strings.HasPrefix(sealed, mcpLocalEnvelope) {
		t.Fatalf("secret without a keyring sealed as %q", sealed)
	}
	info, err := os.Stat(filepath.Join(root, mcpLocalKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("local key is readable by others: %v", info.Mode())
	}

	keyring.err = nil
	if status := vaultCall(t, vault, "status", ""); status != "keyring" {
		t.Fatalf("status with a keyring is %q", status)
	}
	if fresh := vaultCall(t, vault, "encrypt", "token"); !strings.HasPrefix(fresh, mcpKeyringEnvelope) {
		t.Fatalf("secret with a keyring sealed as %q", fresh)
	}
	if opened := vaultCall(t, vault, "decrypt", sealed); opened != "token" {
		t.Fatalf("local secret opened as %q after a keyring appeared", opened)
	}
}

// A keyring that exists but fails (locked, unlock dismissed, timed out) must
// not get a new key, here or in a local file: the secrets it sealed would
// never open again. The settings page reports the storage as unavailable.
func TestMcpVaultNeverReplacesAFailingKeyring(t *testing.T) {
	root := t.TempDir()
	keyring := &fakeKeyring{}
	vault := newMcpVault(root, nil, keyring.keyring())
	sealed := vaultCall(t, vault, "encrypt", "token")
	original := bytes.Clone(keyring.key)

	keyring.err = errors.New("MCP keyring prompt was dismissed")
	if _, err := vault("encrypt", "other"); err == nil {
		t.Fatal("a failing keyring still sealed a secret")
	}
	if _, err := vault("decrypt", sealed); err == nil {
		t.Fatal("a failing keyring still opened a secret")
	}
	if status := vaultCall(t, vault, "status", ""); status != "unavailable" {
		t.Fatalf("status with a failing keyring is %q", status)
	}
	if _, err := os.Stat(filepath.Join(root, mcpLocalKeyFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a failing keyring fell back to a local key", err)
	}

	keyring.err = nil
	if !bytes.Equal(keyring.key, original) {
		t.Fatal("a failing keyring was given a new key")
	}
	if opened := vaultCall(t, vault, "decrypt", sealed); opened != "token" {
		t.Fatalf("secret opened as %q once the keyring recovered", opened)
	}
}
