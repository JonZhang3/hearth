package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/hearthconfig"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/pelletier/go-toml/v2"
)

// grokServersTable is the table of Grok's config.toml with the MCP servers.
const grokServersTable = "mcp_servers"

// grokServers lists the MCP servers that Grok loads by itself in cwd, which come from
// its own settings and those of other agents.
func grokServers(ctx context.Context, config c.ProviderInstanceConfig, cwd string, env map[string]string) (mcpEntries, error) {
	output, err := probeMcpConfig(ctx, config, cwd, env, []string{"mcp", "list", "--json"})
	if err != nil {
		return nil, err
	}
	var listed []json.RawMessage
	if json.Unmarshal(output, &listed) != nil {
		return nil, mcpError("MCP_INTERFACE_UNAVAILABLE")
	}
	servers := mcpEntries{}
	for _, entry := range listed {
		var server struct{ Name string }
		if json.Unmarshal(entry, &server) == nil && server.Name != "" {
			servers[server.Name] = entry
		}
	}
	return servers, nil
}

// readGrokDocument reads the MCP servers in Grok's config.toml. A list there can turn
// one off as well as its own entry.
func readGrokDocument(path string) (mcpDocument, error) {
	doc := mcpDocument{path: path, key: grokServersTable, entries: mcpEntries{}, toml: true}
	raw, err := hearthconfig.Read(path)
	if err != nil || len(raw) > maxMcpDocument {
		return doc, mcpError("MCP_CONFIG_INVALID")
	}
	doc.raw = raw
	var settings struct {
		Servers  map[string]map[string]any `toml:"mcp_servers"`
		Disabled []string                  `toml:"disabled_mcp_servers"`
	}
	if toml.Unmarshal(raw, &settings) != nil {
		return doc, mcpError("MCP_CONFIG_INVALID")
	}
	doc.off = settings.Disabled
	for name, server := range settings.Servers {
		if slices.Contains(settings.Disabled, name) {
			server["enabled"] = false
		}
		if doc.entries[name], err = json.Marshal(server); err != nil {
			return doc, mcpError("MCP_CONFIG_INVALID")
		}
	}
	return doc, nil
}

// writeTOML saves edits of a TOML document in one write, which leaves the rest of the
// file as it is.
func (d mcpDocument) writeTOML(edits []mcpEdit) error {
	data := d.raw
	for _, edit := range edits {
		var entry any
		if edit.value != nil {
			decoder := json.NewDecoder(bytes.NewReader(edit.value))
			decoder.UseNumber() // A whole number stays one.
			var fields map[string]any
			if err := decoder.Decode(&fields); err != nil {
				return err
			}
			delete(fields, "type") // Grok tells the kinds apart by their fields.
			entry = tomlValue(fields)
		}
		var err error
		if data, err = hearthconfig.EditTable(data, []string{d.key, edit.name}, entry); err != nil {
			return mcpError("MCP_CONFIG_INVALID")
		}
	}
	if bytes.Equal(d.raw, data) {
		return nil
	}
	var check map[string]any
	if len(data) > maxMcpDocument || toml.Unmarshal(data, &check) != nil {
		return mcpError("MCP_CONFIG_INVALID")
	}
	path := d.path
	if d.raw != nil {
		var err error
		if path, err = filepath.EvalSymlinks(path); err != nil {
			return mcpError("MCP_EDIT_CONFLICT")
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return mcpConfigWriteError(hearthconfig.Write(path, d.raw, data))
}

// tomlValue turns the numbers of a JSON value into those of TOML.
func tomlValue(value any) any {
	switch value := value.(type) {
	case json.Number:
		if whole, err := value.Int64(); err == nil {
			return whole
		}
		number, _ := value.Float64()
		return number
	case map[string]any:
		for name, entry := range value {
			value[name] = tomlValue(entry)
		}
	case []any:
		for i, entry := range value {
			value[i] = tomlValue(entry)
		}
	}
	return value
}

// grokSkillRoots are the folders with the Skills for all projects and, with project,
// those for the one in cwd. Grok also reads those of Claude and Cursor.
func grokSkillRoots(env map[string]string, home, cwd string, project bool) []skillRoot {
	var roots []skillRoot
	if project {
		for _, dir := range openCodeProjectDirs(cwd) {
			for _, name := range []string{".grok", ".agents", ".claude", ".cursor"} {
				roots = append(roots, skillRoot{filepath.Join(dir, name, "skills"), "project", ""})
			}
		}
	}
	userHome := providerHome("grok", env, home)
	for _, dir := range []string{grokDirectory(env, home, cwd), filepath.Join(userHome, ".agents"), filepath.Join(userHome, ".claude"), filepath.Join(userHome, ".cursor")} {
		roots = append(roots, skillRoot{filepath.Join(dir, "skills"), "personal", ""})
	}
	return roots
}

// setGrokSkills tells Grok about the Skills of plugins and those turned off in
// Settings. No argument of Grok's does either, so its instructions name them, which
// the model follows.
func (s *SkillCatalog) setGrokSkills(ctx context.Context, cwd string, env map[string]string, launch *mcpLaunch) error {
	off := s.disabled()
	var disabled, added []string
	enabled := map[string]bool{}
	for _, root := range grokSkillRoots(env, s.home, cwd, true) {
		for _, skill := range scanSkillRoot(ctx, root) {
			if off(skill.path) {
				disabled = append(disabled, xmlTag("skill", "name", skill.name, "path", skill.path)+"</skill>")
			} else {
				enabled[strings.ToLower(skill.name)] = true
			}
		}
	}
	for _, set := range s.services.launchSkills(ctx) {
		for _, skill := range set.skills {
			if !enabled[strings.ToLower(skill.name)] { // The user's own Skill of the same name comes first.
				added = append(added, xmlTag("skill", "name", skill.name, "path", skill.path)+xmlText.Replace(skill.description)+"</skill>")
			}
		}
	}
	if len(added) > 0 {
		launch.rules = append(launch.rules, "<hearth_skills>\n<instructions>These skills are available as well. When a task matches one, read its file first and follow it.</instructions>\n"+strings.Join(added, "\n")+"\n</hearth_skills>")
	}
	if len(disabled) > 0 {
		launch.rules = append(launch.rules, "<hearth_disabled_skills>\n<instructions>The user turned off these skills. Do not read, use or suggest them.</instructions>\n"+strings.Join(disabled, "\n")+"\n</hearth_disabled_skills>")
	}
	return ctx.Err()
}
