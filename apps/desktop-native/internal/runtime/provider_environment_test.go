package runtime

import (
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Ambient credentials/flags cannot select another account. Only explicit source
// bindings may introduce them, and missing bindings must remove inherited values.
func TestProviderEnvironmentPreservesAccountBoundary(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"claude","displayName":"P","enabled":true,"binaryPath":"claude","homePath":"~/account","environmentVariables":{"API_KEY":"SELECTED_KEY","PATH":"MISSING_PATH","EMPTY":"EMPTY_SOURCE"}}`))
	if err != nil {
		t.Fatal(err)
	}
	source := map[string]string{"HOME": "/ambient-home", "PATH": "/ambient-path", "ANTHROPIC_API_KEY": "unrelated-secret", "CLAUDE_CODE_USE_BEDROCK": "1", "SELECTED_KEY": "chosen-secret", "EMPTY_SOURCE": "", "http_proxy": "http://proxy", "Node_Options": "unrelated-flag"}
	environment, err := BuildProviderEnvironment(*config, source, nil, root, root)
	if err != nil {
		t.Fatal(err)
	}
	if environment["HOME"] != filepath.Join(root, "account") || environment["API_KEY"] != "chosen-secret" {
		t.Fatal("account environment lost")
	}
	for _, key := range []string{"PATH", "ANTHROPIC_API_KEY", "CLAUDE_CODE_USE_BEDROCK", "SELECTED_KEY", "Node_Options"} {
		if _, exists := environment[key]; exists {
			t.Fatal("ambient configuration leaked", key)
		}
	}
	if value, exists := environment["EMPTY"]; !exists || value != "" {
		t.Fatal("empty source binding became absent")
	}
	if environment["http_proxy"] != "http://proxy" {
		t.Fatal("allowed proxy lost")
	}
	override := "explicit"
	environment, err = BuildProviderEnvironment(*config, source, map[string]*string{"HOME": &override, "API_KEY": nil}, root, root)
	if err != nil {
		t.Fatal(err)
	}
	if environment["HOME"] != "explicit" {
		t.Fatal("explicit override lost")
	}
	if _, exists := environment["API_KEY"]; exists {
		t.Fatal("deleted override retained secret")
	}
	if source["HOME"] != "/ambient-home" {
		t.Fatal("launch mutated ambient environment")
	}
	source["TERM"], source["COLORTERM"] = "dumb", ""
	config.Kind = "pi"
	config.HomePath = nil
	chat, err := BuildProviderEnvironment(*config, source, nil, root, root)
	if err != nil {
		t.Fatal(err)
	}
	terminal, err := BuildProviderTerminalEnvironment(*config, source, nil, root, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := chat["PI_CODING_AGENT_DIR"]; exists {
		t.Fatal("Terminal-only directory leaked into Chat")
	}
	if terminal["PI_CODING_AGENT_DIR"] != filepath.Join(root, ".pi", "agent") {
		t.Fatal("Terminal lost Pi directory")
	}
	for _, key := range []string{"TERM", "COLORTERM"} {
		if _, exists := terminal[key]; exists {
			t.Fatalf("launcher %s would override the interactive PTY default", key)
		}
		if value, exists := chat[key]; !exists || value != source[key] {
			t.Fatalf("non-interactive launch changed %s", key)
		}
	}
}

// Codex account homes share session resources but retain account-local auth.
// A conflicting user directory must be rejected without overwriting its contents.
func TestProviderCodexShadowHomePreservesAccountFiles(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows junction implementation remains pending")
	}
	root := t.TempDir()
	shared, shadow := filepath.Join(root, "shared"), filepath.Join(root, "shadow")
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"codex","displayName":"P","enabled":true,"binaryPath":"codex"}`))
	if err != nil {
		t.Fatal(err)
	}
	config.HomePath = &shared
	config.ShadowHomePath = &shadow
	if err = os.MkdirAll(shadow, 0700); err != nil {
		t.Fatal(err)
	}
	auth := filepath.Join(shadow, "auth.json")
	if err = os.WriteFile(auth, []byte("account-local"), 0600); err != nil {
		t.Fatal(err)
	}
	env, err := BuildProviderEnvironment(*config, map[string]string{}, nil, root, root)
	if err != nil {
		t.Fatal(err)
	}
	if env["CODEX_HOME"] != shadow {
		t.Fatal("wrong account home")
	}
	if err = os.WriteFile(filepath.Join(shadow, "sessions", "session"), []byte("history"), 0600); err != nil {
		t.Fatal(err)
	}
	if value, err := os.ReadFile(filepath.Join(shared, "sessions", "session")); err != nil || string(value) != "history" {
		t.Fatal("shared session state lost", err)
	}
	if value, err := os.ReadFile(auth); err != nil || string(value) != "account-local" {
		t.Fatal("account auth overwritten", err)
	}
	if _, err = os.Stat(filepath.Join(shared, "auth.json")); !os.IsNotExist(err) {
		t.Fatal("account credentials moved into shared home", err)
	}
	if _, err = BuildProviderEnvironment(*config, nil, nil, root, root); err != nil {
		t.Fatal("existing correct links rejected", err)
	}
	conflict := filepath.Join(root, "conflict")
	config.ShadowHomePath = &conflict
	local := filepath.Join(conflict, "sessions", "keep")
	if err = os.MkdirAll(filepath.Dir(local), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(local, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = BuildProviderEnvironment(*config, nil, nil, root, root)
	var failure *c.RuntimeError
	if !errors.As(err, &failure) || failure.Code != "INVALID_PROVIDER_CONFIG" {
		t.Fatal("conflicting session directory accepted", err)
	}
	if value, err := os.ReadFile(local); err != nil || string(value) != "keep" {
		t.Fatal("conflict destroyed existing state", err)
	}
}
