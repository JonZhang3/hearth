package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// openCodeConfigFiles are the files OpenCode merges from a configuration
// directory, lowest precedence first.
var openCodeConfigFiles = []string{"config.json", "opencode.json", "opencode.jsonc"}

// openCodeConfigSet is the configuration OpenCode loads outside a project,
// lowest precedence first: the global directory, the OPENCODE_CONFIG file,
// then the OPENCODE_CONFIG_DIR directory. A new Provider goes to fallback
// when none of the files exists.
type openCodeConfigSet struct {
	files    []string
	fallback string
}

// openCodeConfigDirectory is the set of one configuration directory.
func openCodeConfigDirectory(dir string) openCodeConfigSet {
	set := openCodeConfigSet{fallback: filepath.Join(dir, "opencode.json")}
	for _, file := range openCodeConfigFiles {
		set.files = append(set.files, filepath.Join(dir, file))
	}
	return set
}

// openCodeConfiguration resolves the instance's set from its environment.
// A relative OPENCODE_CONFIG or OPENCODE_CONFIG_DIR is resolved against each
// worktree, so no one file is the one OpenCode reads.
func openCodeConfiguration(env map[string]string, home string) (openCodeConfigSet, error) {
	if env["HOME"] != "" {
		home = env["HOME"]
	}
	resolve := func(name string) (string, error) {
		path := env[name]
		if path == "" {
			return "", nil
		}
		if path != "~" && !strings.HasPrefix(path, "~/") && !filepath.IsAbs(path) {
			return "", &c.RuntimeError{Code: "OPENCODE_PROVIDERS_RELATIVE_CONFIG", Message: name + " is relative, so each worktree has its own OpenCode configuration."}
		}
		return filepath.Clean(ExpandProviderHome(path, home, home)), nil
	}
	set := openCodeConfigDirectory(openCodeGlobalConfigDir(env, home))
	file, err := resolve("OPENCODE_CONFIG")
	if err != nil {
		return set, err
	}
	dir, err := resolve("OPENCODE_CONFIG_DIR")
	if err != nil {
		return set, err
	}
	if file != "" && !slices.Contains(set.files, file) {
		set.files = append(set.files, file)
	}
	if dir != "" {
		extra := openCodeConfigDirectory(dir)
		set.fallback = extra.fallback
		for _, path := range extra.files {
			// A file already loaded keeps its first, lower place.
			if !slices.Contains(set.files, path) {
				set.files = append(set.files, path)
			}
		}
	}
	return set, nil
}

func (set openCodeConfigSet) key() string {
	return strings.Join(set.files, "\x00")
}

// OpenCodeProvidersFile edits the provider entries of a local OpenCode
// instance's configuration outside projects. A new entry has the 1.x format, which
// 2.x reads too; an entry in the format of 2.x keeps it. The files stay the only record: Hearth reads them on every request and rewrites only the
// entry it was given, keeping comments and every other key as found.
type OpenCodeProvidersFile struct {
	Registry    *ProviderRegistryState
	Queue       *KeyedOperationQueue
	Home        string
	Environment func() map[string]string
}

func (f OpenCodeProvidersFile) Handle(ctx context.Context, request c.Request) (any, error) {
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
	case c.OpenCodeProvidersGetMethod:
		input, err := c.ParseOpenCodeProvidersGetRequest(request.Params)
		if err != nil {
			return nil, err
		}
		_, set, err := f.target(input.InstanceID)
		if err != nil {
			return nil, err
		}
		return f.Queue.Run("opencode-providers:"+set.key(), func() (any, error) { return readOpenCodeProviders(set) })
	case c.OpenCodeProvidersSaveMethod:
		input, err := c.ParseOpenCodeProvidersSaveRequest(request.Params)
		if err != nil {
			return nil, err
		}
		_, set, err := f.target(input.InstanceID)
		if err != nil {
			return nil, err
		}
		return f.Queue.Run("opencode-providers:"+set.key(), func() (any, error) {
			if err := writeOpenCodeProvider(set, *input); err != nil {
				return nil, err
			}
			return readOpenCodeProviders(set)
		})
	case c.OpenCodeProvidersTestMethod:
		input, err := c.ParseOpenCodeProvidersTestRequest(request.Params)
		if err != nil {
			return nil, err
		}
		config, _, err := f.target(input.InstanceID)
		if err != nil {
			return nil, err
		}
		return testOpenCodeProvider(ctx, *config, f.Environment(), f.Home, input.Provider)
	case c.OpenCodeProvidersCatalogMethod:
		input, err := c.ParseOpenCodeProvidersGetRequest(request.Params)
		if err != nil {
			return nil, err
		}
		config, _, err := f.target(input.InstanceID)
		if err != nil {
			return nil, err
		}
		return f.catalog(ctx, *config)
	}
	return nil, &c.RuntimeError{Code: "INVALID_REQUEST", Message: "Unsupported OpenCode providers request."}
}

