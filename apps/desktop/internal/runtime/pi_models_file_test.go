package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

const piModelsHandWritten = `{
  "$schema": "https://pi.dev/schemas/models.schema.json",
  "providers": {
    "my-openai": {
      "baseUrl": "https://gateway.example.com/v1",
      "api": "openai-completions",
      "apiKey": "!pass show gateway",
      "headers": { "X-Org": "team" },
      "compat": { "maxTokensField": "max_tokens" },
      "models": [
        { "id": "chat-large", "cost": { "input": 1, "output": 2, "cacheRead": 0, "cacheWrite": 0 }, "contextWindow": 200000 }
      ]
    }
  },
  "x-note": "kept"
}
`

// A user's hand-written models.json holds commands, headers, compatibility
// overrides and prices that Hearth has no form for. Editing the entry in
// Hearth must not drop them, or Pi silently loses access or misbills.
func TestPiModelsSaveKeepsWhatHearthDoesNotEdit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "models.json")
	if err := os.WriteFile(path, []byte(piModelsHandWritten), 0o640); err != nil {
		t.Fatal(err)
	}
	document, err := readPiModelsFile(path)
	if err != nil {
		t.Fatal(err)
	}
	providers := document.Providers
	providers[0].Name = "Gateway"
	providers[0].Models[0].MaxTokens = 32000
	providers = append(providers, c.CustomProvider{ID: "deepseek", APIKey: "sk-test"})
	if err := writePiModelsFile(path, document.Revision, providers); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Schema    string `json:"$schema"`
		Note      string `json:"x-note"`
		Providers map[string]struct {
			Name    string
			APIKey  string `json:"apiKey"`
			Headers map[string]string
			Compat  map[string]string
			Models  *[]struct {
				ID            string
				Cost          map[string]float64
				ContextWindow int
				MaxTokens     int
			}
		}
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	gateway := saved.Providers["my-openai"]
	if saved.Schema == "" || saved.Note != "kept" || gateway.APIKey != "!pass show gateway" || gateway.Headers["X-Org"] != "team" || gateway.Compat["maxTokensField"] != "max_tokens" {
		t.Fatalf("Hand-written fields were lost:\n%s", data)
	}
	if gateway.Name != "Gateway" || gateway.Models == nil || len(*gateway.Models) != 1 {
		t.Fatalf("The edit was not applied:\n%s", data)
	}
	if model := (*gateway.Models)[0]; model.Cost["output"] != 2 || model.ContextWindow != 200000 || model.MaxTokens != 32000 {
		t.Fatalf("The model lost its price or limits:\n%s", data)
	}
	if builtin := saved.Providers["deepseek"]; builtin.APIKey != "sk-test" || builtin.Models != nil {
		t.Fatalf("A built-in Provider key must not replace its model list:\n%s", data)
	}
	if strings.Index(string(data), `"baseUrl"`) > strings.Index(string(data), `"headers"`) {
		t.Fatalf("The entry was reordered:\n%s", data)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("The file permissions changed: %v %v", info.Mode(), err)
	}
}

// An edit made in an editor or by `pi` after Hearth read the file must not be
// overwritten by a save based on the older content.
func TestPiModelsSaveRefusesOutsideEdit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "models.json")
	if err := os.WriteFile(path, []byte(piModelsHandWritten), 0o600); err != nil {
		t.Fatal(err)
	}
	document, err := readPiModelsFile(path)
	if err != nil {
		t.Fatal(err)
	}
	outside := strings.Replace(piModelsHandWritten, "chat-large", "chat-xl", 1)
	if err := os.WriteFile(path, []byte(outside), 0o600); err != nil {
		t.Fatal(err)
	}
	err = writePiModelsFile(path, document.Revision, document.Providers[:0])
	var typed *c.RuntimeError
	if !errors.As(err, &typed) || typed.Code != "PI_MODELS_CONFLICT" {
		t.Fatalf("Save over an outside edit returned %v", err)
	}
	if data, _ := os.ReadFile(path); string(data) != outside {
		t.Fatalf("The outside edit was overwritten:\n%s", data)
	}
}

