package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

const piModelsSchema = "https://pi.dev/schemas/models.schema.json"

// PiModelsFile edits the models.json of a local Pi instance. The file stays
// the only record: Hearth reads it on every request, writes only the
// providers it was given, and keeps every other key and field as found.
type PiModelsFile struct {
	Registry    *ProviderRegistryState
	Queue       *KeyedOperationQueue
	Home        string
	Environment func() map[string]string
}

func (f PiModelsFile) Handle(ctx context.Context, request c.Request) (any, error) {
	if len(request.Host) > 0 {
		host, err := c.ParseExecutionHost(request.Host)
		if err != nil {
			return nil, err
		}
		if host.Kind != "local" {
			return nil, sshPromptError("PROVIDER_NOT_AVAILABLE", "Remote Provider configuration requires the owning host.")
		}
	}
	switch request.Method {
	case c.PiModelsGetMethod:
		input, err := c.ParsePiModelsGetRequest(request.Params)
		if err != nil {
			return nil, err
		}
		path, err := f.path(input.InstanceID)
		if err != nil {
			return nil, err
		}
		return f.Queue.Run("pi-models:"+path, func() (any, error) { return readPiModelsFile(path) })
	case c.PiModelsSaveMethod:
		input, err := c.ParsePiModelsSaveRequest(request.Params)
		if err != nil {
			return nil, err
		}
		path, err := f.path(input.InstanceID)
		if err != nil {
			return nil, err
		}
		return f.Queue.Run("pi-models:"+path, func() (any, error) {
			if err := writePiModelsFile(path, input.Revision, input.Providers); err != nil {
				return nil, err
			}
			return readPiModelsFile(path)
		})
	case c.PiModelsTestMethod:
		input, err := c.ParsePiModelsTestRequest(request.Params)
		if err != nil {
			return nil, err
		}
		config, err := f.config(input.InstanceID)
		if err != nil {
			return nil, err
		}
		return testPiModelsProvider(ctx, *config, f.Environment(), f.Home, input.Provider)
	case c.PiModelsCatalogMethod:
		input, err := c.ParsePiModelsGetRequest(request.Params)
		if err != nil {
			return nil, err
		}
		config, err := f.config(input.InstanceID)
		if err != nil {
			return nil, err
		}
		env, err := BuildProviderEnvironment(*config, f.Environment(), nil, f.Home, f.Home)
		if err != nil {
			return nil, err
		}
		choices, err := readPiBuiltinProviders(ctx, config.BinaryPath, f.Home, probeEnvironmentEntries(env))
		if err != nil {
			return nil, &c.RuntimeError{Code: "PI_PROVIDERS_UNAVAILABLE", Message: err.Error()}
		}
		return &c.PiModelsCatalog{Providers: choices}, nil
	}
	return nil, &c.RuntimeError{Code: "INVALID_REQUEST", Message: "Unsupported Pi models request."}
}

func (f PiModelsFile) path(instanceID string) (string, error) {
	config, err := f.config(instanceID)
	if err != nil {
		return "", err
	}
	return f.filePath(*config)
}

func (f PiModelsFile) config(instanceID string) (*c.ProviderInstanceConfig, error) {
	config, err := f.Registry.Config(instanceID)
	if err != nil {
		return nil, err
	}
	if config == nil {
		return nil, sshPromptError("PROVIDER_NOT_FOUND", "Provider instance is not configured.")
	}
	if config.Kind != "pi" {
		return nil, &c.RuntimeError{Code: "INVALID_REQUEST", Message: "Only Pi instances have models.json."}
	}
	return config, nil
}

// filePath refuses a relative agentDir: chats resolve it against each
// worktree, so no single models.json is the one Pi reads.
func (f PiModelsFile) filePath(config c.ProviderInstanceConfig) (string, error) {
	if dir := config.AgentDir; dir != nil && *dir != "" && *dir != "~" && !strings.HasPrefix(*dir, "~/") && !filepath.IsAbs(*dir) {
		return "", &c.RuntimeError{Code: "PI_MODELS_RELATIVE_AGENT_DIR", Message: "A relative agentDir has a models.json per worktree."}
	}
	return piModelsPath(config, f.Home), nil
}

func piModelsPath(config c.ProviderInstanceConfig, home string) string {
	return filepath.Join(providerPiAgentDir(config, home, home), "models.json")
}

