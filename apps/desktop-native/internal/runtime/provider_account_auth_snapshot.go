package runtime

import (
	"os"
	"path/filepath"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers"
)

// managedAuthSnapshot stays inside Runtime: rollback material must never enter
// an account DTO, progress event or persistent diagnostic.
type managedAuthSnapshot struct {
	files          []managedAuthFile
	claudeKeychain *string
}

type managedAuthFile struct {
	name     string
	contents []byte
	present  bool
}

// The caller must validate account ownership before taking this snapshot. As
// in the original service, unreadable files are captured as absent.
func readManagedAuthSnapshot(provider, authPath string, keychain *ClaudeAccountKeychain) managedAuthSnapshot {
	names := []string{"auth.json"}
	if provider == "claude" {
		names = []string{".credentials.json", ".claude.json", ".config.json"}
	}
	snapshot := managedAuthSnapshot{}
	for _, name := range names {
		contents, err := os.ReadFile(filepath.Join(authPath, name))
		if err == nil {
			// Node reads these files as UTF-8 text, replacing malformed input.
			contents = []byte(providers.DecodeUTF8Text(contents))
		}
		snapshot.files = append(snapshot.files, managedAuthFile{name: name, contents: contents, present: err == nil})
	}
	if provider == "claude" {
		snapshot.claudeKeychain = keychain.ReadManaged(authPath)
	}
	return snapshot
}

// restoreManagedAuthSnapshot preserves original ordering: restore each file,
// then restore scoped Keychain state. A file failure stops before Keychain work.
func restoreManagedAuthSnapshot(provider, authPath string, snapshot managedAuthSnapshot, keychain *ClaudeAccountKeychain) error {
	for _, file := range snapshot.files {
		path := filepath.Join(authPath, file.name)
		if file.present {
			if err := os.WriteFile(path, file.contents, 0600); err != nil {
				return err
			}
		} else {
			// Node rmSync without recursive rejects directories, including empty
			// ones. Remove must not silently accept that shape here.
			info, err := os.Lstat(path)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			if info.IsDir() {
				return &os.PathError{Op: "remove", Path: path, Err: os.ErrInvalid}
			}
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	if provider == "claude" {
		if snapshot.claudeKeychain == nil {
			keychain.DeleteManaged(authPath)
		} else {
			return keychain.WriteManaged(authPath, *snapshot.claudeKeychain)
		}
	}
	return nil
}
