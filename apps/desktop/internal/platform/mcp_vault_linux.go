//go:build linux

package platform

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	secretServiceName = "org.freedesktop.secrets"
	secretServicePath = dbus.ObjectPath("/org/freedesktop/secrets")
	secretAPI         = "org.freedesktop.Secret"
	secretNoPath      = dbus.ObjectPath("/")
	// A call that does not answer fails; a prompt waits for the user.
	secretCallTimeout   = 10 * time.Second
	secretPromptTimeout = 2 * time.Minute
)

// secretValue is the Secret Service's (oayays) secret.
type secretValue struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

type secretClient struct {
	conn    *dbus.Conn
	session dbus.ObjectPath
}

// mcpVaultKey keeps the key in the Secret Service under the attributes the
// earlier secret-tool build wrote, so its key is still found.
func mcpVaultKey(_ string, service string, create bool) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), secretPromptTimeout)
	defer cancel()
	client, err := openSecretService(ctx)
	if err != nil {
		return nil, err
	}
	defer client.close()
	attributes := map[string]string{"application": "Hearth", "store": service}
	key, found, err := client.read(ctx, attributes)
	if err != nil || found {
		return key, err
	}
	if !create {
		return nil, errors.New("MCP keyring key is missing")
	}
	secret := make([]byte, 32)
	defer clear(secret)
	if _, err = rand.Read(secret); err != nil {
		return nil, err
	}
	if err = client.create(ctx, attributes, base64.StdEncoding.EncodeToString(secret)); err != nil {
		return nil, err
	}
	// Read back what is stored: of two Runtimes creating at once, both use
	// the earliest key.
	key, found, err = client.read(ctx, attributes)
	if err == nil && !found {
		err = errors.New("MCP keyring key was not stored")
	}
	return key, err
}

func mcpKeyringPresent() error {
	ctx, cancel := context.WithTimeout(context.Background(), secretCallTimeout)
	defer cancel()
	client, err := openSecretService(ctx)
	if err == nil {
		client.close()
	}
	return err
}

// openSecretService reports errMcpKeyringAbsent only when the system has no
// Secret Service: no session bus is configured, nothing listens where the
// configured one should be, or the bus knows no service to start. A bus that
// is there but fails to answer is unavailable rather than absent, so secrets
// do not fall back to the local key for a moment's outage.
func openSecretService(ctx context.Context) (*secretClient, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		// A stale address or a socket left by a daemon that is gone never
		// recovers by waiting. What the local key seals still opens once a
		// keyring appears, so falling back loses nothing.
		gone := errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOTDIR)
		if sessionBusConfigured() && !gone {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", errMcpKeyringAbsent, err)
	}
	client := &secretClient{conn: conn}
	var output dbus.Variant
	err = client.call(ctx, secretServicePath, "Service.OpenSession", "plain", dbus.MakeVariant("")).Store(&output, &client.session)
	if err != nil {
		_ = conn.Close()
		if secretErrorName(err) == "org.freedesktop.DBus.Error.ServiceUnknown" {
			return nil, fmt.Errorf("%w: %v", errMcpKeyringAbsent, err)
		}
		return nil, err
	}
	return client, nil
}

// sessionBusConfigured reports whether the session names a bus, by address
// or by the socket systemd places in the runtime directory.
func sessionBusConfigured() bool {
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" {
		return true
	}
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		if _, err := os.Stat(filepath.Join(dir, "bus")); err == nil {
			return true
		}
	}
	return false
}

func secretErrorName(err error) string {
	var value dbus.Error
	if errors.As(err, &value) {
		return value.Name
	}
	var pointer *dbus.Error
	if errors.As(err, &pointer) {
		return pointer.Name
	}
	return ""
}

func (c *secretClient) close() {
	if c.session != "" {
		ctx, cancel := context.WithTimeout(context.Background(), secretCallTimeout)
		_ = c.call(ctx, c.session, "Session.Close").Err
		cancel()
	}
	_ = c.conn.Close()
}

func (c *secretClient) call(ctx context.Context, path dbus.ObjectPath, method string, args ...any) *dbus.Call {
	ctx, cancel := context.WithTimeout(ctx, secretCallTimeout)
	defer cancel()
	return c.conn.Object(secretServiceName, path).CallWithContext(ctx, secretAPI+"."+method, 0, args...)
}

// read returns the stored key. A locked item is unlocked first; a dismissed
// unlock or any failure is an error, never a missing key.
func (c *secretClient) read(ctx context.Context, attributes map[string]string) ([]byte, bool, error) {
	var unlocked, locked []dbus.ObjectPath
	if err := c.call(ctx, secretServicePath, "Service.SearchItems", attributes).Store(&unlocked, &locked); err != nil {
		return nil, false, err
	}
	if len(unlocked) == 0 && len(locked) == 0 {
		return nil, false, nil
	}
	if len(locked) > 0 {
		opened, err := c.unlock(ctx, locked)
		if err != nil {
			return nil, true, err
		}
		unlocked = append(unlocked, opened...)
	}
	item, err := c.earliest(ctx, unlocked)
	if err != nil {
		return nil, true, err
	}
	var secret secretValue
	if err = c.call(ctx, item, "Item.GetSecret", c.session).Store(&secret); err != nil {
		return nil, true, err
	}
	defer clear(secret.Value)
	value, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(secret.Value)))
	if err != nil || len(value) != 32 {
		clear(value)
		return nil, true, errors.New("MCP Secret Service key is invalid")
	}
	return value, true, nil
}

