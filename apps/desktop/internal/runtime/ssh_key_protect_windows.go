package runtime

import (
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// protectManagedKeys leaves the directory of a private key, and the files in it,
// to its user and the system alone. OpenSSH refuses a key others can read.
func protectManagedKeys(dir string) error {
	account, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	user := account.User.Sid
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return err
	}
	// Protected, so it takes no rule from above; both rules pass on to the files.
	private, err := windows.SecurityDescriptorFromString(fmt.Sprintf("D:P(A;OICI;FA;;;%s)(A;OICI;FA;;;SY)", user))
	if err != nil {
		return err
	}
	rules, _, err := private.DACL()
	if err != nil {
		return err
	}
	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, user, nil, rules, nil); err != nil {
		return err
	}
	if err := checkPrivate(dir, user, system); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	// No rule of its own, which differs from no list: that would admit everyone.
	inherited, err := windows.SecurityDescriptorFromString("D:")
	if err != nil {
		return err
	}
	none, _, err := inherited.DACL()
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.UNPROTECTED_DACL_SECURITY_INFORMATION, nil, nil, none, nil); err != nil {
			return err
		}
		if err := checkPrivate(path, user, system); err != nil {
			return err
		}
	}
	return nil
}

// checkPrivate reads the rules of path back: some file systems accept a change
// and drop it.
func checkPrivate(path string, allowed ...*windows.SID) error {
	security, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	rules, _, err := security.DACL()
	if err != nil {
		return err
	}
	open := fmt.Errorf("others can access %s", path)
	if rules == nil {
		return open
	}
	for i := range uint32(rules.AceCount) {
		var rule *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(rules, i, &rule); err != nil {
			return err
		}
		sid := (*windows.SID)(unsafe.Pointer(&rule.SidStart))
		if rule.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || !sid.Equals(allowed[0]) && !sid.Equals(allowed[1]) {
			return open
		}
	}
	return nil
}
