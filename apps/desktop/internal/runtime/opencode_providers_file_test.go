package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

const openCodeHandWritten = `{
  "$schema": "https://opencode.ai/config.json",
  // Work gateway; key comes from the keychain export.
  "model": "gateway/chat-large",
  "provider": {
    "gateway": {
      "npm": "@ai-sdk/openai-compatible",
      "options": {
        "baseURL": "https://gateway.example.com/v1",
        "apiKey": "{env:GATEWAY_KEY}",
        "headers": { "X-Org": "team" }, // required by the proxy
      },
      "models": {
        "chat-large": { "id": "upstream-large", "cost": { "input": 1, "output": 2 }, "limit": { "context": 200000, "output": 8192 } },
      },
    },
    /* kept as is */
    "anthropic": { "options": { "apiKey": "{file:~/.secrets/anthropic}" } }
  },
  "mcp": { "docs": { "type": "remote", "url": "https://docs.example.com/mcp" } }
}
`

func readOpenCodeConfig(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err := json.Unmarshal(maskMcpJSONC(data), &value); err != nil {
		t.Fatalf("The saved file is not valid JSONC: %v\n%s", err, data)
	}
	return value
}

// A user's opencode.jsonc holds comments, other settings, other Providers and
// fields Hearth has no form for, such as headers, prices and the upstream
// model id. Editing and renaming one Provider in Hearth must change only that
// entry, or OpenCode silently loses access, misbills, or loses its MCP setup.
func TestOpenCodeProvidersSaveChangesOnlyTheEditedEntry(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "opencode.jsonc")
	if err := os.WriteFile(path, []byte(openCodeHandWritten), 0o640); err != nil {
		t.Fatal(err)
	}
	document, err := readOpenCodeProviders(openCodeConfigDirectory(dir))
	if err != nil {
		t.Fatal(err)
	}
	if len(document.Providers) != 2 || document.Providers[0].API != "@ai-sdk/openai-compatible" || document.Providers[0].Models[0].MaxTokens != 8192 {
		t.Fatalf("The configuration was misread: %+v", document.Providers)
	}
	edited := document.Providers[0].CustomProvider
	edited.ID, edited.Name = "work", "Work gateway"
	edited.Models[0].MaxTokens, edited.Models[0].Images = 32000, true
	if err := writeOpenCodeProvider(openCodeConfigDirectory(dir), c.OpenCodeProvidersSaveParams{Revision: document.Revision, EditID: "gateway", Provider: &edited}); err != nil {
		t.Fatal(err)
	}

	data, _ := os.ReadFile(path)
	for _, kept := range []string{"// Work gateway; key comes from the keychain export.", "/* kept as is */", `"anthropic": { "options": { "apiKey": "{file:~/.secrets/anthropic}" } }`} {
		if !strings.Contains(string(data), kept) {
			t.Fatalf("%q was lost:\n%s", kept, data)
		}
	}
	saved := readOpenCodeConfig(t, path)
	if saved["model"] != "gateway/chat-large" || saved["mcp"] == nil {
		t.Fatalf("Other settings were lost:\n%s", data)
	}
	providers := saved["provider"].(map[string]any)
	if _, ok := providers["gateway"]; ok {
		t.Fatalf("The renamed Provider kept its old entry:\n%s", data)
	}
	work := providers["work"].(map[string]any)
	options := work["options"].(map[string]any)
	if work["name"] != "Work gateway" || options["apiKey"] != "{env:GATEWAY_KEY}" || options["headers"].(map[string]any)["X-Org"] != "team" {
		t.Fatalf("The entry lost its fields:\n%s", data)
	}
	model := work["models"].(map[string]any)["chat-large"].(map[string]any)
	limit := model["limit"].(map[string]any)
	if model["id"] != "upstream-large" || model["cost"].(map[string]any)["output"] != float64(2) || limit["context"] != float64(200000) || limit["output"] != float64(32000) {
		t.Fatalf("The model lost its upstream id, price or limits:\n%s", data)
	}
	if input := model["modalities"].(map[string]any)["input"].([]any); len(input) != 2 || input[1] != "image" {
		t.Fatalf("Image input is not where OpenCode reads it:\n%s", data)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("The file permissions changed: %v %v", info.Mode(), err)
	}
}

