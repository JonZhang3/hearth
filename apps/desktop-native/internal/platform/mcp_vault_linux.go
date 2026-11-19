//go:build linux

package platform

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os/exec"
	"strings"
	"time"
)

func mcpVaultKey(_ string, service string, create bool) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	socket := []string{"application", "Hearth", "store", service}
	lookup := func() ([]byte, error) {
		result, err := exec.CommandContext(ctx, "secret-tool", append([]string{"lookup"}, socket...)...).Output()
		if err != nil {
			return nil, err
		}
		value, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(result)))
		if err != nil || len(value) != 32 {
			return nil, errors.New("MCP Secret Service key is invalid")
		}
		return value, nil
	}
	key, err := lookup()
	if err == nil || !create || ctx.Err() != nil {
		return key, err
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		return nil, err
	}
	// A failed keyring unlock or backend error must never replace a key.
	if len(exit.Stderr) != 0 {
		return nil, err
	}
	secret := make([]byte, 32)
	defer clear(secret)
	if _, err = rand.Read(secret); err != nil {
		return nil, err
	}
	command := exec.CommandContext(ctx, "secret-tool", append([]string{"store", "--label=Hearth MCP"}, socket...)...)
	command.Stdin = strings.NewReader(base64.StdEncoding.EncodeToString(secret))
	if err = command.Run(); err != nil {
		return nil, err
	}
	return lookup()
}
