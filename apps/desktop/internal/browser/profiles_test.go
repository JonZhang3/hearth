package browser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClearedProfileNeverRestoresRetiredStorage(t *testing.T) {
	root := t.TempDir()
	chat := "chat-" + strings.Repeat("a", 64)
	oldVersion, newVersion := strings.Repeat("1", 32), strings.Repeat("2", 32)
	retired := []string{"default", "default-reset-" + oldVersion}
	retained := []string{"default-reset-" + newVersion, chat, "worktree-" + strings.Repeat("b", 64)}
	for _, name := range append(retired, retained...) {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := WriteProfileVersions(root, map[string]string{"default": oldVersion}); err != nil {
		t.Fatal(err)
	}
	if err := WriteProfileVersions(root, map[string]string{"default": newVersion}); err != nil {
		t.Fatal(err)
	}
	versions, err := ReadProfileVersions(root)
	if err != nil || versions["default"] != newVersion {
		t.Fatalf("restart did not use the new profile: %v, %v", versions, err)
	}
	if err := PurgeRetiredProfiles(root, versions); err != nil {
		t.Fatal(err)
	}
	for _, name := range retired {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatalf("cleared profile %q was still present: %v", name, err)
		}
	}
	for _, name := range retained {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatalf("clearing shared storage also removed %q: %v", name, err)
		}
	}
}

func TestGlobalClearRetiresStorageForUnopenedChats(t *testing.T) {
	root := t.TempDir()
	chat := "chat-" + strings.Repeat("a", 64)
	otherChat := "chat-" + strings.Repeat("b", 64)
	unmanaged := "worktree-" + strings.Repeat("c", 64)
	oldVersion, globalVersion, chatVersion := strings.Repeat("1", 32), strings.Repeat("2", 32), strings.Repeat("3", 32)
	retired := []string{"default", chat, otherChat + "-reset-" + oldVersion, chat + "-reset-" + globalVersion}
	retained := []string{"default-reset-" + globalVersion, chat + "-reset-" + chatVersion, unmanaged}
	for _, name := range append(retired, retained...) {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := WriteProfileVersions(root, map[string]string{GlobalProfileVersion: globalVersion, chat: chatVersion}); err != nil {
		t.Fatal(err)
	}
	versions, err := ReadProfileVersions(root)
	if err != nil {
		t.Fatal(err)
	}
	if ProfileVersion(versions, otherChat) != globalVersion || ProfileVersion(versions, chat) != chatVersion ||
		ProfileVersion(versions, unmanaged) != "" {
		t.Fatalf("restart restored an incorrect browser profile version: %v", versions)
	}
	if err := PurgeRetiredProfiles(root, versions); err != nil {
		t.Fatal(err)
	}
	for _, name := range retired {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatalf("cleared profile %q was still present: %v", name, err)
		}
	}
	for _, name := range retained {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatalf("global clearing also removed %q: %v", name, err)
		}
	}
}