// target resolves the global configuration directory the instance's OpenCode
// reads. An instance attached to a server reads that server's files instead.
func (f OpenCodeProvidersFile) target(instanceID string) (*c.ProviderInstanceConfig, openCodeConfigSet, error) {
	config, err := f.Registry.Config(instanceID)
	if err != nil {
		return nil, openCodeConfigSet{}, err
	}
	if config == nil {
		return nil, openCodeConfigSet{}, sshPromptError("PROVIDER_NOT_FOUND", "Provider instance is not configured.")
	}
	if config.Kind != "opencode" {
		return nil, openCodeConfigSet{}, &c.RuntimeError{Code: "INVALID_REQUEST", Message: "Only OpenCode instances have opencode.json."}
	}
	if config.ServerURL != nil {
		return nil, openCodeConfigSet{}, &c.RuntimeError{Code: "OPENCODE_PROVIDERS_SERVER", Message: "This instance uses the configuration of its OpenCode server."}
	}
	env, err := BuildProviderEnvironment(*config, f.Environment(), nil, f.Home, f.Home)
	if err != nil {
		return nil, openCodeConfigSet{}, err
	}
	set, err := openCodeConfiguration(env, f.Home)
	if err != nil {
		return nil, openCodeConfigSet{}, err
	}
	return config, set, nil
}

// catalog lists the Providers the instance's OpenCode includes, by name.
func (f OpenCodeProvidersFile) catalog(ctx context.Context, config c.ProviderInstanceConfig) (*c.OpenCodeProvidersCatalog, error) {
	env, err := BuildProviderEnvironment(config, f.Environment(), nil, f.Home, f.Home)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	response, err := fetchOpenCodeCatalog(ctx, config, providers.ProbeCommandOptions{Cwd: f.Home, Env: probeEnvironmentEntries(env), Kind: config.Kind})
	if err != nil {
		return nil, err
	}
	catalog := &c.OpenCodeProvidersCatalog{Providers: []c.CustomProviderChoice{}}
	for _, provider := range response.All {
		if provider.ID == "" {
			continue
		}
		if provider.Name == "" {
			provider.Name = provider.ID
		}
		catalog.Providers = append(catalog.Providers, c.CustomProviderChoice{ID: provider.ID, Name: provider.Name})
	}
	slices.SortFunc(catalog.Providers, func(a, b c.CustomProviderChoice) int {
		if compared := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); compared != 0 {
			return compared
		}
		return strings.Compare(a.ID, b.ID)
	})
	return catalog, nil
}

func openCodeGlobalConfigDir(env map[string]string, home string) string {
	if env["HOME"] != "" {
		home = env["HOME"]
	}
	if xdg := env["XDG_CONFIG_HOME"]; filepath.IsAbs(xdg) {
		return filepath.Join(xdg, "opencode")
	}
	return filepath.Join(home, ".config", "opencode")
}

func openCodeProvidersError(code, message string, path string) error {
	err := &c.RuntimeError{Code: code, Message: message}
	if path != "" {
		err.Details = map[string]any{"path": path}
	}
	return err
}