// OpenCode 2 writes Providers in a group and a format of its own, and that
// entry wins over an older one. An edit has to land there with everything
// Hearth has no form for, or OpenCode goes on with the old settings.
func TestOpenCodeProvidersSaveKeepsTheEntryOfItsVersion(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "opencode.jsonc")
	if err := os.WriteFile(path, []byte(`{
  // mine
  "provider": { "old": { "npm": "@ai-sdk/openai", "options": { "baseURL": "https://old.example.com/v1" } } },
  "providers": {
    "gateway": {
      "package": "aisdk:@ai-sdk/openai-compatible",
      "settings": { "baseURL": "https://gateway.example.com/v1", "apiKey": "{env:GATEWAY_KEY}", "timeout": 5 },
      "headers": { "X-Org": "team" },
      "models": { "large": { "modelID": "upstream-large", "capabilities": { "tools": true, "input": ["text"], "reasoning": { "supported": true, "field": "thinking" } }, "limit": { "context": 200000, "output": 8192 } } }
    }
  }
}`), 0o600); err != nil {
		t.Fatal(err)
	}
	set := openCodeConfigDirectory(dir)
	document, err := readOpenCodeProviders(set)
	if err != nil || len(document.Providers) != 2 {
		t.Fatalf("read %+v, %v", document, err)
	}
	edited := document.Providers[1].CustomProvider
	if edited.ID != "gateway" || edited.API != "@ai-sdk/openai-compatible" || edited.APIKey != "{env:GATEWAY_KEY}" || !edited.Models[0].Reasoning || edited.Models[0].MaxTokens != 8192 {
		t.Fatalf("The entry was misread: %+v", edited)
	}
	edited.ID, edited.BaseURL, edited.Models[0].Images = "work", "https://work.example.com/v1", true
	if err := writeOpenCodeProvider(set, c.OpenCodeProvidersSaveParams{Revision: document.Revision, EditID: "gateway", Provider: &edited}); err != nil {
		t.Fatal(err)
	}
	saved := readOpenCodeConfig(t, path)
	if old := saved["provider"].(map[string]any); len(old) != 1 || old["old"] == nil {
		t.Fatalf("The older group changed: %v", old)
	}
	native := saved["providers"].(map[string]any)
	want := map[string]any{"work": map[string]any{
		"package":  "aisdk:@ai-sdk/openai-compatible",
		"settings": map[string]any{"baseURL": "https://work.example.com/v1", "apiKey": "{env:GATEWAY_KEY}", "timeout": float64(5)},
		"headers":  map[string]any{"X-Org": "team"},
		"models": map[string]any{"large": map[string]any{
			"modelID":      "upstream-large",
			"capabilities": map[string]any{"tools": true, "input": []any{"text", "image"}, "reasoning": map[string]any{"supported": true, "field": "thinking"}},
			"limit":        map[string]any{"context": float64(200000), "output": float64(8192)},
		}},
	}}
	if !reflect.DeepEqual(native, want) {
		t.Fatalf("saved %v", native)
	}
	document, err = readOpenCodeProviders(set)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeOpenCodeProvider(set, c.OpenCodeProvidersSaveParams{Revision: document.Revision, EditID: "work"}); err != nil {
		t.Fatal(err)
	}
	if left := readOpenCodeConfig(t, path); len(left["providers"].(map[string]any)) != 0 || left["provider"].(map[string]any)["old"] == nil {
		t.Fatalf("The removal left %v", left)
	}
}