func piModelsRevision(data []byte) string {
	if data == nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func readPiModelsBytes(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err == nil && data == nil {
		data = []byte{}
	}
	return data, err
}

func piModelsInvalidFile(path string) error {
	return &c.RuntimeError{Code: "PI_MODELS_UNREADABLE", Message: path + " is not a valid models.json.", Details: map[string]any{"path": path}}
}

func readPiModelsFile(path string) (*c.PiModelsDocument, error) {
	data, err := readPiModelsBytes(path)
	if err != nil {
		return nil, err
	}
	document := &c.PiModelsDocument{Path: path, Revision: piModelsRevision(data), Providers: []c.CustomProvider{}}
	if len(bytes.TrimSpace(data)) == 0 {
		return document, nil
	}
	root, err := parseOrderedObject(data)
	if err != nil {
		return nil, piModelsInvalidFile(path)
	}
	providers, err := root.object("providers")
	if err != nil {
		return nil, piModelsInvalidFile(path)
	}
	for _, id := range providers.keys {
		entry, err := parseOrderedObject(providers.values[id])
		if err != nil {
			return nil, piModelsInvalidFile(path)
		}
		provider := c.CustomProvider{ID: id, Name: entry.text("name"), BaseURL: entry.text("baseUrl"), API: entry.text("api"), APIKey: entry.text("apiKey"), Models: []c.CustomProviderModel{}, Raw: providers.values[id]}
		var models []json.RawMessage
		if raw, ok := entry.values["models"]; ok && json.Unmarshal(raw, &models) != nil {
			return nil, piModelsInvalidFile(path)
		}
		for _, raw := range models {
			item, err := parseOrderedObject(raw)
			if err != nil {
				return nil, piModelsInvalidFile(path)
			}
			model := c.CustomProviderModel{ID: item.text("id"), Name: item.text("name"), Raw: raw}
			_ = json.Unmarshal(item.values["reasoning"], &model.Reasoning)
			model.ContextWindow = piModelsTokenCount(item.values["contextWindow"])
			model.MaxTokens = piModelsTokenCount(item.values["maxTokens"])
			var input []string
			_ = json.Unmarshal(item.values["input"], &input)
			model.Images = slices.Contains(input, "image")
			provider.Models = append(provider.Models, model)
		}
		document.Providers = append(document.Providers, provider)
	}
	return document, nil
}

// writePiModelsFile refuses to write over content other than revision, so an
// edit made outside Hearth since the read is never lost.
func writePiModelsFile(path, revision string, providers []c.CustomProvider) error {
	data, err := readPiModelsBytes(path)
	if err != nil {
		return err
	}
	if piModelsRevision(data) != revision {
		return &c.RuntimeError{Code: "PI_MODELS_CONFLICT", Message: "models.json changed since it was read."}
	}
	root := newOrderedObject()
	if len(bytes.TrimSpace(data)) > 0 {
		if root, err = parseOrderedObject(data); err != nil {
			return piModelsInvalidFile(path)
		}
	} else {
		root.setValue("$schema", piModelsSchema)
	}
	entries := newOrderedObject()
	for _, provider := range providers {
		entry, err := mergePiModelsProvider(provider)
		if err != nil {
			return err
		}
		entries.set(provider.ID, entry)
	}
	encodedProviders, err := entries.MarshalJSON()
	if err != nil {
		return err
	}
	root.set("providers", encodedProviders)
	encoded, err := root.MarshalJSON()
	if err != nil {
		return err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, encoded, "", "  "); err != nil {
		return err
	}
	out.WriteByte('\n')
	return writeFileAtomically(path, out.Bytes())
}

func mergePiModelsProvider(provider c.CustomProvider) (json.RawMessage, error) {
	entry := newOrderedObject()
	if len(provider.Raw) > 0 {
		var err error
		if entry, err = parseOrderedObject(provider.Raw); err != nil {
			return nil, err
		}
	}
	entry.setText("name", provider.Name)
	entry.setText("baseUrl", provider.BaseURL)
	entry.setText("api", provider.API)
	entry.setText("apiKey", provider.APIKey)
	if len(provider.Models) == 0 {
		entry.remove("models")
	} else {
		models := make([]json.RawMessage, 0, len(provider.Models))
		for _, model := range provider.Models {
			item := newOrderedObject()
			if len(model.Raw) > 0 {
				var err error
				if item, err = parseOrderedObject(model.Raw); err != nil {
					return nil, err
				}
			}
			item.setText("id", model.ID)
			item.setText("name", model.Name)
			if model.Reasoning {
				item.setValue("reasoning", true)
			} else {
				item.remove("reasoning")
			}
			var input []string
			_ = json.Unmarshal(item.values["input"], &input)
			if model.Images {
				if !slices.Contains(input, "image") {
					item.setValue("input", []string{"text", "image"})
				}
			} else if slices.Contains(input, "image") {
				item.setValue("input", []string{"text"})
			}
			item.setTokenCount("contextWindow", model.ContextWindow)
			item.setTokenCount("maxTokens", model.MaxTokens)
			encoded, err := item.MarshalJSON()
			if err != nil {
				return nil, err
			}
			models = append(models, encoded)
		}
		entry.setValue("models", models)
	}
	return entry.MarshalJSON()
}

// writeFileAtomically replaces path with data, keeping the file private
// because models.json can hold API keys.
func writeFileAtomically(path string, data []byte) error {
	// A dotfiles link stays a link: the file it points to is replaced.
	if info, err := os.Lstat(path); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		if target, err := filepath.EvalSymlinks(path); err == nil {
			path = target
		}
	}
	mode := fs.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".models-*.json")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	if _, err = temp.Write(data); err == nil {
		err = temp.Chmod(mode)
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

// orderedObject is a JSON object that keeps its key order through an edit.
type orderedObject struct {
	keys   []string
	values map[string]json.RawMessage
}

func newOrderedObject() *orderedObject {
	return &orderedObject{values: map[string]json.RawMessage{}}
}

func parseOrderedObject(data []byte) (*orderedObject, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return nil, errors.New("expected a JSON object")
	}
	object := newOrderedObject()
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		key := token.(string)
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		object.set(key, value)
	}
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	if decoder.More() {
		return nil, errors.New("unexpected data after the JSON object")
	}
	return object, nil
}

