package runtime

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// testProviderSecretVault seals by prefixing, so a test can see that config
// never holds a sensitive value in the clear.
func testProviderSecretVault(t *testing.T) {
	SetProviderSecretVault(func(operation, text string) (string, error) {
		switch operation {
		case "encrypt":
			return "sealed:" + strings.Map(func(r rune) rune { return r + 1 }, text), nil
		case "decrypt":
			if sealed, ok := strings.CutPrefix(text, "sealed:"); ok {
				return strings.Map(func(r rune) rune { return r - 1 }, sealed), nil
			}
		}
		return "", errors.New("denied")
	})
	t.Cleanup(func() { SetProviderSecretVault(nil) })
}

// A Provider starts with the Runtime's environment and the instance's own
// variables over it. A sensitive variable reaches the Provider only through
// the vault: config keeps it sealed, and without the vault the launch fails
// instead of starting without the credential.
func TestProviderEnvironmentAppliesConfiguredVariables(t *testing.T) {
	root := t.TempDir()
	testProviderSecretVault(t)
	sealed, err := sealProviderSecret("chosen-secret")
	if err != nil || strings.Contains(sealed, "chosen-secret") {
		t.Fatal("secret was not sealed", sealed, err)
	}
	config := c.ProviderInstanceConfig{InstanceID: "p", Kind: "claude", DisplayName: "P", Enabled: true, BinaryPath: "claude", LaunchArgs: []string{}, EnvironmentVariables: []c.ProviderEnvironmentVariable{
		{Name: "API_KEY", Secret: sealed}, {Name: "BASE_URL", Value: "https://gateway"}, {Name: "PATH", Value: "/configured"}, {Name: "EMPTY", Value: ""},
	}}
	home := filepath.Join(root, "account")
	config.HomePath = &home
	source := map[string]string{"HOME": "/ambient-home", "USERPROFILE": "/ambient-home", "PATH": "/ambient-path", "http_proxy": "http://proxy", "API_KEY": "ambient-secret"}
	environment, err := BuildProviderEnvironment(config, source, nil, root, root)
	if err != nil {
		t.Fatal(err)
	}
	if environment["HOME"] != home || environment["API_KEY"] != "chosen-secret" || environment["BASE_URL"] != "https://gateway" || environment["PATH"] != "/configured" || environment["http_proxy"] != "http://proxy" || runtime.GOOS == "windows" && environment["USERPROFILE"] != home {
		t.Fatalf("Provider environment is wrong: %v", environment)
	}
	if value, exists := environment["EMPTY"]; !exists || value != "" {
		t.Fatal("an empty configured value became absent")
	}
	override := "explicit"
	environment, err = BuildProviderEnvironment(config, source, map[string]*string{"HOME": &override, "API_KEY": nil}, root, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := environment["API_KEY"]; exists || environment["HOME"] != "explicit" {
		t.Fatal("launch overrides lost")
	}
	if source["HOME"] != "/ambient-home" {
		t.Fatal("launch mutated the Runtime environment")
	}
	SetProviderSecretVault(nil)
	_, err = BuildProviderEnvironment(config, source, nil, root, root)
	var failure *c.RuntimeError
	if !errors.As(err, &failure) || failure.Code != "PROVIDER_SECRET_UNAVAILABLE" {
		t.Fatal("a sensitive variable launched without the vault", err)
	}
	config.EnvironmentVariables = nil
	source["TERM"], source["COLORTERM"], source["NO_COLOR"] = "dumb", "", "1"
	config.Kind, config.HomePath = "pi", nil
	chat, err := BuildProviderEnvironment(config, source, nil, root, root)
	if err != nil {
		t.Fatal(err)
	}
	terminal, err := BuildProviderTerminalEnvironment(config, source, nil, root, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := chat["PI_CODING_AGENT_DIR"]; exists {
		t.Fatal("Terminal-only directory leaked into Chat")
	}
	for _, key := range []string{"TERM", "COLORTERM", "NO_COLOR"} {
		if _, exists := terminal[key]; exists {
			t.Fatalf("launcher %s would override the interactive PTY default", key)
		}
		if value, exists := chat[key]; !exists || value != source[key] {
			t.Fatalf("non-interactive launch changed %s", key)
		}
	}
	config.EnvironmentVariables = []c.ProviderEnvironmentVariable{{Name: "NO_COLOR", Value: "1"}}
	if terminal, err = BuildProviderTerminalEnvironment(config, source, nil, root, root); err != nil || terminal["NO_COLOR"] != "1" {
		t.Fatal("the instance's own NO_COLOR was dropped", err)
	}
}

// Settings sends a sensitive value once. Saving seals it, a later save keeps
// it without the value, and it never turns back into a plain value unseen.
func TestProviderEnvironmentEditsSealSensitiveValues(t *testing.T) {
	testProviderSecretVault(t)
	value := "sk-entered"
	saved, err := applyProviderEnvironmentEdits(nil, []c.ProviderEnvironmentVariableEdit{{Name: "OPENAI_API_KEY", Value: &value, Sensitive: true}})
	if err != nil || len(saved) != 1 || saved[0].Value != "" || saved[0].Secret == "" || strings.Contains(saved[0].Secret, value) {
		t.Fatalf("sensitive value saved as %+v, %v", saved, err)
	}
	kept, err := applyProviderEnvironmentEdits(saved, []c.ProviderEnvironmentVariableEdit{{Name: "OPENAI_API_KEY", Sensitive: true}})
	if err != nil || len(kept) != 1 || kept[0].Secret != saved[0].Secret {
		t.Fatalf("an unchanged sensitive value was not kept: %+v, %v", kept, err)
	}
	if _, err := applyProviderEnvironmentEdits(saved, []c.ProviderEnvironmentVariableEdit{{Name: "OPENAI_API_KEY", Sensitive: false}}); err == nil {
		t.Fatal("a sensitive value became plain without being entered")
	}
	config := c.ProviderInstanceConfig{InstanceID: "p", Kind: "codex", DisplayName: "P", Enabled: true, BinaryPath: "codex", LaunchArgs: []string{}, EnvironmentVariables: saved}
	projection, err := ProviderSettingsProjection(config)
	if err != nil || len(projection.EnvironmentVariables) != 1 || !projection.EnvironmentVariables[0].Sensitive || projection.EnvironmentVariables[0].Value != "" {
		t.Fatalf("Settings received %+v, %v", projection, err)
	}
}

// A Codex account's directory keeps its own sign-in and shares everything
// else with the instance's home. What it held before it was linked is kept:
// conversations move into the shared home and other entries are set aside,
// never deleted.
func TestProviderCodexAccountHomePreservesAccountFiles(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	shared, account := filepath.Join(root, "shared"), filepath.Join(root, "account")
	config := c.ProviderInstanceConfig{InstanceID: "p", Kind: "codex", DisplayName: "P", Enabled: true, BinaryPath: "codex", LaunchArgs: []string{}, HomePath: &shared}
	source := map[string]string{"CODEX_HOME": "/ambient", "OPENAI_API_KEY": "instance-key"}
	owner := &ProviderAccountExecutions{home: root, cwd: root, environment: func() map[string]string { return source }}
	write := func(path, value string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		value, _ := os.ReadFile(path)
		return string(value)
	}
	write(filepath.Join(shared, "config.toml"), "shared-config")
	write(filepath.Join(shared, "auth.json"), "shared-account")
	write(filepath.Join(account, "auth.json"), "own-account")
	write(filepath.Join(account, "sessions", "2026", "own-rollout"), "own-history")
	write(filepath.Join(account, "config.toml"), "own-config")
	execution, err := owner.prepareManagedExecution(config, account)
	if err != nil {
		t.Fatal(err)
	}
	env, err := BuildProviderEnvironment(execution.Config, source, execution.EnvironmentOverrides, root, root)
	if err != nil {
		t.Fatal(err)
	}
	if env["CODEX_HOME"] != account || env["CODEX_SQLITE_HOME"] != shared {
		t.Fatalf("Codex runs in %q with databases in %q", env["CODEX_HOME"], env["CODEX_SQLITE_HOME"])
	}
	if _, inherited := env["OPENAI_API_KEY"]; inherited {
		t.Fatal("the account would sign in with the instance's API key")
	}
	if read(filepath.Join(account, "auth.json")) != "own-account" || read(filepath.Join(shared, "auth.json")) != "shared-account" {
		t.Fatal("a sign-in crossed homes")
	}
	if read(filepath.Join(shared, "sessions", "2026", "own-rollout")) != "own-history" {
		t.Fatal("the account's conversation did not reach the shared home")
	}
	write(filepath.Join(account, "sessions", "new-rollout"), "history")
	if read(filepath.Join(shared, "sessions", "new-rollout")) != "history" {
		t.Fatal("sessions are not shared")
	}
	if read(filepath.Join(account, "config.toml")) != "shared-config" || read(filepath.Join(account, "config.toml.before-shared")) != "own-config" {
		t.Fatal("the account's own configuration was lost or not replaced by the shared one")
	}
	if _, err = owner.prepareManagedExecution(config, account); err != nil {
		t.Fatal("an existing layout was rejected", err)
	}
	// The instance follows CODEX_HOME when its settings name no home, and an
	// account lets go of what its former home shared.
	former := shared
	ambient := filepath.Join(root, "ambient")
	write(filepath.Join(ambient, "AGENTS.md"), "ambient-instructions")
	source["CODEX_HOME"], config.HomePath = ambient, nil
	if execution, err = owner.prepareManagedExecution(config, account); err != nil {
		t.Fatal(err)
	}
	if home := execution.EnvironmentOverrides["CODEX_SQLITE_HOME"]; home == nil || *home != ambient || read(filepath.Join(account, "AGENTS.md")) != "ambient-instructions" {
		t.Fatal("the account does not share the home Codex runs in")
	}
	if _, err := os.Lstat(filepath.Join(account, "config.toml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the account still reads its former home's configuration", err)
	}
	config.HomePath = &former
	if _, err = owner.prepareManagedExecution(config, account); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(account, "auth.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(shared, "auth.json"), filepath.Join(account, "auth.json")); err != nil {
		t.Skip("symbolic links are unavailable", err)
	}
	var failure *c.RuntimeError
	if _, err = owner.prepareManagedExecution(config, account); !errors.As(err, &failure) || failure.Code != "INVALID_PROVIDER_CONFIG" {
		t.Fatal("an account signed in with the shared account", err)
	}
}

// Where files cannot be linked an account holds copies. A change on either
// side reaches the other; only copies changed on both sides are set aside.
func TestAccountFileCopiesFollowBothSides(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	target, link := filepath.Join(root, "shared.toml"), filepath.Join(root, "account.toml")
	write := func(path, value string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	agreed := ""
	sync := func(want string, asides int) {
		t.Helper()
		var err error
		if agreed, err = syncAccountFile(target, link, agreed); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{target, link} {
			if raw, _ := os.ReadFile(path); string(raw) != want {
				t.Fatalf("%s holds %q, want %q", path, raw, want)
			}
		}
		if found, _ := filepath.Glob(link + ".before-shared*"); len(found) != asides {
			t.Fatalf("copies were set aside as %q", found)
		}
	}
	write(target, "first")
	sync("first", 0)
	write(link, "account change")
	sync("account change", 0)
	write(target, "shared change")
	sync("shared change", 0)
	write(target, "shared wins")
	write(link, "account loses")
	sync("shared wins", 1)
	sync("shared wins", 1)
}

// A Pi account keeps its own credentials and reads the settings, models and
// sessions of the instance's agent directory, so a conversation continues
// on any account.
func TestProviderPiAccountSharesSessionsNotCredentials(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	shared, account := filepath.Join(root, "agent"), filepath.Join(root, "account")
	config := c.ProviderInstanceConfig{InstanceID: "pi", Kind: "pi", DisplayName: "Pi", Enabled: true, BinaryPath: "pi", LaunchArgs: []string{}, AgentDir: &shared}
	owner := &ProviderAccountExecutions{home: root, cwd: root, environment: func() map[string]string { return map[string]string{} }}
	for name, value := range map[string]string{"auth.json": `{"deepseek":{"type":"api_key","key":"shared"}}`, "settings.json": `{"defaultModel":"x"}`} {
		if err := os.MkdirAll(shared, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(shared, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	execution, err := owner.prepareManagedExecution(config, account)
	if err != nil {
		t.Fatal(err)
	}
	env, err := BuildProviderTerminalEnvironment(execution.Config, map[string]string{}, execution.EnvironmentOverrides, root, root)
	if err != nil {
		t.Fatal(err)
	}
	if env["PI_CODING_AGENT_DIR"] != account || env["PI_CODING_AGENT_SESSION_DIR"] != filepath.Join(shared, "sessions") {
		t.Fatalf("Pi runs in %q with sessions in %q", env["PI_CODING_AGENT_DIR"], env["PI_CODING_AGENT_SESSION_DIR"])
	}
	// Pi writes straight into the directory it is given; the instance's
	// history finds what an account wrote there.
	worktree := filepath.Join(root, "worktree")
	setPiAccountSessions(env, execution.EnvironmentOverrides, worktree)
	if err := os.MkdirAll(env["PI_CODING_AGENT_SESSION_DIR"], 0o700); err != nil {
		t.Fatal(err)
	}
	header, _ := json.Marshal(map[string]any{"type": "session", "version": 3, "id": "conversation", "timestamp": "2026-01-01T00:00:00.000Z", "cwd": worktree})
	question := `{"type":"message","id":"a","parentId":null,"timestamp":"2026-01-01T00:00:01.000Z","message":{"role":"user","content":[{"type":"text","text":"hello"}],"timestamp":1}}`
	if err := os.WriteFile(filepath.Join(env["PI_CODING_AGENT_SESSION_DIR"], "2026_conversation.jsonl"), []byte(string(header)+"\n"+question+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if sessions, err := fileProviderHistory(config, map[string]string{}, root, worktree).list(t.Context()); err != nil || len(sessions) != 1 || sessions[0].id != "conversation" {
		t.Fatal("an account's conversation is missing from the history", sessions, err)
	}
	if _, err := os.Stat(filepath.Join(account, "auth.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the account received the shared credentials", err)
	}
	if raw, _ := os.ReadFile(filepath.Join(account, "settings.json")); string(raw) != `{"defaultModel":"x"}` {
		t.Fatal("the account does not read the shared settings")
	}
	if err := os.WriteFile(filepath.Join(account, "auth.json"), []byte(`{"anthropic":{"type":"oauth"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(filepath.Join(shared, "auth.json")); !strings.Contains(string(raw), "deepseek") || strings.Contains(string(raw), "anthropic") {
		t.Fatal("an account's sign-in reached the shared credentials")
	}
	if backends := readPiBackends(filepath.Join(account, "auth.json")); len(backends) != 1 || backends[0] != "anthropic" {
		t.Fatal("the account's model providers were misread", backends)
	}
}

// A variable that names its Runtime source follows it: a key the person
// replaced in their shell is the one the next launch uses. One the Runtime
// lacks stays unset, and no variable of the same name stands in for it.
func TestProviderVariableFollowsItsRuntimeSource(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "config.toml")
	if err := os.WriteFile(path, []byte("[providers.instances.codex]\nenv = { TOKEN = \"$MY_TOKEN\", GONE = \"$MISSING\", \"MY-VAR\" = \"$ProgramFiles(x86)\" }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	testProviderSecretVault(t)
	store := newProviderSettingsStore(path, root)
	config, _ := store.Instance("codex")
	// Saving another setting keeps every name.
	config.DisplayName = "Renamed"
	if err := store.UpsertInstance(config); err != nil {
		t.Fatal(err)
	}
	config, _ = newProviderSettingsStore(path, root).Instance("codex")
	if config.DisplayName != "Renamed" {
		t.Fatal("the settings do not load again")
	}
	for _, token := range []string{"first", "rotated"} {
		environment, err := BuildProviderEnvironment(config, map[string]string{"MY_TOKEN": token, "GONE": "someone-else", "ProgramFiles(x86)": "programs"}, nil, root, root)
		if err != nil || environment["TOKEN"] != token || environment["MY-VAR"] != "programs" {
			t.Fatalf("the Provider does not get the current value %q: %v", token, err)
		}
		if _, exists := environment["GONE"]; exists {
			t.Fatal("an unrelated variable stood in for the configured one")
		}
	}
}

// A Claude account does its own work: a backend the Runtime inherited would
// run it, and bill it, elsewhere. One the instance configures stays.
func TestClaudeAccountIgnoresInheritedBackend(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	source := map[string]string{"CLAUDE_CODE_USE_BEDROCK": "1", "ANTHROPIC_BASE_URL": "https://inherited.example"}
	config := c.ProviderInstanceConfig{InstanceID: "claude", Kind: "claude", DisplayName: "Claude", Enabled: true, BinaryPath: "claude", LaunchArgs: []string{}, EnvironmentVariables: []c.ProviderEnvironmentVariable{{Name: "ANTHROPIC_BASE_URL", Value: "https://configured.example"}}}
	owner := &ProviderAccountExecutions{home: root, cwd: root, environment: func() map[string]string { return source }}
	env, err := BuildProviderEnvironment(config, source, owner.accountEnvironment(config, filepath.Join(root, "account")), root, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, inherited := env["CLAUDE_CODE_USE_BEDROCK"]; inherited || env["ANTHROPIC_BASE_URL"] != "https://configured.example" {
		t.Fatal("the account runs on another backend", env["CLAUDE_CODE_USE_BEDROCK"], env["ANTHROPIC_BASE_URL"])
	}
}

// Claude Code on Windows keeps its conversations under USERPROFILE whatever
// HOME says. Hearth must look there, or it takes a saved conversation for
// missing and starts another in its place.
func TestClaudeConversationIsFoundInItsOwnHome(t *testing.T) {
	root := t.TempDir()
	env := map[string]string{"HOME": filepath.Join(root, "home"), "USERPROFILE": filepath.Join(root, "profile")}
	own := env["HOME"]
	if runtime.GOOS == "windows" {
		own = env["USERPROFILE"]
	}
	transcript := filepath.Join(own, ".claude", "projects", "project", "session.jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(transcript, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if found := claudeSessionFile(env, root, root, "session"); found != transcript {
		t.Fatalf("found %q, want the conversation Claude saved in %q", found, transcript)
	}
}