// readOpenCodeDocuments reads every global configuration file, including
// missing ones, and the revision that names their content together.
func readOpenCodeDocuments(set openCodeConfigSet) ([]mcpDocument, string, error) {
	hash := sha256.New()
	docs := make([]mcpDocument, 0, len(set.files)+1)
	paths := set.files
	// The fallback is read too, so a new Provider can be written there.
	if !slices.Contains(paths, set.fallback) {
		paths = append(slices.Clone(paths), set.fallback)
	}
	for _, path := range paths {
		file := path
		doc, err := readMcpDocument(path, "provider", true)
		var typed *c.RuntimeError
		if errors.As(err, &typed) && typed.Code == "MCP_CONFIG_INVALID" {
			return nil, "", openCodeProvidersError("OPENCODE_PROVIDERS_UNREADABLE", path+" is not a valid OpenCode configuration.", path)
		}
		if err != nil {
			return nil, "", err
		}
		hash.Write([]byte(file))
		if doc.raw == nil {
			hash.Write([]byte{0})
		} else {
			sum := sha256.Sum256(doc.raw)
			hash.Write([]byte{1})
			hash.Write(sum[:])
		}
		docs = append(docs, doc)
	}
	return docs, hex.EncodeToString(hash.Sum(nil)), nil
}

func readOpenCodeProviders(set openCodeConfigSet) (*c.OpenCodeProvidersDocument, error) {
	docs, revision, err := readOpenCodeDocuments(set)
	if err != nil {
		return nil, err
	}
	document := &c.OpenCodeProvidersDocument{Directory: filepath.Dir(set.fallback), Revision: revision, Providers: []c.OpenCodeProviderEntry{}}
	index := map[string]int{}
	for _, doc := range docs {
		if doc.raw == nil {
			continue
		}
		data := maskMcpJSONC(doc.raw)
		root, err := parseOrderedObject(data)
		if err != nil {
			return nil, openCodeProvidersError("OPENCODE_PROVIDERS_UNREADABLE", doc.path+" is not a valid OpenCode configuration.", doc.path)
		}
		providers, err := root.object("provider")
		if err != nil {
			return nil, openCodeProvidersError("OPENCODE_PROVIDERS_UNREADABLE", doc.path+" is not a valid OpenCode configuration.", doc.path)
		}
		native, err := root.object("providers")
		if err != nil {
			return nil, openCodeProvidersError("OPENCODE_PROVIDERS_UNREADABLE", doc.path+" is not a valid OpenCode configuration.", doc.path)
		}
		for _, id := range native.keys {
			providers.set(id, native.values[id]) // It wins over an older entry of the name.
		}
		for _, id := range providers.keys {
			provider, err := readOpenCodeProvider(id, providers.values[id], doc.native[id])
			if err != nil {
				return nil, openCodeProvidersError("OPENCODE_PROVIDERS_UNREADABLE", doc.path+" is not a valid OpenCode configuration.", doc.path)
			}
			// A later file overrides an earlier one, so it shows what OpenCode uses.
			if at, ok := index[id]; ok {
				document.Providers[at].CustomProvider = provider
				document.Providers[at].Paths = append(document.Providers[at].Paths, doc.path)
				continue
			}
			index[id] = len(document.Providers)
			document.Providers = append(document.Providers, c.OpenCodeProviderEntry{CustomProvider: provider, Paths: []string{doc.path}})
		}
	}
	return document, nil
}

func readOpenCodeProvider(id string, raw json.RawMessage, native bool) (c.CustomProvider, error) {
	entry, err := parseOrderedObject(raw)
	if err != nil {
		return c.CustomProvider{}, err
	}
	if native {
		return readOpenCode2Provider(id, raw, entry)
	}
	options, err := entry.object("options")
	if err != nil {
		return c.CustomProvider{}, err
	}
	provider := c.CustomProvider{ID: id, Name: entry.text("name"), API: entry.text("npm"), BaseURL: options.text("baseURL"), APIKey: options.text("apiKey"), Models: []c.CustomProviderModel{}, Raw: raw}
	models, err := entry.object("models")
	if err != nil {
		return c.CustomProvider{}, err
	}
	for _, key := range models.keys {
		item, err := parseOrderedObject(models.values[key])
		if err != nil {
			return c.CustomProvider{}, err
		}
		model := c.CustomProviderModel{ID: key, Name: item.text("name"), Raw: models.values[key]}
		_ = json.Unmarshal(item.values["reasoning"], &model.Reasoning)
		model.Images = slices.Contains(openCodeModelInput(item), "image")
		if limit, err := item.object("limit"); err == nil {
			model.ContextWindow = piModelsTokenCount(limit.values["context"])
			model.MaxTokens = piModelsTokenCount(limit.values["output"])
		}
		provider.Models = append(provider.Models, model)
	}
	return provider, nil
}

