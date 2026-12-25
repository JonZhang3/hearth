package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRecommendDebianFonts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "control")
	if err := os.WriteFile(path, []byte("Package: hearth\nDepends: libnss3\nDescription: Hearth\n A desktop application.\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := recommendDebianFonts(path); err != nil {
		t.Fatal(err)
	}
	const want = "Package: hearth\nDepends: libnss3\nRecommends: fonts-noto-cjk\nDescription: Hearth\n A desktop application.\n"
	if raw, err := os.ReadFile(path); err != nil || string(raw) != want {
		t.Fatalf("%v\n%s", err, raw)
	}
	// A MyGo that writes the field itself must be noticed, not doubled.
	if recommendDebianFonts(path) == nil {
		t.Fatal("added the field twice")
	}
}
