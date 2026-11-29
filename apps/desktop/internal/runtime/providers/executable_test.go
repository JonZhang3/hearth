package providers

import (
	"os"
	"path/filepath"
	"testing"
)

// Provider commands must resolve from the selected environment, never silently
// substitute a different CLI from Hearth's ambient PATH or another installation.
func TestExecutableSelectionUsesOwnedEnvironment(t *testing.T) {
	root := t.TempDir()
	first := filepath.Join(root, "first")
	second := filepath.Join(root, "second")
	for _, directory := range []string{first, second} {
		if err := os.Mkdir(directory, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, "provider.exe"), []byte("fixture"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	selected, err := ResolveExecutable("provider.exe", root, []string{"PATH=" + second + string(os.PathListSeparator) + first})
	if err != nil || selected.Path != filepath.Join(second, "provider.exe") {
		t.Fatalf("wrong selected CLI: %+v %v", selected, err)
	}
	selected, err = ResolveExecutable("provider.exe", root, []string{"PATH=" + `"` + second + `"` + string(os.PathListSeparator) + first})
	if err != nil || selected.Path != filepath.Join(second, "provider.exe") {
		t.Fatal("quoted PATH selected another installation", selected, err)
	}
	selected, err = ResolveExecutable("first/provider.exe", root, []string{"PATH=" + second})
	if err != nil || selected.Path != filepath.Join(first, "provider.exe") {
		t.Fatal("explicit selected path was substituted")
	}
	if _, err := ResolveExecutable("provider.exe", root, []string{"PATH=" + filepath.Join(root, "missing")}); err == nil {
		t.Fatal("missing CLI fell back to another environment")
	}
	// Preserve the original selected path even if execution will reject its type.
	// Falling through would silently launch a different installation.
	if err := os.Mkdir(filepath.Join(first, "occupied"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(second, "occupied"), []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	selected, err = ResolveExecutable("occupied", root, []string{"PATH=" + first + string(os.PathListSeparator) + second})
	if err != nil || selected.Path != filepath.Join(first, "occupied") {
		t.Fatal("discovery bypassed selected PATH entry", selected, err)
	}

}

// An incomplete selected Pi installation cannot borrow bridge modules from a
// different installation, which could run code against the wrong session format.
func TestPiBridgeModulesBelongToSelectedInstallation(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "dist"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"name":"@earendil-works/pi-coding-agent","version":"1.5.0"}`), 0600); err != nil {
		t.Fatal(err)
	}
	selected := Executable{RealPath: filepath.Join(root, "dist", "cli.js")}
	if _, err := ResolvePiInstallation(selected); err == nil {
		t.Fatal("incomplete Pi installation accepted")
	}
	for _, name := range []string{"dist/index.js", "dist/core/session-manager.js", "dist/core/auth-storage.js", "dist/extensions/mcp/config.js", "dist/extensions/mcp/index.js", "dist/extensions/mcp/oauth.js"} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("// fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ResolvePiInstallation(selected)
	if err != nil || got != root {
		t.Fatalf("selected installation: %s %v", got, err)
	}
}
