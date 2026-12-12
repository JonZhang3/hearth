//go:build linux

package platform

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
)

// These run against the session's real Secret Service and change it, so they
// run only when asked: HEARTH_RUN_SECRET_SERVICE_TESTS=present on a session
// with an unlocked keyring (and secret-tool), or =absent on one without any
// Secret Service.
func secretServiceMode(t *testing.T) string {
	mode := os.Getenv("HEARTH_RUN_SECRET_SERVICE_TESTS")
	if mode == "" {
		t.Skip("set HEARTH_RUN_SECRET_SERVICE_TESTS=present or absent to use the session's Secret Service")
	}
	return mode
}

// A key the earlier secret-tool build stored is still the key, and a key this
// build stores is one that build would find, so existing secrets keep opening
// across the upgrade in either direction.
func TestMcpVaultKeyringKeepsKeysAcrossSecretToolBuilds(t *testing.T) {
	if secretServiceMode(t) != "present" {
		t.Skip("needs a Secret Service")
	}
	stored := bytes.Repeat([]byte{3}, 32)
	service := "Hearth MCP test " + t.Name()
	store := exec.Command("secret-tool", "store", "--label=Hearth MCP", "application", "Hearth", "store", service)
	store.Stdin = strings.NewReader(base64.StdEncoding.EncodeToString(stored))
	if output, err := store.CombinedOutput(); err != nil {
		t.Fatalf("secret-tool store: %v %s", err, output)
	}
	key, err := mcpVaultKey("", service, false)
	if err != nil || !bytes.Equal(key, stored) {
		t.Fatalf("key stored by secret-tool read as %x: %v", key, err)
	}

	created := service + " created"
	key, err = mcpVaultKey("", created, true)
	if err != nil || len(key) != 32 {
		t.Fatalf("could not create a key: %v", err)
	}
	output, err := exec.Command("secret-tool", "lookup", "application", "Hearth", "store", created).Output()
	if err != nil {
		t.Fatal(err)
	}
	if found, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(string(output))); !bytes.Equal(found, key) {
		t.Fatal("secret-tool reads a different key than this build stored")
	}
	again, err := mcpVaultKey("", created, true)
	if err != nil || !bytes.Equal(again, key) {
		t.Fatal("creating again replaced the stored key", err)
	}
}

// A locked keyring the user cannot unlock fails the request. It must never
// get a second key, or the secrets the first one sealed would not open.
func TestMcpVaultLockedKeyringKeepsItsKey(t *testing.T) {
	if secretServiceMode(t) != "present" {
		t.Skip("needs a Secret Service")
	}
	service := "Hearth MCP test " + t.Name()
	key, err := mcpVaultKey("", service, true)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	var collection dbus.ObjectPath
	object := conn.Object(secretServiceName, secretServicePath)
	if err = object.Call(secretAPI+".Service.ReadAlias", 0, "default").Store(&collection); err != nil {
		t.Fatal(err)
	}
	var locked []dbus.ObjectPath
	var prompt dbus.ObjectPath
	if err = object.Call(secretAPI+".Service.Lock", 0, []dbus.ObjectPath{collection}).Store(&locked, &prompt); err != nil {
		t.Fatal(err)
	}
	// Without a display no one can answer the unlock prompt.
	ctx, cancel := context.WithTimeout(context.Background(), secretCallTimeout)
	defer cancel()
	got, err := mcpVaultKey("", service, true)
	if err == nil && !bytes.Equal(got, key) {
		t.Fatal("a locked keyring was given a second key")
	}
	if errors.Is(err, errMcpKeyringAbsent) {
		t.Fatal("a locked keyring was reported as absent")
	}
	var unlocked, still []dbus.ObjectPath
	if err = object.CallWithContext(ctx, secretAPI+".Service.SearchItems", 0, map[string]string{"application": "Hearth", "store": service}).Store(&unlocked, &still); err != nil {
		t.Fatal(err)
	}
	if len(unlocked)+len(still) != 1 {
		t.Fatalf("a locked keyring holds %d keys for one store", len(unlocked)+len(still))
	}
}

// With no Secret Service at all, MCP secrets still work, sealed with the
// local key, and the settings page is told so.
func TestMcpVaultWithoutSecretServiceUsesLocalKey(t *testing.T) {
	if secretServiceMode(t) != "absent" {
		t.Skip("needs a session without a Secret Service")
	}
	if err := mcpKeyringPresent(); !errors.Is(err, errMcpKeyringAbsent) {
		t.Fatalf("missing Secret Service reported as %v", err)
	}
	vault := NewMcpVault(t.TempDir(), nil)
	if status, _ := vault("status", ""); status != "local" {
		t.Fatalf("status is %q", status)
	}
	sealed, err := vault("encrypt", "token")
	if err != nil || !strings.HasPrefix(sealed, mcpLocalEnvelope) {
		t.Fatalf("sealed as %q: %v", sealed, err)
	}
	if opened, err := vault("decrypt", sealed); err != nil || opened != "token" {
		t.Fatalf("opened as %q: %v", opened, err)
	}
}
