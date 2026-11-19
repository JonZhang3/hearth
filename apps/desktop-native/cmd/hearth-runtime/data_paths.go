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
	storage, err := migrateAndOpenStorage(root)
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

func migrateAndOpenStorage(root string) (*r.SQLiteStorage, error) {
	for _, suffix := range []string{"-wal", "-shm", ""} {
		if err := migrateLegacyFile(filepath.Join(root, "native-projects.sqlite"+suffix), filepath.Join(root, "projects-archive.sqlite"+suffix)); err != nil {
			return nil, err
		}
	}
	database, err := resolveDatabasePath(root)
	if err != nil {
		return nil, err
	}
	return r.OpenSQLiteStorage(database)
}

func prepareKnownHosts(root string) (string, error) {
	knownHosts := filepath.Join(root, "ssh", "known_hosts")
	// OpenSSH can create known_hosts, but it cannot create its parent directory.
	if err := os.MkdirAll(filepath.Dir(knownHosts), 0700); err != nil {
		return "", err
	}
	return knownHosts, migrateLegacyFile(filepath.Join(root, "ssh_known_hosts"), knownHosts)
}

func migrateLegacyFile(oldPath, newPath string) error {
	if _, err := os.Lstat(newPath); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := os.Lstat(oldPath); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(newPath), 0700); err != nil {
		return err
	}
	return os.Rename(oldPath, newPath)
}

// Resolve under the Runtime lock. Move journals before their database so an
// interrupted migration can finish before either database name is opened.
func resolveDatabasePath(root string) (string, error) {
	database := filepath.Join(root, "hearth.sqlite3")
	if _, err := os.Lstat(database); !errors.Is(err, os.ErrNotExist) {
		return database, err
	}
	legacy := filepath.Join(root, "hearth.sqlite")
	for _, suffix := range []string{".turn-diffs.sqlite-wal", ".turn-diffs.sqlite-shm", ".turn-diffs.sqlite", "-wal", "-shm", ""} {
		if err := migrateLegacyFile(legacy+suffix, database+suffix); err != nil {
			return "", err
		}
	}
	return database, nil
}
