//go:build windows

package platform

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

func mcpVaultKey(root, service string, create bool) ([]byte, error) {
	path := filepath.Join(root, "mcp.key")
	blob, err := os.ReadFile(path)
	if err == nil {
		return mcpDPAPI(blob, []byte(service), false)
	}
	if !errors.Is(err, os.ErrNotExist) || !create {
		return nil, err
	}
	value := make([]byte, 32)
	if _, err = rand.Read(value); err != nil {
		return nil, err
	}
	defer clear(value)
	blob, err = mcpDPAPI(value, []byte(service), true)
	if err != nil {
		return nil, err
	}
	file, err := os.CreateTemp(root, ".mcp-key-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	if _, err = file.Write(blob); err == nil {
		err = file.Sync()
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
	blob, err = os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return mcpDPAPI(blob, []byte(service), false)
}

func mcpDPAPI(input, entropy []byte, protect bool) ([]byte, error) {
	if len(input) == 0 || len(input) > 16<<10 {
		return nil, errors.New("MCP DPAPI key is invalid")
	}
	data := windows.DataBlob{Size: uint32(len(input)), Data: &input[0]}
	context := windows.DataBlob{Size: uint32(len(entropy)), Data: &entropy[0]}
	var result windows.DataBlob
	var err error
	if protect {
		err = windows.CryptProtectData(&data, nil, &context, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &result)
	} else {
		err = windows.CryptUnprotectData(&data, nil, &context, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &result)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _, _ = windows.LocalFree(windows.Handle(unsafe.Pointer(result.Data))) }()
	value := unsafe.Slice(result.Data, result.Size)
	out := append([]byte(nil), value...)
	clear(value)
	return out, nil
}

func mcpKeyringPresent() error { return nil }