// Pi reads models.json only at launch. A warm Pi process started before the
// file changed must not serve the next turn, or the chosen model is missing.
func TestPiLaunchFingerprintFollowsModelsFile(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{"PI_CODING_AGENT_DIR": dir}
	config := c.ProviderInstanceConfig{InstanceID: "pi", Kind: "pi", BinaryPath: "pi", LaunchArgs: []string{}, EnvironmentVariables: []c.ProviderEnvironmentVariable{}}
	service := &ChatService{}
	before := service.piLaunchFingerprint(config, dir, env, dir)
	if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(piModelsHandWritten), 0o600); err != nil {
		t.Fatal(err)
	}
	if service.piLaunchFingerprint(config, dir, env, dir) == before {
		t.Fatal("A warm Pi process would survive a models.json change")
	}
}

func fakePiBinary(t *testing.T, script string) c.ProviderInstanceConfig {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pi")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return c.ProviderInstanceConfig{InstanceID: "pi", Kind: "pi", DisplayName: "Pi", Enabled: true, BinaryPath: path, LaunchArgs: []string{}, EnvironmentVariables: []c.ProviderEnvironmentVariable{}}
}

// A connection test must try the key typed in the form. A key the instance
// binds from the environment would report a working connection for a wrong
// or missing key, and a server that echoes the key must not show it.
func TestPiModelsConnectionTestUsesOnlyTheFormKey(t *testing.T) {
	home := t.TempDir()
	config := fakePiBinary(t, `echo "401: shell=${OPENAI_API_KEY:-none} $(cat "$PI_CODING_AGENT_DIR/models.json")" >&2; exit 1`)
	config.EnvironmentVariables = []c.ProviderEnvironmentVariable{{Name: "OPENAI_API_KEY", Value: "sk-shell-key"}}
	source := map[string]string{"PATH": os.Getenv("PATH"), "HOME": home, "OPENAI_API_KEY": "sk-shell-key"}
	provider := c.CustomProvider{ID: "gw", BaseURL: "https://gw.example.com/v1", API: "openai-completions", APIKey: "sk-form-secret", Models: []c.CustomProviderModel{{ID: "m"}}}
	result, err := testPiModelsProvider(context.Background(), config, source, home, provider)
	if err != nil {
		t.Fatal(err)
	}
	if result.OK || result.Reason != "failed" || result.Model != "m" {
		t.Fatalf("A failed request was reported as %+v", result)
	}
	if !strings.Contains(result.Message, "shell=none") || strings.Contains(result.Message, "sk-shell-key") {
		t.Fatalf("Pi could use a key from the environment: %s", result.Message)
	}
	if strings.Contains(result.Message, "sk-form-secret") || !strings.Contains(result.Message, "••••") {
		t.Fatalf("The key was shown: %s", result.Message)
	}
	if _, err := os.Stat(filepath.Join(home, ".pi")); !os.IsNotExist(err) {
		t.Fatalf("The test touched the real agent directory: %v", err)
	}
}

// Pi retries an unreachable server. The test must end at its time limit so
// the form never waits on it indefinitely, and must not report success.
func TestPiModelsConnectionTestStopsAtTimeout(t *testing.T) {
	previous := piModelsTestTimeout
	piModelsTestTimeout = 300 * time.Millisecond
	t.Cleanup(func() { piModelsTestTimeout = previous })
	home := t.TempDir()
	config := fakePiBinary(t, `exec sleep 30`)
	source := map[string]string{"PATH": os.Getenv("PATH"), "HOME": home}
	provider := c.CustomProvider{ID: "gw", BaseURL: "https://gw.example.com/v1", API: "openai-completions", APIKey: "k", Models: []c.CustomProviderModel{{ID: "m"}}}
	started := time.Now()
	result, err := testPiModelsProvider(context.Background(), config, source, home, provider)
	if err != nil {
		t.Fatal(err)
	}
	if result.OK || result.Reason != "timeout" || time.Since(started) > 5*time.Second {
		t.Fatalf("A hung Pi was reported as %+v after %v", result, time.Since(started))
	}
}

