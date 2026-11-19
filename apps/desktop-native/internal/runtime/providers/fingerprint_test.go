package providers

import (
	"os"
	"path/filepath"
	"testing"
)

// Credential changes and last-wins environment bindings must invalidate model
// availability cached for another account, without storing the credential itself.
func TestCodexFingerprintFollowsEffectiveCredentials(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "codex")
	if err := os.WriteFile(binary, []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	selected := Executable{Path: binary, RealPath: binary}
	base := []string{"CODEX_HOME=" + root, "API_KEY=first", "API_KEY=second"}
	first, err := codexFingerprint(selected, root, base)
	if err != nil {
		t.Fatal(err)
	}
	swapped, err := codexFingerprint(selected, root, []string{"CODEX_HOME=" + root, "API_KEY=second", "API_KEY=first"})
	if err != nil {
		t.Fatal(err)
	}
	if first == swapped {
		t.Fatal("changed effective secret retained cached identity")
	}
	if err := os.WriteFile(filepath.Join(root, "auth.json"), []byte(`{"token":"new-account"}`), 0600); err != nil {
		t.Fatal(err)
	}
	changed, err := codexFingerprint(selected, root, base)
	if err != nil {
		t.Fatal(err)
	}
	if first == changed {
		t.Fatal("changed credential file retained cached identity")
	}
}

// Relative Provider homes must track the child process account, even when the
// Runtime itself was launched from another directory.
func TestCodexFingerprintRelativeHomeOwnsCredentials(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "codex")
	if err := os.WriteFile(binary, []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "account")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	selected := Executable{Path: binary, RealPath: binary}
	env := []string{"CODEX_HOME=account"}
	first, err := codexFingerprint(selected, root, env)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "auth.json"), []byte(`{"token":"changed"}`), 0600); err != nil {
		t.Fatal(err)
	}
	changed, err := codexFingerprint(selected, root, env)
	if err != nil {
		t.Fatal(err)
	}
	if first == changed {
		t.Fatal("relative home reused another account catalog")
	}
}