func openCodeModelInput(item *orderedObject) []string {
	var input []string
	if modalities, err := item.object("modalities"); err == nil {
		_ = json.Unmarshal(modalities.values["input"], &input)
	}
	return input
}

// writeOpenCodeProvider applies one change to the files read at revision, so
// an edit made outside Hearth since that read is never lost. The change goes
// to the file that defines the Provider; a new Provider goes to the file of
// highest precedence that exists.
func writeOpenCodeProvider(set openCodeConfigSet, input c.OpenCodeProvidersSaveParams) error {
	docs, revision, err := readOpenCodeDocuments(set)
	if err != nil {
		return err
	}
	if revision != input.Revision {
		return openCodeProvidersError("OPENCODE_PROVIDERS_CONFLICT", "The OpenCode configuration changed since it was read.", "")
	}
	owners := func(id string) []int {
		var found []int
		for i, doc := range docs {
			if doc.entries[id] != nil {
				found = append(found, i)
			}
		}
		return found
	}
	target := -1
	for i, doc := range docs {
		if doc.raw != nil && slices.Contains(set.files, doc.path) {
			target = i
		}
	}
	if target < 0 {
		target = slices.IndexFunc(docs, func(doc mcpDocument) bool { return doc.path == set.fallback })
	}
	if input.EditID != "" {
		found := owners(input.EditID)
		switch {
		case len(found) == 0:
			return openCodeProvidersError("OPENCODE_PROVIDERS_CONFLICT", "The OpenCode configuration changed since it was read.", "")
		case len(found) > 1:
			return openCodeProvidersError("OPENCODE_PROVIDERS_SHARED", "This Provider is defined in more than one file.", "")
		}
		target = found[0]
	}
	doc := docs[target]
	if input.Provider == nil {
		return openCodeProvidersWrite(doc, mcpEdit{name: input.EditID})
	}
	if input.Provider.ID != input.EditID && len(owners(input.Provider.ID)) > 0 {
		return openCodeProvidersError("OPENCODE_PROVIDERS_DUPLICATE", "Another Provider has this ID.", "")
	}
	merge := mergeOpenCodeProvider
	if doc.native[input.EditID] {
		merge = mergeOpenCode2Provider
		doc.native[input.Provider.ID] = true
	}
	value, err := merge(*input.Provider)
	if err != nil {
		return err
	}
	edits := []mcpEdit{}
	// A rename removes the old entry in the same write that adds the new one,
	// so a failed save cannot lose the Provider.
	if input.EditID != "" && input.EditID != input.Provider.ID {
		edits = append(edits, mcpEdit{name: input.EditID})
	}
	return openCodeProvidersWrite(doc, append(edits, mcpEdit{name: input.Provider.ID, value: value})...)
}

func openCodeProvidersWrite(doc mcpDocument, edits ...mcpEdit) error {
	for i, edit := range edits {
		if edit.value != nil {
			// Entries of the provider object sit two levels deep.
			var indented bytes.Buffer
			if err := json.Indent(&indented, edit.value, "    ", "  "); err != nil {
				return err
			}
			edits[i].value = indented.Bytes()
		}
	}
	err := doc.writeAll(edits...)
	var typed *c.RuntimeError
	if errors.As(err, &typed) {
		switch typed.Code {
		case "MCP_EDIT_CONFLICT":
			return openCodeProvidersError("OPENCODE_PROVIDERS_CONFLICT", "The OpenCode configuration changed since it was read.", "")
		case "MCP_CONFIG_INVALID":
			return openCodeProvidersError("OPENCODE_PROVIDERS_UNREADABLE", doc.path+" is not a valid OpenCode configuration.", doc.path)
		}
	}
	return err
}

