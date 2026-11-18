package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/ownership"
)

// Set by the development launcher, including bundles opened from Finder.
var nativeDevelopment string

func defaultNativePaths() (string, string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	if nativeDevelopment != "1" {
		return filepath.Join(home, ".hearth-native"), filepath.Join(home, "hearth-native", "work"), nil
	}
	root := filepath.Join(home, ".hearth-native-dev")
	base, err := os.UserConfigDir()
	if err != nil {
		return "", "", err
	}
	if err := migrateNativeDevData(filepath.Join(base, "Hearth Native"), root); err != nil {
		return "", "", err
	}
	return root, filepath.Join(home, "hearth-native-dev", "work"), nil
}

// The previous development launcher used the platform config directory.
// Keep existing Git checkout paths intact and publish the moved database last.
func migrateNativeDevData(oldRoot, root string) error {
	legacy := filepath.Join(oldRoot, "hearth.sqlite")
	if _, err := os.Stat(legacy); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	hasCurrentDatabase := func() (bool, error) {
		for _, name := range []string{"hearth.sqlite3", "hearth.sqlite"} {
			if _, err := os.Lstat(filepath.Join(root, name)); !errors.Is(err, os.ErrNotExist) {
				return err == nil, err
			}
		}
		return false, nil
	}
	if exists, err := hasCurrentDatabase(); exists || err != nil {
		return err
	}
	current, err := ownership.Acquire(root)
	if err != nil {
		return err
	}
	defer func() { _ = current.Close() }()
	if exists, err := hasCurrentDatabase(); exists || err != nil {
		return err
	}
	previous, err := ownership.Acquire(oldRoot)
	if err != nil {
		return err
	}
	defer func() { _ = previous.Close() }()
	if _, err := os.Stat(legacy); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	entries, err := os.ReadDir(oldRoot)
	if err != nil {
		return err
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if name == ".runtime.lock" || name == "worktrees" || name == filepath.Base(legacy) {
			continue
		}
		if strings.HasPrefix(name, "validation-") {
			continue
		}
		if _, err := os.Lstat(filepath.Join(root, name)); err == nil {
			return fmt.Errorf("cannot migrate Native development data: %s already exists", filepath.Join(root, name))
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		names = append(names, name)
	}
	names = append(names, filepath.Base(legacy))
	for i, name := range names {
		if err := os.Rename(filepath.Join(oldRoot, name), filepath.Join(root, name)); err != nil {
			for j := i - 1; j >= 0; j-- {
				moved := names[j]
				err = errors.Join(err, os.Rename(filepath.Join(root, moved), filepath.Join(oldRoot, moved)))
			}
			return err
		}
	}
	return nil
}
