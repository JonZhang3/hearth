//go:build !darwin || !cgo

package platform

import "errors"

func decryptLegacyMcpVault(string) (string, error) {
	return "", errors.New("Unsupported MCP encryption envelope")
}
