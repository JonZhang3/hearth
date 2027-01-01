package runtime

import (
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const managedProviderAccountMarker = ".hearth-managed-provider-account"

// createManagedAccountDirectory creates the private directory of a new account
// with the marker that names its owner.
func createManagedAccountDirectory(path, instance, id string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	if err := os.Chmod(path, 0700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(path, managedProviderAccountMarker), []byte(instance+"\n"+id+"\n"), 0600)
}

// AssertOwnedProviderAccountPath mirrors ProviderAccountService.assertOwnedPath.
// The original contract compares lexical absolute paths, not resolved symlink
// targets; shared configuration link validation is a separate operation.
func AssertOwnedProviderAccountPath(root string, config c.ProviderInstanceConfig, accountID, candidate string) (string, error) {
	expected, err := resolveAccountPath(root, config.Kind, config.InstanceID, accountID, "auth")
	if err != nil {
		return "", err
	}
	actual, err := filepath.Abs(candidate)
	if err != nil {
		return "", err
	}
	// Accounts of an SSH host may date from hearth-relay, whose folders stay.
	legacy, err := resolveAccountPath(LegacyRelayRoot(filepath.Dir(root)), filepath.Base(root), config.Kind, config.InstanceID, accountID, "auth")
	if err != nil {
		return "", err
	}
	if !samePathText(actual, expected) && !samePathText(actual, legacy) {
		return "", errors.New("Managed Provider account path is outside its owned root.")
	}
	markerPath := filepath.Join(actual, managedProviderAccountMarker)
	if _, err := os.Stat(markerPath); err != nil {
		return "", errors.New("Managed Provider account marker is missing.")
	}
	raw, err := os.ReadFile(markerPath)
	if err != nil {
		return "", err
	}
	marker := strings.Split(trimAccountText(string(raw)), "\n")
	for i := 0; i < len(marker)-1; i++ {
		marker[i] = strings.TrimSuffix(marker[i], "\r")
	}
	if len(marker) < 2 || marker[0] != config.InstanceID || marker[1] != accountID {
		return "", errors.New("Managed Provider account marker does not match its owner.")
	}
	return actual, nil
}

// samePathText compares two absolute paths as the system does.
func samePathText(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// Node path.resolve resets earlier segments when it encounters an absolute one.
func resolveAccountPath(parts ...string) (string, error) {
	value := ""
	for _, part := range parts {
		if part == "" {
			continue
		}
		if filepath.IsAbs(part) {
			value = part
		} else {
			value = filepath.Join(value, part)
		}
	}
	return filepath.Abs(value)
}
func trimAccountText(value string) string {
	return strings.Trim(value, "\u0009\u000a\u000b\u000c\u000d\u0020\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff")
}