// Saving one Provider sends every entry back. Numbers written as 1.28e5 or
// 128000.5 in another entry must survive, or an unrelated edit drops a model's
// limits.
func TestPiModelsSaveKeepsTokenLimitsInAnyNotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "models.json")
	const file = `{"providers":{"a":{"baseUrl":"https://a.example.com/v1","api":"openai-completions","models":[{"id":"m","contextWindow":1.28e5,"maxTokens":8192.5}]}}}`
	if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	document, err := readPiModelsFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := document.Providers[0].Models[0].ContextWindow; got != 128000 {
		t.Fatalf("1.28e5 read as %d", got)
	}
	providers := append(document.Providers, c.CustomProvider{ID: "deepseek", APIKey: "k"})
	if err := writePiModelsFile(path, document.Revision, providers); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), `"contextWindow": 128000`) || !strings.Contains(string(data), `"maxTokens": 8192.5`) {
		t.Fatalf("An unrelated save changed token limits:\n%s", data)
	}
}

// Pi accepts entries the editor's form would refuse, such as a Provider keyed
// "@corp/gateway" or a model without an id. Such an entry must neither block
// saving another Provider nor be rewritten by it.
func TestPiModelsSaveAcceptsEntriesTheFormWouldRefuse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "models.json")
	const file = `{"providers":{"@corp/gateway":{"baseUrl":"https://gw.example.com/v1","api":"openai-completions","models":[{"name":"unnamed"}]}}}`
	if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	document, err := readPiModelsFile(path)
	if err != nil {
		t.Fatal(err)
	}
	providers := append(document.Providers, c.CustomProvider{ID: "deepseek", APIKey: "k"})
	request, _ := json.Marshal(c.PiModelsSaveParams{InstanceID: "pi", Revision: document.Revision, Providers: providers})
	input, err := c.ParsePiModelsSaveRequest(request)
	if err != nil {
		t.Fatalf("An entry Pi accepts blocked the save: %v", err)
	}
	if err := writePiModelsFile(path, input.Revision, input.Providers); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), `"id"`) || !strings.Contains(string(data), `"@corp/gateway"`) {
		t.Fatalf("The existing entry was rewritten:\n%s", data)
	}
}

// A models.json managed as a dotfiles link must stay a link, with the change
// in the file it points to; otherwise the user's managed copy silently stops
// being the one Pi reads.
func TestPiModelsSaveWritesThroughALink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "dotfiles", "models.json")
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(piModelsHandWritten), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "agent", "models.json")
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	document, err := readPiModelsFile(link)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePiModelsFile(link, document.Revision, document.Providers[:0]); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("The link was replaced by a file: %v", err)
	}
	if data, _ := os.ReadFile(target); strings.Contains(string(data), "my-openai") {
		t.Fatalf("The linked file was not changed:\n%s", data)
	}
}

// Chats resolve a relative agentDir against each worktree, so the editor has
// no single file to change and must refuse instead of editing another one.
func TestPiModelsEditorRefusesRelativeAgentDir(t *testing.T) {
	relative := ".pi-agent"
	file := PiModelsFile{Home: t.TempDir()}
	_, err := file.filePath(c.ProviderInstanceConfig{Kind: "pi", AgentDir: &relative})
	var typed *c.RuntimeError
	if !errors.As(err, &typed) || typed.Code != "PI_MODELS_RELATIVE_AGENT_DIR" {
		t.Fatalf("A relative agentDir resolved to a file: %v", err)
	}
}
