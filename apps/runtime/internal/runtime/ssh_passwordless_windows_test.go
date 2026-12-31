package runtime

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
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

// A private key that another account can read is not private, whatever the
// folder above it or an earlier copy allowed.
func TestWindowsManagedKeysAdmitOnlyTheirUser(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "keys ' $x")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	identity := filepath.Join(dir, "identity")
	if err := os.WriteFile(identity, []byte("key"), 0600); err != nil {
		t.Fatal(err)
	}
	account, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		t.Fatal(err)
	}
	everyone, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	rules, _, err := everyone.DACL()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, identity} {
		if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, rules, nil); err != nil {
			t.Fatal(err)
		}
		if checkPrivate(path, account.User.Sid, system) == nil {
			t.Fatalf("%s is open to everyone, and passes as private", path)
		}
	}
	if err := protectManagedKeys(dir); err != nil {
		t.Fatal(err)
	}
	// A key created later takes the rules of its folder.
	later := filepath.Join(dir, "later")
	if err := os.WriteFile(later, []byte("key"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, identity, later} {
		if err := checkPrivate(path, account.User.Sid, system); err != nil {
			t.Fatal(err)
		}
		if _, err := os.ReadFile(identity); err != nil {
			t.Fatalf("the user lost access: %v", err)
		}
	}
}
