package main

import (
	"encoding/base64"
	"errors"
	"runtime"
	"slices"
	"sync"

	"github.com/JonZhang3/hearth/internal/secretvault"
)

// openVault returns the vault this Runtime seals secrets with. The desktop
// opens sign-in pages.
func openVault(root string, clients *clients) func(string, string) (string, error) {
	keyring := secretvault.System()
	if runtime.GOOS == "darwin" {
		// The Keychain gives an item without a question only to the program
		// that made it, which is the desktop.
		keyring.Key = desktopKey(clients.callHost, keyring.Key)
	}
	return secretvault.New(root, func(address string) error {
		_, connected, err := clients.callHost("openAuthorization", address)
		if err == nil && !connected {
			err = errors.New("open Hearth to sign in")
		}
		return err
	}, keyring)
}

// desktopKey asks the desktop for the vault key and keeps it for the time after
// the desktop quits. Without a desktop it asks the system itself.
func desktopKey(call func(operation, value string) (string, bool, error), system func(root, service string, create bool) ([]byte, error)) func(root, service string, create bool) ([]byte, error) {
	var mu sync.Mutex
	var known []byte
	return func(root, service string, create bool) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		if known != nil {
			return slices.Clone(known), nil // The vault clears what it gets.
		}
		mode := ""
		if create {
			mode = "create"
		}
		encoded, connected, err := call("key", mode)
		if err != nil {
			return nil, err
		}
		var key []byte
		if connected {
			key, err = base64.StdEncoding.DecodeString(encoded)
		} else {
			key, err = system(root, service, create)
		}
		if err != nil {
			return nil, err
		}
		known = slices.Clone(key)
		return key, nil
	}
}
