package providers

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// codexFingerprint binds cached models to executable, environment, and Codex
// config/auth contents. Only the digest is persisted; secret values never leave
// Runtime. A credential/config read failure must not enable stale cache reuse.
func codexFingerprint(selected Executable, cwd string, environmentValues []string) (string, error) {
	if !filepath.IsAbs(cwd) {
		return "", errors.New("absolute Provider working directory required")
	}
	info, err := os.Stat(selected.RealPath)
	if err != nil {
		return "", err
	}
	effective := map[string]string{}
	for _, entry := range environmentValues {
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if runtime.GOOS == "windows" {
			key = strings.ToUpper(key)
		}
		effective[key] = value
	}
	values := make([]string, 0, len(effective))
	for key, value := range effective {
		values = append(values, key+"="+value)
	}
	sort.Strings(values)
	home, err := codexHome(cwd, environmentValues)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	if err := encoder.Encode([]any{selected.Path, selected.RealPath, info.Size(), info.ModTime().UnixNano(), values, home}); err != nil {
		return "", err
	}
	for _, name := range []string{"auth.json", "config.toml"} {
		file, err := os.Open(filepath.Join(home, name))
		if errors.Is(err, os.ErrNotExist) {
			_ = encoder.Encode([]string{name, "absent"})
			continue
		}
		if err != nil {
			return "", err
		}
		contents, readErr := io.ReadAll(io.LimitReader(file, 4*1024*1024+1))
		_ = file.Close()
		if readErr != nil {
			return "", readErr
		}
		if len(contents) > 4*1024*1024 {
			return "", errors.New("Codex configuration exceeds fingerprint limit")
		}
		if err := encoder.Encode([]any{name, contents}); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func codexHome(cwd string, environmentValues []string) (string, error) {
	home := environment(environmentValues, "CODEX_HOME")
	if home == "" {
		homeKey := "HOME"
		if runtime.GOOS == "windows" {
			homeKey = "USERPROFILE"
		}
		base := environment(environmentValues, homeKey)
		if base == "" {
			var err error
			base, err = os.UserHomeDir()
			if err != nil {
				return "", err
			}
		}
		home = filepath.Join(base, ".codex")
	}
	// Resolve relative configuration paths against the child process directory,
	// not the desktop Runtime directory used to perform this read.
	if !filepath.IsAbs(home) {
		home = filepath.Join(cwd, home)
	}
	home = filepath.Clean(home)
	return home, nil
}
