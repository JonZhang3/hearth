package secretvault

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// Saved MCP secrets open only with the key in mcp.key. The key must survive a
// restart, and must be one key even when two callers create it at once.
func TestWindowsMcpVaultKeepsOneKey(t *testing.T) {
	root := t.TempDir()
	var wait sync.WaitGroup
	keys := make([][]byte, 8)
	for i := range keys {
		wait.Go(func() {
			key, err := systemKey(root, "hearth", true)
			if err != nil {
				t.Error(err)
			}
			keys[i] = key
		})
	}
	wait.Wait()
	for _, key := range keys {
		if len(key) != 32 || !bytes.Equal(key, keys[0]) {
			t.Fatal("concurrent callers got different keys")
		}
	}
	stored, err := os.ReadFile(filepath.Join(root, "mcp.key"))
	if err != nil || bytes.Contains(stored, keys[0]) {
		t.Fatal("the key is not protected on disk", err)
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 1 {
		t.Fatal("temporary key files were left behind", files, err)
	}

	// A vault seals its key for its own service, so it needs its own folder.
	root = t.TempDir()
	sealed := vaultCall(t, New(root, nil, System()), "encrypt", "token")
	if opened := vaultCall(t, New(root, nil, System()), "decrypt", sealed); opened != "token" {
		t.Fatalf("the secret opened as %q after a restart", opened)
	}
}

// A key file that Windows cannot open, as one copied from another user, may
// still open for its owner. Replacing it would lose every saved secret.
func TestWindowsMcpVaultNeverReplacesAnUnreadableKey(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "mcp.key")
	if _, err := systemKey(root, "another service", true); err != nil {
		t.Fatal(err)
	}
	foreign, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{"foreign": foreign, "damaged": foreign[:len(foreign)/2], "empty": {}} {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := New(root, nil, System())("encrypt", "token"); err == nil {
			t.Errorf("%s key was accepted", name)
		}
		if kept, err := os.ReadFile(path); err != nil || !bytes.Equal(kept, content) {
			t.Errorf("%s key was replaced: %v", name, err)
		}
	}
}