// One file can have a Provider for both versions of OpenCode, of which 2.x uses
// its own. Once that is removed or renamed, the other would come back.
func TestOpenCodeProvidersRemovalTakesBothVersionsEntries(t *testing.T) {
	for _, rename := range []bool{false, true} {
		dir := t.TempDir()
		path := filepath.Join(dir, "opencode.json")
		if err := os.WriteFile(path, []byte(`{"provider":{"gateway":{"npm":"@ai-sdk/openai","options":{"baseURL":"https://old.example.com"}},"kept":{"npm":"@ai-sdk/openai"}},"providers":{"gateway":{"package":"aisdk:@ai-sdk/openai","settings":{"baseURL":"https://new.example.com"}}}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		set := openCodeConfigDirectory(dir)
		document, err := readOpenCodeProviders(set)
		if err != nil {
			t.Fatal(err)
		}
		params := c.OpenCodeProvidersSaveParams{Revision: document.Revision, EditID: "gateway"}
		want := []string{"kept"}
		if rename {
			at := slices.IndexFunc(document.Providers, func(entry c.OpenCodeProviderEntry) bool { return entry.ID == "gateway" })
			renamed := document.Providers[at].CustomProvider
			renamed.ID = "work"
			params.Provider, want = &renamed, []string{"kept", "work"}
		}
		if err := writeOpenCodeProvider(set, params); err != nil {
			t.Fatal(err)
		}
		document, err = readOpenCodeProviders(set)
		if err != nil {
			t.Fatal(err)
		}
		var left []string
		for _, entry := range document.Providers {
			left = append(left, entry.ID)
		}
		slices.Sort(left)
		if !slices.Equal(left, want) {
			t.Fatalf("rename %v left %v", rename, left)
		}
	}
}

// An edit made in an editor or by OpenCode after Hearth read the files must
// not be overwritten by a save based on the older content.
func TestOpenCodeProvidersSaveRefusesOutsideEdit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "opencode.jsonc")
	if err := os.WriteFile(path, []byte(openCodeHandWritten), 0o600); err != nil {
		t.Fatal(err)
	}
	document, err := readOpenCodeProviders(openCodeConfigDirectory(dir))
	if err != nil {
		t.Fatal(err)
	}
	outside := strings.ReplaceAll(openCodeHandWritten, "chat-large", "chat-xl")
	if err := os.WriteFile(path, []byte(outside), 0o600); err != nil {
		t.Fatal(err)
	}
	err = writeOpenCodeProvider(openCodeConfigDirectory(dir), c.OpenCodeProvidersSaveParams{Revision: document.Revision, EditID: "gateway"})
	var typed *c.RuntimeError
	if !errors.As(err, &typed) || typed.Code != "OPENCODE_PROVIDERS_CONFLICT" {
		t.Fatalf("Save over an outside edit returned %v", err)
	}
	if data, _ := os.ReadFile(path); string(data) != outside {
		t.Fatalf("The outside edit was overwritten:\n%s", data)
	}
}

// OpenCode merges a Provider defined in several global files. Changing one of
// those entries would leave the others to override or restore it, so Hearth
// must refuse instead of reporting a change OpenCode does not apply.
func TestOpenCodeProvidersRefusesEntryDefinedInTwoFiles(t *testing.T) {
	dir := t.TempDir()
	first := `{"provider":{"gw":{"options":{"baseURL":"https://a.example.com/v1"}}}}`
	second := `{"provider":{"gw":{"options":{"apiKey":"k"}}}}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(first), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "opencode.json"), []byte(second), 0o600); err != nil {
		t.Fatal(err)
	}
	document, err := readOpenCodeProviders(openCodeConfigDirectory(dir))
	if err != nil {
		t.Fatal(err)
	}
	if len(document.Providers) != 1 || len(document.Providers[0].Paths) != 2 {
		t.Fatalf("The shared entry was not reported: %+v", document.Providers)
	}
	err = writeOpenCodeProvider(openCodeConfigDirectory(dir), c.OpenCodeProvidersSaveParams{Revision: document.Revision, EditID: "gw"})
	var typed *c.RuntimeError
	if !errors.As(err, &typed) || typed.Code != "OPENCODE_PROVIDERS_SHARED" {
		t.Fatalf("Removing a shared entry returned %v", err)
	}
	for name, want := range map[string]string{"config.json": first, "opencode.json": second} {
		if data, _ := os.ReadFile(filepath.Join(dir, name)); string(data) != want {
			t.Fatalf("%s changed:\n%s", name, data)
		}
	}
}

func fakeOpenCodeBinary(t *testing.T, script string) c.ProviderInstanceConfig {
	t.Helper()
	path := filepath.Join(t.TempDir(), "opencode")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n[ \"$1\" = --version ] && echo 1.19.6 && exit\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return c.ProviderInstanceConfig{InstanceID: "opencode", Kind: "opencode", DisplayName: "OpenCode", Enabled: true, BinaryPath: path, LaunchArgs: []string{}, EnvironmentVariables: []c.ProviderEnvironmentVariable{}}
}

// A connection test must try the Provider and key typed in the form. A key
// the instance binds from the environment, or the user's own configuration
// and stored credentials, would report a working connection for a wrong or
// missing key; the test must also leave no session in the user's history,
// and a server that echoes the key must not show it.
func TestOpenCodeProvidersConnectionTestUsesOnlyTheForm(t *testing.T) {
	home := t.TempDir()
	real := filepath.Join(home, ".config", "opencode")
	if err := os.MkdirAll(real, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, "opencode.json"), []byte(`{"provider":{"other":{"options":{"apiKey":"sk-other"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	config := fakeOpenCodeBinary(t, `printf '\033[91mError: \033[0mIncorrect API key: env=%s data=%s %s\n' "${OPENAI_API_KEY:-none}" "$XDG_DATA_HOME" "$(cat "$XDG_CONFIG_HOME/opencode/opencode.json")" >&2; exit 1`)
	config.EnvironmentVariables = []c.ProviderEnvironmentVariable{{Name: "OPENAI_API_KEY", Value: "sk-shell-key"}}
	source := map[string]string{"PATH": os.Getenv("PATH"), "HOME": home, "OPENAI_API_KEY": "sk-shell-key"}
	provider := c.CustomProvider{ID: "gw", BaseURL: "https://gw.example.com/v1", API: "@ai-sdk/openai-compatible", APIKey: "sk-form-secret", Models: []c.CustomProviderModel{{ID: "m"}}}
	result, err := testOpenCodeProvider(context.Background(), config, source, home, provider)
	if err != nil {
		t.Fatal(err)
	}
	if result.OK || result.Reason != "failed" || result.Model != "m" {
		t.Fatalf("A failed request was reported as %+v", result)
	}
	if !strings.HasPrefix(result.Message, "Incorrect API key") || strings.Contains(result.Message, "\x1b") {
		t.Fatalf("OpenCode's error was not kept as plain text: %q", result.Message)
	}
	if !strings.Contains(result.Message, "env=none") || strings.Contains(result.Message, "sk-shell-key") || strings.Contains(result.Message, "sk-other") || !strings.Contains(result.Message, `"gw"`) {
		t.Fatalf("OpenCode could use another key or Provider: %s", result.Message)
	}
	if strings.Contains(result.Message, "sk-form-secret") || !strings.Contains(result.Message, "••••") {
		t.Fatalf("The key was shown: %s", result.Message)
	}
	if strings.Contains(result.Message, filepath.Join(home, ".local")) || strings.Contains(result.Message, "data= ") {
		t.Fatalf("The test ran with the user's data directory: %s", result.Message)
	}
	if entries, _ := os.ReadDir(real); len(entries) != 1 {
		t.Fatalf("The test changed the real configuration directory: %v", entries)
	}
}

// OpenCode retries an unreachable server until stopped. The test must end at
// its time limit so the form never waits on it indefinitely, and must not
// report success.
func TestOpenCodeProvidersConnectionTestStopsAtTimeout(t *testing.T) {
	previous := openCodeProvidersTestTimeout
	openCodeProvidersTestTimeout = 300 * time.Millisecond
	t.Cleanup(func() { openCodeProvidersTestTimeout = previous })
	home := t.TempDir()
	config := fakeOpenCodeBinary(t, `exec sleep 30`)
	source := map[string]string{"PATH": os.Getenv("PATH"), "HOME": home}
	provider := c.CustomProvider{ID: "gw", BaseURL: "https://gw.example.com/v1", API: "@ai-sdk/openai-compatible", Models: []c.CustomProviderModel{{ID: "m"}}}
	started := time.Now()
	result, err := testOpenCodeProvider(context.Background(), config, source, home, provider)
	if err != nil {
		t.Fatal(err)
	}
	if result.OK || result.Reason != "timeout" || time.Since(started) > 5*time.Second {
		t.Fatalf("A hung OpenCode was reported as %+v after %v", result, time.Since(started))
	}
}

// OpenCode rejects its whole configuration when a model's limit lacks either
// count, which stops every Chat of the instance. A save with only one of them
// must leave the file as it was.
func TestOpenCodeProvidersSaveRefusesOneTokenLimit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "opencode.jsonc")
	if err := os.WriteFile(path, []byte(openCodeHandWritten), 0o640); err != nil {
		t.Fatal(err)
	}
	set := openCodeConfigDirectory(dir)
	document, err := readOpenCodeProviders(set)
	if err != nil {
		t.Fatal(err)
	}
	edited := document.Providers[0].CustomProvider
	edited.Models[0].MaxTokens = 0
	err = writeOpenCodeProvider(set, c.OpenCodeProvidersSaveParams{Revision: document.Revision, EditID: "gateway", Provider: &edited})
	var typed *c.RuntimeError
	if !errors.As(err, &typed) || typed.Code != "OPENCODE_PROVIDERS_LIMITS" {
		t.Fatalf("A model with only a context window was saved: %v", err)
	}
	if data, _ := os.ReadFile(path); string(data) != openCodeHandWritten {
		t.Fatalf("The refused save changed the file:\n%s", data)
	}
}

// An instance that sets OPENCODE_CONFIG_DIR loads that directory over the
// global one. Hearth must list its entries and save there, or an edit is
// saved where OpenCode's other definition overrides it and has no effect.
func TestOpenCodeProvidersEditTheConfigDirOpenCodeLoads(t *testing.T) {
	home := t.TempDir()
	global := filepath.Join(home, ".config", "opencode")
	work := filepath.Join(home, "work-opencode")
	for _, dir := range []string{global, work} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(global, "opencode.json"), []byte(`{"provider": {"personal": {"options": {"baseURL": "https://personal.example.com/v1"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "opencode.json"), []byte(`{"provider": {"gateway": {"options": {"baseURL": "https://gateway.example.com/v1"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	set, err := openCodeConfiguration(map[string]string{"HOME": home, "OPENCODE_CONFIG_DIR": "~/work-opencode"}, home)
	if err != nil {
		t.Fatal(err)
	}
	document, err := readOpenCodeProviders(set)
	if err != nil {
		t.Fatal(err)
	}
	if len(document.Providers) != 2 {
		t.Fatalf("Providers of OPENCODE_CONFIG_DIR are missing: %+v", document.Providers)
	}
	added := c.CustomProvider{ID: "local", API: "@ai-sdk/openai-compatible", BaseURL: "http://localhost:11434/v1"}
	if err := writeOpenCodeProvider(set, c.OpenCodeProvidersSaveParams{Revision: document.Revision, Provider: &added}); err != nil {
		t.Fatal(err)
	}
	providers := readOpenCodeConfig(t, filepath.Join(work, "opencode.json"))["provider"].(map[string]any)
	if providers["local"] == nil || providers["gateway"] == nil {
		t.Fatalf("The new Provider was not saved where OpenCode loads it last: %v", providers)
	}
	if _, err := openCodeConfiguration(map[string]string{"HOME": home, "OPENCODE_CONFIG_DIR": "opencode"}, home); err == nil {
		t.Fatal("A per-worktree configuration directory was edited as one file")
	}
}

// A server may echo the key in its error. Cutting the message to its end must
// not leave part of the key that no longer matches the whole one unmasked.
func TestConnectionTestMessageNeverShowsPartOfAKey(t *testing.T) {
	key := "sk-live-0123456789abcdef"
	// The last 600 bytes start inside the key, and once it is masked, inside
	// a multi-byte mask character.
	message := "Unauthorized: invalid key " + key + strings.Repeat(" é", 196) + "xy"
	shown := connectionTestMessage(message, []string{key})
	for i := 4; i <= len(key); i++ {
		if strings.Contains(shown, key[len(key)-i:]) {
			t.Fatalf("Part of the key is shown: %q", shown)
		}
	}
	if !utf8.ValidString(shown) {
		t.Fatalf("The cut split a character: %q", shown)
	}
}
