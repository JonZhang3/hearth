package providers

import (
	"os"
	"path/filepath"
	"strings"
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

// What a CLI wrote before it failed is stored in the Chat and shown. It must not
// carry the user's credentials there, but has to keep what explains the failure.
func TestProviderOutputLeavesOutCredentials(t *testing.T) {
	const secret = "Zx81Qw92Er73Ty64Ui55"
	for _, text := range []string{
		"Incorrect API key provided: " + secret, "x-api-key: " + secret, "GEMINI_API_KEY=" + secret, `{"access_token":"` + secret + `"}`,
		"Authorization: Basic " + secret, "invalid key AIza" + secret, "bad gsk_" + secret, "sk-ant-" + secret, "https://user:" + secret + "@proxy.example", "password=" + secret,
	} {
		output := &OutputTail{}
		_, _ = output.Write([]byte("cannot start\n" + text + "\n"))
		if got := output.String(); strings.Contains(got, secret) || !strings.HasPrefix(got, "cannot start\n") {
			t.Errorf("%q became %q", text, got)
		}
	}
	// The name of a credential can be in what was dropped.
	output := &OutputTail{}
	_, _ = output.Write([]byte("password=" + secret + strings.Repeat(" ", outputTailLimit-len(secret)) + "\ncannot start"))
	if got := output.String(); got != "cannot start" {
		t.Errorf("a cut line shows %q", got)
	}
	for _, text := range []string{"No API key configured for anthropic", "Unexpected token } in JSON at position 12", "unknown setting \"service_tier\" in config.toml"} {
		output := &OutputTail{}
		_, _ = output.Write([]byte(text))
		if got := output.String(); got != text {
			t.Errorf("%q became %q", text, got)
		}
	}
}
