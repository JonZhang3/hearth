package runtime

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Revocation must preserve administrator-edited ownership and unrelated key material.
func TestWindowsSSHRevocationRequiresExactOwnership(t *testing.T) {
	t.Parallel()
	const key = "ssh-ed25519 AAAAbBcC hearth-ssh:abcd"
	file := filepath.Join(t.TempDir(), "authorized_keys")
	revoke := func() error {
		cmd := exec.CommandContext(t.Context(), "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "$action='remove'\n"+sshWindowsKeys)
		cmd.Stdin = strings.NewReader(key + "\n" + file + "\n")
		return cmd.Run()
	}
	for _, line := range []string{strings.Replace(key, "hearth-ssh", "HEARTH-SSH", 1), strings.Replace(key, " ", "\t", 1), "restrict " + strings.Replace(key, " ", "   ", 1)} {
		changed := line + "\r\n"
		if err := os.WriteFile(file, []byte(changed), 0600); err != nil {
			t.Fatal(err)
		}
		if err := revoke(); err == nil {
			t.Fatal("revocation reported success after the ownership tag changed")
		}
		if data, err := os.ReadFile(file); err != nil || string(data) != changed {
			t.Fatalf("changed authorization was not preserved: %q, %v", data, err)
		}
	}

	other := strings.Replace(key, "AAAAbBcC", "AAAABBcC", 1) + "\r\n"
	if err := os.WriteFile(file, []byte(key+"\r\n"+other), 0600); err != nil {
		t.Fatal(err)
	}
	if err := revoke(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != other {
		t.Fatalf("expected only the unrelated key to survive: %q, %v", data, err)
	}
}
