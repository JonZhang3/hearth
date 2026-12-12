//go:build (!darwin || !cgo) && !linux && !windows

package platform

import "errors"

func mcpVaultKey(string, string, bool) ([]byte, error) {
	return nil, errors.New("MCP_SECURE_STORAGE_UNAVAILABLE")
}

func mcpKeyringPresent() error {
	return errors.New("MCP_SECURE_STORAGE_UNAVAILABLE")
}