// earliest picks the oldest item, so every Runtime chooses the same one.
func (c *secretClient) earliest(ctx context.Context, items []dbus.ObjectPath) (dbus.ObjectPath, error) {
	if len(items) == 0 {
		return "", errors.New("MCP keyring item is locked")
	}
	type candidate struct {
		path    dbus.ObjectPath
		created uint64
	}
	candidates := make([]candidate, 0, len(items))
	for _, item := range items {
		var created dbus.Variant
		err := c.conn.Object(secretServiceName, item).CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, secretAPI+".Item", "Created").Store(&created)
		if err != nil {
			return "", err
		}
		value, _ := created.Value().(uint64)
		candidates = append(candidates, candidate{item, value})
	}
	slices.SortFunc(candidates, func(a, b candidate) int {
		if a.created != b.created {
			return compareUint(a.created, b.created)
		}
		if len(a.path) != len(b.path) {
			return len(a.path) - len(b.path)
		}
		return strings.Compare(string(a.path), string(b.path))
	})
	return candidates[0].path, nil
}

func compareUint(a, b uint64) int {
	if a < b {
		return -1
	}
	return 1
}

func (c *secretClient) unlock(ctx context.Context, objects []dbus.ObjectPath) ([]dbus.ObjectPath, error) {
	var unlocked []dbus.ObjectPath
	var prompt dbus.ObjectPath
	if err := c.call(ctx, secretServicePath, "Service.Unlock", objects).Store(&unlocked, &prompt); err != nil {
		return nil, err
	}
	if prompt == secretNoPath {
		return unlocked, nil
	}
	result, err := c.prompt(ctx, prompt)
	if err != nil {
		return nil, err
	}
	opened, _ := result.Value().([]dbus.ObjectPath)
	return append(unlocked, opened...), nil
}

// create stores the key in the default collection, creating that collection
// when the system has none; the user may be asked to unlock or create it.
func (c *secretClient) create(ctx context.Context, attributes map[string]string, value string) error {
	var collection dbus.ObjectPath
	if err := c.call(ctx, secretServicePath, "Service.ReadAlias", "default").Store(&collection); err != nil {
		return err
	}
	if collection == secretNoPath {
		var prompt dbus.ObjectPath
		properties := map[string]dbus.Variant{secretAPI + ".Collection.Label": dbus.MakeVariant("Login")}
		if err := c.call(ctx, secretServicePath, "Service.CreateCollection", properties, "default").Store(&collection, &prompt); err != nil {
			return err
		}
		if collection == secretNoPath {
			result, err := c.prompt(ctx, prompt)
			if err != nil {
				return err
			}
			collection, _ = result.Value().(dbus.ObjectPath)
		}
	}
	if collection == "" || collection == secretNoPath {
		return errors.New("MCP keyring has no collection")
	}
	if _, err := c.unlock(ctx, []dbus.ObjectPath{collection}); err != nil {
		return err
	}
	properties := map[string]dbus.Variant{
		secretAPI + ".Item.Label":      dbus.MakeVariant("Hearth MCP"),
		secretAPI + ".Item.Attributes": dbus.MakeVariant(attributes),
	}
	secret := secretValue{Session: c.session, Parameters: []byte{}, Value: []byte(value), ContentType: "text/plain"}
	var item, prompt dbus.ObjectPath
	if err := c.call(ctx, collection, "Collection.CreateItem", properties, secret, false).Store(&item, &prompt); err != nil {
		return err
	}
	if item == secretNoPath && prompt != secretNoPath {
		_, err := c.prompt(ctx, prompt)
		return err
	}
	return nil
}

// prompt shows a Secret Service prompt and waits for the user's answer.
func (c *secretClient) prompt(ctx context.Context, path dbus.ObjectPath) (dbus.Variant, error) {
	signals := make(chan *dbus.Signal, 8)
	c.conn.Signal(signals)
	defer c.conn.RemoveSignal(signals)
	match := []dbus.MatchOption{dbus.WithMatchObjectPath(path), dbus.WithMatchInterface(secretAPI + ".Prompt"), dbus.WithMatchMember("Completed")}
	if err := c.conn.AddMatchSignalContext(ctx, match...); err != nil {
		return dbus.Variant{}, err
	}
	defer func() { _ = c.conn.RemoveMatchSignal(match...) }()
	if err := c.call(ctx, path, "Prompt.Prompt", "").Err; err != nil {
		return dbus.Variant{}, err
	}
	for {
		select {
		case <-ctx.Done():
			dismiss, cancel := context.WithTimeout(context.Background(), secretCallTimeout)
			_ = c.call(dismiss, path, "Prompt.Dismiss").Err
			cancel()
			return dbus.Variant{}, ctx.Err()
		case signal, ok := <-signals:
			if !ok {
				return dbus.Variant{}, errors.New("MCP keyring connection closed")
			}
			if signal.Path != path || signal.Name != secretAPI+".Prompt.Completed" || len(signal.Body) != 2 {
				continue
			}
			if dismissed, _ := signal.Body[0].(bool); dismissed {
				return dbus.Variant{}, errors.New("MCP keyring prompt was dismissed")
			}
			result, _ := signal.Body[1].(dbus.Variant)
			return result, nil
		}
	}
}
