package platform

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log"
	"net/url"
	"path/filepath"
	"strings"
)

// NewMcpVault returns the native host's private storage and browser dispatch.
func NewMcpVault(root string, browser func(string) error) func(string, string) (string, error) {
	if canonical, err := filepath.EvalSymlinks(root); err == nil {
		root = canonical
	}
	hash := sha256.Sum256([]byte(root))
	service := "Hearth Native MCP " + hex.EncodeToString(hash[:])
	const envelope = "hearth-native-mcp-v1:"
	return func(operation, value string) (string, error) {
		denied := errors.New("MCP_SECURE_STORAGE_UNAVAILABLE")
		if operation == "openAuthorization" {
			address, err := url.Parse(value)
			if err != nil || address.Hostname() == "" || address.User != nil {
				return "", denied
			}
			local := address.Hostname() == "127.0.0.1" || address.Hostname() == "::1" || address.Hostname() == "localhost"
			if address.Scheme != "https" && (address.Scheme != "http" || !local) {
				return "", denied
			}
			return "", browser(address.String())
		}
		if operation == "decrypt" && !strings.HasPrefix(value, envelope) {
			return decryptLegacyMcpVault(value)
		}
		if operation != "encrypt" && operation != "decrypt" {
			return "", denied
		}
		key, err := mcpVaultKey(root, service, operation == "encrypt")
		if err != nil {
			log.Print(err)
			return "", denied
		}
		defer clear(key)
		block, err := aes.NewCipher(key)
		if err != nil {
			return "", denied
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return "", denied
		}
		switch operation {
		case "encrypt":
			nonce := make([]byte, aead.NonceSize())
			if _, err = rand.Read(nonce); err != nil {
				return "", denied
			}
			sealed := aead.Seal(nonce, nonce, []byte(value), []byte(service))
			return envelope + base64.StdEncoding.EncodeToString(sealed), nil
		case "decrypt":
			sealed, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, envelope))
			if err != nil || len(sealed) < aead.NonceSize() {
				return "", denied
			}
			raw, err := aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], []byte(service))
			if err != nil {
				return "", denied
			}
			return string(raw), nil
		}
		return "", denied
	}
}
