//go:build (!darwin && !linux && !windows) || (darwin && !cgo)

package secretvault

import "errors"

func systemKey(string, string, bool) ([]byte, error) {
	return nil, errors.New("MCP_SECURE_STORAGE_UNAVAILABLE")
}

func systemPresent() error {
	return errors.New("MCP_SECURE_STORAGE_UNAVAILABLE")
}
