package plugins

import (
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
)

const (
	releaseServer = "https://api.ifhearth.dev"
	// developmentServer is the one that apps/server starts on this machine.
	developmentServer = "http://127.0.0.1:7480"
	// releaseKey is the public half of the key that signs published plugins.
	releaseKey = "pE8XtPfMKaEOt3N3UWLmQxGlEdiFhJ09IWgQA4AzC9A="
	// developmentKey is the public key of a developer, below the home directory.
	developmentKey = ".hearth-server-dev-key/plugin-catalog.pub"
)

// Server is where the app reads its plugins, and whose signatures it accepts.
type Server struct {
	Address string
	Keys    []ed25519.PublicKey
	// Development is for plugins that are being worked on: they are read again
	// each time, and one may go back to an older revision.
	Development bool
	// AppVersion leaves out the plugins that need a newer app. It is empty if the
	// version is not known.
	AppVersion string
}

// NewServer returns Hearth's own server, or that of this machine for a
// development build, so that nobody else sees a plugin before it is published.
func NewServer(development bool, appVersion, home string) *Server {
	server := &Server{Address: releaseServer, Keys: []ed25519.PublicKey{mustKey(releaseKey)}, AppVersion: appVersion}
	if !development {
		return server
	}
	// Its version is still that of the last release, which its plugins may be
	// too new for.
	server.Address, server.Development, server.AppVersion = developmentServer, true, ""
	if text, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(developmentKey))); err == nil {
		if key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(text))); err == nil && len(key) == ed25519.PublicKeySize {
			server.Keys = append(server.Keys, key)
		}
	}
	return server
}

func mustKey(text string) ed25519.PublicKey {
	key, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		panic(err)
	}
	return key
}