// mergeOpenCodeProvider writes the form's fields onto the entry as read,
// keeping every field the form does not show.
func mergeOpenCodeProvider(provider c.CustomProvider) (json.RawMessage, error) {
	entry := newOrderedObject()
	if len(provider.Raw) > 0 {
		var err error
		if entry, err = parseOrderedObject(provider.Raw); err != nil {
			return nil, err
		}
	}
	entry.setText("name", provider.Name)
	entry.setText("npm", provider.API)
	options, err := entry.object("options")
	if err != nil {
		return nil, err
	}
	options.setText("baseURL", provider.BaseURL)
	options.setText("apiKey", provider.APIKey)
	if err := entry.setObject("options", options); err != nil {
		return nil, err
	}
	current, err := entry.object("models")
	if err != nil {
		return nil, err
	}
	models := newOrderedObject()
	for _, model := range provider.Models {
		item := newOrderedObject()
		if len(model.Raw) > 0 {
			if item, err = parseOrderedObject(model.Raw); err != nil {
				return nil, err
			}
		} else if raw, ok := current.values[model.ID]; ok {
			if item, err = parseOrderedObject(raw); err != nil {
				return nil, err
			}
		}
		item.setText("name", model.Name)
		if model.Reasoning {
			item.setValue("reasoning", true)
		} else {
			item.remove("reasoning")
		}
		if err := setOpenCodeModelImages(item, model.Images); err != nil {
			return nil, err
		}
		// OpenCode rejects a limit without both counts, and with it the whole
		// configuration.
		if (model.ContextWindow > 0) != (model.MaxTokens > 0) {
			return nil, openCodeProvidersError("OPENCODE_PROVIDERS_LIMITS", "OpenCode needs both the context window and the max tokens of a model.", "")
		}
		limit, err := item.object("limit")
		if err != nil {
			return nil, err
		}
		limit.setTokenCount("context", model.ContextWindow)
		limit.setTokenCount("output", model.MaxTokens)
		if err := item.setObject("limit", limit); err != nil {
			return nil, err
		}
		encoded, err := item.MarshalJSON()
		if err != nil {
			return nil, err
		}
		models.set(model.ID, encoded)
	}
	if err := entry.setObject("models", models); err != nil {
		return nil, err
	}
	return entry.MarshalJSON()
}

// setOpenCodeModelImages marks image input in modalities.input, which
// OpenCode reads for a configured model, and allows attachments with it.
func setOpenCodeModelImages(item *orderedObject, images bool) error {
	input := openCodeModelInput(item)
	if images == slices.Contains(input, "image") {
		return nil
	}
	modalities, err := item.object("modalities")
	if err != nil {
		return err
	}
	if images {
		if len(input) == 0 {
			input = []string{"text"}
		}
		modalities.setValue("input", append(input, "image"))
		if _, ok := modalities.values["output"]; !ok {
			modalities.setValue("output", []string{"text"})
		}
		item.setValue("attachment", true)
	} else {
		modalities.setValue("input", slices.DeleteFunc(input, func(kind string) bool { return kind == "image" }))
		item.remove("attachment")
	}
	return item.setObject("modalities", modalities)
}

// setObject stores a nested object, removing the key once it holds nothing.
func (o *orderedObject) setObject(key string, value *orderedObject) error {
	if len(value.keys) == 0 {
		o.remove(key)
		return nil
	}
	encoded, err := value.MarshalJSON()
	if err != nil {
		return err
	}
	o.set(key, encoded)
	return nil
}

// openCode2ProviderPackage is how 2.x names a package of the AI SDK.
const openCode2ProviderPackage = "aisdk:"

// isOpenCode2Provider recognizes an entry in the format of 2.x.
func isOpenCode2Provider(raw json.RawMessage) bool {
	var entry map[string]json.RawMessage
	_ = json.Unmarshal(raw, &entry)
	return entry["npm"] == nil && entry["options"] == nil && (entry["package"] != nil || entry["settings"] != nil)
}

