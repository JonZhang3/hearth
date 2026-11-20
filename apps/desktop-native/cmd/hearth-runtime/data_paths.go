package main

import (
	"errors"
	"os"
	"path/filepath"

	r "github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/ownership"
)

func openRuntimeStorage(root string) (*r.SQLiteStorage, func(), error) {
	lock, err := ownership.Acquire(root)
	if err != nil {
		return nil, nil, err
	}
	storage, err := openCurrentDatabase(root)
	if err != nil {
		_ = lock.Close()
		return nil, nil, err
	}
	return storage, func() {
		// Close the database before another Runtime may open it.
		_ = storage.Close()
		_ = lock.Close()
	}, nil
}

func openCurrentDatabase(root string) (*r.SQLiteStorage, error) {
	database := filepath.Join(root, "hearth.sqlite3")
	if _, err := os.Lstat(database); errors.Is(err, os.ErrNotExist) {
		if _, err := os.Lstat(filepath.Join(root, "chat-attachments")); err == nil {
			return nil, r.ErrStorageCorrupt
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return r.OpenSQLiteStorage(database)
}

func prepareKnownHosts(root string) (string, error) {
	knownHosts := filepath.Join(root, "ssh", "known_hosts")
	// OpenSSH can create known_hosts, but it cannot create its parent directory.
	if err := os.MkdirAll(filepath.Dir(knownHosts), 0700); err != nil {
		return "", err
	}
	return knownHosts, nil
}
