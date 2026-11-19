package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNativeDevMigrationRetainsExistingStateAndCheckoutPaths(t *testing.T) {
	base := t.TempDir()
	oldRoot, root := filepath.Join(base, "old"), filepath.Join(base, "dev")
	checkout := filepath.Join(oldRoot, "worktrees", "project")
	if err := os.MkdirAll(checkout, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	oldFiles := map[string]string{
		"hearth.sqlite":     "existing application database",
		"hearth.sqlite-wal": "uncheckpointed writes",
		"preferences.json":  "saved preferences",
	}
	for name, data := range oldFiles {
		if err := os.WriteFile(filepath.Join(oldRoot, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	archive := filepath.Join(root, "native-projects.sqlite")
	if err := os.WriteFile(archive, []byte("older archive"), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migrateNativeDevData(oldRoot, root); err != nil {
			t.Fatal(err)
		}
	}
	oldFiles["native-projects.sqlite"] = "older archive"
	for name, want := range oldFiles {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || string(data) != want {
			t.Fatalf("migration lost %s: %v", name, err)
		}
	}
	if info, err := os.Stat(checkout); err != nil || !info.IsDir() {
		t.Fatalf("migration moved a registered checkout: %v", err)
	}
}
