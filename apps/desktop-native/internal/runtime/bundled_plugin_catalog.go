package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"regexp"
	"slices"
	"strings"
)

// BundledPluginFile preserves the source bundle's insertion order for catalog
// ordering and later content-addressed snapshot serialization.
type BundledPluginFile struct{ Path, Content string }
type BundledPluginCatalog struct {
	files   []BundledPluginFile
	entries []c.PluginDetail
}

var bundledPluginPath = regexp.MustCompile(`^[^/]+/(?:plugin\.json|icon\.png|LICENSE|UPSTREAM\.md|skills/.+)$`)
var bundledPluginManifestPath = regexp.MustCompile(`^[^/]+/plugin\.json$`)
var bundledWindowsRoot = regexp.MustCompile(`^[a-zA-Z]:`)

func NewBundledPluginCatalog(files []BundledPluginFile) (*BundledPluginCatalog, error) {
	catalog := &BundledPluginCatalog{files: append([]BundledPluginFile{}, files...), entries: []c.PluginDetail{}}
	contents := map[string]string{}
	for _, file := range files {
		if strings.HasPrefix(file.Path, "/") || bundledWindowsRoot.MatchString(file.Path) || strings.ContainsAny(file.Path, "\x00\\") {
			return nil, errors.New("Invalid bundled plugin path.")
		}
		for _, part := range strings.Split(file.Path, "/") {
			if part == "" || part == "." || part == ".." {
				return nil, errors.New("Invalid bundled plugin path.")
			}
		}
		if !bundledPluginPath.MatchString(file.Path) {
			return nil, errors.New("Unsupported bundled plugin component.")
		}
		if _, exists := contents[file.Path]; exists {
			return nil, errors.New("Duplicate bundled plugin path.")
		}
		contents[file.Path] = file.Content
	}
	identities, invocations := map[string]bool{}, map[string]bool{}
	for _, file := range files {
		if !bundledPluginManifestPath.MatchString(file.Path) {
			continue
		}
		manifest, err := c.ParseBundledPluginManifest([]byte(file.Content))
		if err != nil {
			return nil, err
		}
		prefix := strings.Split(file.Path, "/")[0]
		if prefix != manifest.Name {
			return nil, errors.New("Plugin directory must match its name.")
		}
		required := func(name string) (string, error) {
			value := contents[prefix+"/"+name]
			if value == "" {
				return "", fmt.Errorf("Missing plugin resource: %s", name)
			}
			return value, nil
		}
		markdown, err := required("skills/" + manifest.Invocation + "/SKILL.md")
		if err != nil {
			return nil, err
		}
		name := manifest.Name
		if manifest.DisplayName != nil {
			name = *manifest.DisplayName
		}
		category := "other"
		if manifest.Category != nil {
			category = *manifest.Category
		}
		entry := c.PluginDetail{PluginSummary: c.PluginSummary{ID: manifest.ID, Name: manifest.Name, DisplayName: &name, Category: &category, Description: manifest.Description, Version: manifest.Version, License: manifest.License, Origin: "bundled", Components: []c.PluginComponent{{ID: manifest.ID + "/skills/" + manifest.Invocation, Kind: "skill", Invocation: manifest.Invocation, QuickAction: manifest.QuickAction}}}, Markdown: markdown}
		if manifest.Icon != nil {
			icon, err := required("icon.png")
			if err != nil {
				return nil, err
			}
			icon = "data:image/png;base64," + icon
			entry.Icon = &icon
		}
		if value, exists := contents[prefix+"/LICENSE"]; exists {
			entry.LicenseText = &value
		}
		if value, exists := contents[prefix+"/UPSTREAM.md"]; exists {
			entry.Upstream = &value
		}
		invocation := "hearth-" + manifest.Name + ":" + manifest.Invocation
		if identities[entry.ID] || invocations[invocation] {
			return nil, errors.New("Duplicate bundled plugin identity.")
		}
		identities[entry.ID] = true
		invocations[invocation] = true
		catalog.entries = append(catalog.entries, entry)
	}
	return catalog, nil
}
func (catalog *BundledPluginCatalog) PluginIDs() []string {
	ids := make([]string, 0, len(catalog.entries))
	for _, entry := range catalog.entries {
		ids = append(ids, entry.ID)
	}
	return ids
}
func clonePluginDetail(value c.PluginDetail) c.PluginDetail {
	raw, _ := json.Marshal(value)
	var result c.PluginDetail
	_ = json.Unmarshal(raw, &result)
	return result
}

// List evaluates policy at call time so queued work sees its owner's latest revision.
func (catalog *BundledPluginCatalog) List(ctx context.Context, policy *PluginPolicyState) []c.PluginSummary {
	if policy == nil {
		panic("plugin catalog requires policy ownership")
	}
	disabled := policy.DisabledIDs(ctx)
	result := make([]c.PluginSummary, 0, len(catalog.entries))
	for _, entry := range catalog.entries {
		value := clonePluginDetail(entry)
		value.Enabled = !slices.Contains(disabled, value.ID)
		result = append(result, value.PluginSummary)
	}
	return result
}
func (catalog *BundledPluginCatalog) Read(ctx context.Context, policy *PluginPolicyState, id string) (*c.PluginDetail, error) {
	if policy == nil {
		panic("plugin catalog requires policy ownership")
	}
	for _, entry := range catalog.entries {
		if entry.ID == id {
			value := clonePluginDetail(entry)
			value.Enabled = !slices.Contains(policy.DisabledIDs(ctx), id)
			return &value, nil
		}
	}
	return nil, sshPromptError("PLUGIN_NOT_FOUND", "This plugin is unavailable.")
}