func readOpenCode2Provider(id string, raw json.RawMessage, entry *orderedObject) (c.CustomProvider, error) {
	settings, err := entry.object("settings")
	if err != nil {
		return c.CustomProvider{}, err
	}
	provider := c.CustomProvider{ID: id, Name: entry.text("name"), API: strings.TrimPrefix(entry.text("package"), openCode2ProviderPackage), BaseURL: settings.text("baseURL"), APIKey: settings.text("apiKey"), Models: []c.CustomProviderModel{}, Raw: raw}
	models, err := entry.object("models")
	if err != nil {
		return c.CustomProvider{}, err
	}
	for _, key := range models.keys {
		var item struct {
			Name         string
			Limit        struct{ Context, Output json.RawMessage }
			Capabilities struct {
				Input     []string
				Reasoning struct{ Supported bool }
			}
		}
		if err := json.Unmarshal(models.values[key], &item); err != nil {
			return c.CustomProvider{}, err
		}
		provider.Models = append(provider.Models, c.CustomProviderModel{
			ID: key, Name: item.Name, Raw: models.values[key], Reasoning: item.Capabilities.Reasoning.Supported,
			Images:        slices.Contains(item.Capabilities.Input, "image"),
			ContextWindow: piModelsTokenCount(item.Limit.Context), MaxTokens: piModelsTokenCount(item.Limit.Output),
		})
	}
	return provider, nil
}

// mergeOpenCode2Provider is mergeOpenCodeProvider for an entry of 2.x.
func mergeOpenCode2Provider(provider c.CustomProvider) (json.RawMessage, error) {
	entry := newOrderedObject()
	var err error
	if len(provider.Raw) > 0 {
		if entry, err = parseOrderedObject(provider.Raw); err != nil {
			return nil, err
		}
	}
	entry.setText("name", provider.Name)
	if strings.TrimPrefix(entry.text("package"), openCode2ProviderPackage) != provider.API {
		name := provider.API
		if name != "" {
			name = openCode2ProviderPackage + name
		}
		entry.setText("package", name)
	}
	settings, err := entry.object("settings")
	if err != nil {
		return nil, err
	}
	settings.setText("baseURL", provider.BaseURL)
	settings.setText("apiKey", provider.APIKey)
	if err := entry.setObject("settings", settings); err != nil {
		return nil, err
	}
	current, err := entry.object("models")
	if err != nil {
		return nil, err
	}
	models := newOrderedObject()
	for _, model := range provider.Models {
		item := newOrderedObject()
		raw := model.Raw
		if len(raw) == 0 {
			raw = current.values[model.ID]
		}
		if len(raw) > 0 {
			if item, err = parseOrderedObject(raw); err != nil {
				return nil, err
			}
		}
		item.setText("name", model.Name)
		capabilities, err := item.object("capabilities")
		if err != nil {
			return nil, err
		}
		reasoning, err := capabilities.object("reasoning")
		if err != nil {
			return nil, err
		}
		if supported := string(reasoning.values["supported"]) == "true"; model.Reasoning && !supported {
			capabilities.setValue("reasoning", map[string]bool{"supported": true})
		} else if !model.Reasoning && supported {
			capabilities.remove("reasoning")
		}
		var input []string
		_ = json.Unmarshal(capabilities.values["input"], &input)
		if images := slices.Contains(input, "image"); model.Images && !images {
			if len(input) == 0 {
				input = []string{"text"}
			}
			capabilities.setValue("input", append(input, "image"))
		} else if !model.Images && images {
			capabilities.setValue("input", slices.DeleteFunc(input, func(kind string) bool { return kind == "image" }))
		}
		if err := item.setObject("capabilities", capabilities); err != nil {
			return nil, err
		}
		limit, err := item.object("limit")
		if err != nil {
			return nil, err
		}
		limit.setTokenCount("context", model.ContextWindow)
		limit.setTokenCount("output", model.MaxTokens)
		if err := item.setObject("limit", limit); err != nil {
			return nil, err
		}
		encoded, err := item.MarshalJSON()
		if err != nil {
			return nil, err
		}
		models.set(model.ID, encoded)
	}
	if err := entry.setObject("models", models); err != nil {
		return nil, err
	}
	return entry.MarshalJSON()
}