func (o *orderedObject) object(key string) (*orderedObject, error) {
	raw, ok := o.values[key]
	if !ok || string(raw) == "null" {
		return newOrderedObject(), nil
	}
	return parseOrderedObject(raw)
}

func (o *orderedObject) text(key string) string {
	var value string
	_ = json.Unmarshal(o.values[key], &value)
	return value
}

func (o *orderedObject) set(key string, value json.RawMessage) {
	if _, ok := o.values[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.values[key] = value
}

func (o *orderedObject) setValue(key string, value any) {
	encoded, _ := json.Marshal(value)
	o.set(key, encoded)
}

// setText writes a nonempty value and clears an emptied one. A non-string
// value Hearth does not edit is left alone.
func (o *orderedObject) setText(key, value string) {
	if value != "" {
		o.setValue(key, value)
		return
	}
	var current string
	if raw, ok := o.values[key]; ok && json.Unmarshal(raw, &current) == nil {
		o.remove(key)
	}
}

// setTokenCount writes a positive count and clears one the editor showed and
// the user emptied. A value the editor could not show, such as 128000.5, is
// left as the file has it.
func (o *orderedObject) setTokenCount(key string, value int) {
	switch {
	case value > 0:
		o.setValue(key, value)
	case piModelsTokenCount(o.values[key]) > 0:
		o.remove(key)
	}
}

// piModelsTokenCount reads a whole, positive token count however the number
// is written, as 128000, 128000.0 or 1.28e5. Anything else reads as 0.
func piModelsTokenCount(raw json.RawMessage) int {
	var number float64
	if json.Unmarshal(raw, &number) != nil || number < 1 || number > math.MaxInt32 || number != math.Trunc(number) {
		return 0
	}
	return int(number)
}

func (o *orderedObject) remove(key string) {
	if _, ok := o.values[key]; !ok {
		return
	}
	delete(o.values, key)
	o.keys = slices.DeleteFunc(o.keys, func(k string) bool { return k == key })
}

func (o *orderedObject) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	out.WriteByte('{')
	for i, key := range o.keys {
		if i > 0 {
			out.WriteByte(',')
		}
		encoded, err := json.Marshal(key)
		if err != nil {
			return nil, err
		}
		out.Write(encoded)
		out.WriteByte(':')
		out.Write(o.values[key])
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}
