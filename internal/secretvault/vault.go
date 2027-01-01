// Package secretvault seals secrets with a key that the operating system's
// protected store keeps.
package secretvault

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
	"os"
	"path/filepath"
	"strings"
)

const (
	mcpKeyringEnvelope = "hearth-mcp-v1:"
	mcpLocalEnvelope   = "hearth-mcp-local-v1:"
	mcpLocalKeyFile    = "mcp-local.key"
)

// ErrAbsent marks a system with no keyring service at all. Only
// then are secrets sealed with the local key file: any other keyring failure
// must not make a new key, or what the old key sealed could not be opened.
var ErrAbsent = errors.New("MCP keyring service is absent")

// Keyring is a protected store of the vault key. Key returns it, creating it
// when asked. Present reports whether the store exists, without prompting the
// user.
type Keyring struct {
	Key     func(root, service string, create bool) ([]byte, error)
	Present func() error
}

// System returns the store of the operating system.
func System() Keyring { return Keyring{Key: systemKey, Present: systemPresent} }

// New returns the vault of the data directory root, which seals and opens
// secrets and opens sign-in pages with browser.
func New(root string, browser func(string) error, keyring Keyring) func(string, string) (string, error) {
	if canonical, err := filepath.EvalSymlinks(root); err == nil {
		root = canonical
	}
	hash := sha256.Sum256([]byte(root))
	service := "Hearth MCP " + hex.EncodeToString(hash[:])
	return func(operation, value string) (string, error) {
		denied := errors.New("MCP_SECURE_STORAGE_UNAVAILABLE")
		switch operation {
		case "openAuthorization":
			address, err := url.Parse(value)
			if err != nil || address.Hostname() == "" || address.User != nil {
				return "", denied
			}
			local := address.Hostname() == "127.0.0.1" || address.Hostname() == "::1" || address.Hostname() == "localhost"
			if address.Scheme != "https" && (address.Scheme != "http" || !local) {
				return "", denied
			}
			return "", browser(address.String())
		case "status":
			// Where new secrets are sealed: the keyring, the local key file, or nowhere.
			switch err := keyring.Present(); {
			case err == nil:
				return "keyring", nil
			case errors.Is(err, ErrAbsent):
				return "local", nil
			default:
				log.Print(err)
				return "unavailable", nil
			}
		case "key":
			// For the Runtime, which may not read what the desktop stored.
			key, err := keyring.Key(root, service, value == "create")
			if err != nil {
				log.Print(err)
				return "", denied
			}
			defer clear(key)
			return base64.StdEncoding.EncodeToString(key), nil
		case "encrypt", "decrypt":
		default:
			return "", denied
		}
		var key []byte
		var err error
		envelope := mcpKeyringEnvelope
		switch {
		case operation == "encrypt":
			key, err = keyring.Key(root, service, true)
			if errors.Is(err, ErrAbsent) {
				envelope = mcpLocalEnvelope
				key, err = mcpLocalKey(root, true)
			}
		case strings.HasPrefix(value, mcpLocalEnvelope):
			envelope = mcpLocalEnvelope
			key, err = mcpLocalKey(root, false)
		case strings.HasPrefix(value, mcpKeyringEnvelope):
			key, err = keyring.Key(root, service, false)
		default:
			return "", denied
		}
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
		if operation == "encrypt" {
			nonce := make([]byte, aead.NonceSize())
			if _, err = rand.Read(nonce); err != nil {
				return "", denied
			}
			sealed := aead.Seal(nonce, nonce, []byte(value), []byte(service))
			return envelope + base64.StdEncoding.EncodeToString(sealed), nil
		}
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
}

// mcpLocalKey reads the key that seals secrets on a system with no keyring.
// It is kept while any secret may still carry its envelope, and two Runtimes
// creating it at once agree on one key.
func mcpLocalKey(root string, create bool) ([]byte, error) {
	path := filepath.Join(root, mcpLocalKeyFile)
	read := func() ([]byte, error) {
		value, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if len(value) != 32 {
			clear(value)
			return nil, errors.New("MCP local key is invalid")
		}
		return value, nil
	}
	value, err := read()
	if err == nil || !create || !errors.Is(err, os.ErrNotExist) {
		return value, err
	}
	secret := make([]byte, 32)
	defer clear(secret)
	if _, err = rand.Read(secret); err != nil {
		return nil, err
	}
	file, err := os.CreateTemp(root, ".mcp-local-key-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	if err = file.Chmod(0o600); err == nil {
		if _, err = file.Write(secret); err == nil {
			err = file.Sync()
		}
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	if err = os.Link(file.Name(), path); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	return read()
}
