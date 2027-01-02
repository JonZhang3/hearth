package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/runtime/internal/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/hearthconfig"
	"github.com/google/uuid"
)

// A role can have MCP servers of its own, in the mcp.json of its folder. The file has
// the "mcpServers" group that other programs use, so the user can also write it by
// hand or get it from somebody else. Hearth gives the servers only to the agents that
// work as the role, when it starts them: nothing goes into the agents' own settings.
//
// An HTTP server is reached through Hearth's proxy, which adds the secrets. A stdio
// server is started by the agent, through RunHearthmateMcp.
const (
	hearthmateMcpFile = "mcp.json"
	// hearthmateMcpIDs begins the IDs of these servers, which are followed by that
	// of the role and the name. No server in config.toml can have such an ID.
	hearthmateMcpIDs   = "hearthmate/"
	hearthmateMcpLimit = 64
)

// hearthmateMcpRecord is what only a server of a role has.
type hearthmateMcpRecord struct {
	// Secrets are the values that the file only refers to, by hearthmateMcpSecretKey.
	Secrets map[string]string
	// Approved is the approval of the configuration that the user agreed to.
	Approved string
	// Off and Invalid tell that the file turns the server off, or has a mistake in it.
	Off, Invalid bool
}

// hearthmateMcpText is the content of a file when it was read. complete tells that what
// the secure storage has for its servers could be read too.
type hearthmateMcpText struct {
	raw      string
	complete bool
}

// hearthmateMcpEntry holds the fields of an entry that Hearth knows. It keeps others.
var hearthmateMcpEntry = []string{"type", "command", "args", "env", "cwd", "url", "headers"}

// hearthmateMcpVariable refers to an environment variable, with a value for when it
// is not set.
var hearthmateMcpVariable = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(:-[^}]*)?\}`)

// hearthmateMcpSecretKey names a secret: group is "env" or "headers".
func hearthmateMcpSecretKey(group, name string) string { return group + "/" + name }

func hearthmateMcpID(mate, name string) string { return hearthmateMcpIDs + mate + "/" + name }

// mcp is the file with the MCP servers of a role.
func (h hearthmateFolders) mcp(id string) string {
	return filepath.Join(h.directory, id, hearthmateMcpFile)
}

// hearthmateFolders are the folders of the roles. There are none on a remote host.
func (s *McpSettings) hearthmateFolders() hearthmateFolders {
	if s == nil || s.storage == nil || s.storage.providers == nil {
		return hearthmateFolders{}
	}
	return s.storage.providers.folders
}

// hearthmateRevision changes with what a launch for the role, if any, gets: its Skills
// and MCP servers, and which Skills are off.
func hearthmateRevision(skills *SkillCatalog, mcp *McpSettings, mate string) string {
	return skills.launchRevision(mate) + "~" + mcp.hearthmateRevision(mate)
}

// hearthmateRevision changes with the servers that a launch for the role, if any,
// gets. It is empty if there are none.
func (s *McpSettings) hearthmateRevision(mate string) string {
	if mate == "" || s.hearthmateFolders().directory == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	servers := s.hearthmateServers(context.Background(), mate)
	if len(servers) == 0 {
		return ""
	}
	env, hash := s.environment(), sha256.New()
	for _, record := range servers {
		config, _, _ := record.resolved(env)
		_, _ = fmt.Fprintln(hash, record.Name, mcpJSON(config), record.AuthGeneration)
	}
	return fmt.Sprintf("%x", hash.Sum(nil)[:8])
}

// approval identifies what the user agrees to: everything but the secrets.
func (record mcpManagedRecord) approval() string {
	raw, _ := json.Marshal(record.Config)
	return hearthMcpDigest(raw)
}

// needsApproval tells whether the server can do something before the agent calls a
// tool: it runs a command, or sends a variable of the user's environment away. A role
// that somebody shared must not do that unasked.
func (record mcpManagedRecord) needsApproval() bool {
	config := record.Config
	if config.Type == "stdio" || config.Bearer != "" || len(config.EnvHeads) > 0 {
		return true
	}
	return slices.ContainsFunc(slices.Collect(maps.Values(config.Headers)), hearthmateMcpVariable.MatchString)
}

// hindrance tells what keeps a server of a role from being used, if anything, and the
// name of the value that is missing.
func (s *McpSettings) hindrance(record mcpManagedRecord, env map[string]string) (state, detail string) {
	switch {
	case record.Invalid:
		return c.HearthmateMcpInvalid, ""
	case record.Off:
		return c.HearthmateMcpOff, ""
	case record.needsApproval() && record.Approved != record.approval():
		return c.HearthmateMcpApproval, ""
	}
	config, state, detail := record.resolved(env)
	if state == "" && config.Type == "stdio" {
		if _, err := providers.ResolveExecutable(config.Command, s.hearthmateDirectory(config), probeEnvironmentEntries(env)); err != nil {
			return c.HearthmateMcpCommandMissing, config.Command
		}
	}
	return state, detail
}

// resolved is the configuration with the secrets and variables in place. All headers
// are then in Headers and all variables in Env. state and name tell of a missing value.
func (record mcpManagedRecord) resolved(env map[string]string) (config c.McpConfig, state, name string) {
	config = record.Config
	missing := func(reason, value string) {
		if state == "" {
			state, name = reason, value
		}
	}
	variable := func(key string) string {
		value, ok := env[key]
		if !ok {
			missing(c.HearthmateMcpVariableMissing, key)
		}
		return value
	}
	expand := func(text string) string {
		return hearthmateMcpVariable.ReplaceAllStringFunc(text, func(match string) string {
			parts := hearthmateMcpVariable.FindStringSubmatch(match)
			if fallback, ok := strings.CutPrefix(parts[2], ":-"); ok && env[parts[1]] == "" {
				return fallback
			}
			return variable(parts[1])
		})
	}
	values := func(group string, source map[string]string) map[string]string {
		result := map[string]string{}
		for _, key := range slices.Sorted(maps.Keys(source)) {
			if source[key] != c.HearthmateMcpSecret {
				result[key] = expand(source[key])
			} else if secret, ok := record.Secrets[hearthmateMcpSecretKey(group, key)]; ok {
				result[key] = secret
			} else {
				missing(c.HearthmateMcpSecretMissing, key)
			}
		}
		return result
	}
	if config.Type == "http" {
		config.Headers = values("headers", config.Headers)
		for header, key := range config.EnvHeads {
			config.Headers[header] = variable(key)
		}
		if config.Bearer != "" {
			config.Headers["Authorization"] = "Bearer " + variable(config.Bearer)
		}
		config.EnvHeads, config.Bearer = nil, ""
		return config, state, name
	}
	config.Command, config.Cwd = expand(config.Command), expand(config.Cwd)
	config.Args = slices.Clone(config.Args)
	for i := range config.Args {
		config.Args[i] = expand(config.Args[i])
	}
	config.Env = values("env", config.Env)
	if config.EnvVars != nil {
		for _, key := range *config.EnvVars {
			config.Env[key] = variable(key)
		}
	}
	config.EnvVars = nil
	return config, state, name
}

// readHearthmate brings the servers of a role up to date with its file. It runs with
// mu held. After an error the servers known before stay, with their secrets, but must
// not be used.
func (s *McpSettings) readHearthmate(ctx context.Context, mate string) error {
	raw, err := hearthconfig.Read(s.hearthmateFolders().mcp(mate))
	if err != nil {
		return err
	}
	known := s.hearthmates[mate]
	if known.complete && known.raw == string(raw) {
		return nil
	}
	entries, err := parseHearthmateMcp(raw)
	if err != nil {
		return err
	}
	found, complete := map[string]bool{}, true
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		record := hearthmateMcpServer(mate, name, entries[name])
		found[record.ID] = true
		previous, listed := s.managed[record.ID]
		switch {
		case record.Invalid:
			// The mistake may be mended, so what is stored for it stays.
		case listed && known.complete && !previous.Invalid && mcpAuthIdentity(previous) == mcpAuthIdentity(record):
			record.OAuthClient, record.OAuth, record.OAuthChallenge = previous.OAuthClient, previous.OAuth, previous.OAuthChallenge
			record.Verified, record.AuthGeneration = previous.Verified, previous.AuthGeneration
			record.Secrets, record.Approved = previous.Secrets, previous.Approved
		default:
			s.cancelMcpAuth(record.ID)
			delete(s.authStates, record.ID)
			if s.loadManagedAuth(ctx, &record) != nil {
				complete = false // The next use tries again.
			}
		}
		s.managed[record.ID] = record
	}
	for id, record := range s.managed {
		if record.Hearthmate == mate && !found[id] {
			s.dropHearthmateServer(id)
		}
	}
	s.hearthmates[mate] = hearthmateMcpText{string(raw), complete}
	return nil
}

// dropHearthmateServer forgets a server that is no longer in the file, and ends its
// connections. Its secrets stay until ForgetHearthmates, as the file may just be
// in the middle of a change.
func (s *McpSettings) dropHearthmateServer(id string) {
	s.cancelMcpAuth(id)
	if s.proxy != nil {
		s.proxy.removeRecord(id)
	}
	delete(s.authStates, id)
	delete(s.managed, id)
	if s.authChanged != nil {
		s.authChanged(c.McpAuthorizationResult{ManagedID: id, State: "removed"})
	}
}

// parseHearthmateMcp reads the entries of an mcp.json. A missing or empty file has none.
func parseHearthmateMcp(raw []byte) (mcpEntries, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return mcpEntries{}, nil
	}
	var document struct {
		Servers mcpEntries `json:"mcpServers"`
	}
	if json.Unmarshal(raw, &document) != nil || len(document.Servers) > hearthmateMcpLimit {
		return nil, mcpError("MCP_CONFIG_INVALID")
	}
	return document.Servers, nil
}

// hearthmateMcpServer reads one entry. Its form is the one that Pi and Claude Code use.
func hearthmateMcpServer(mate, name string, entry json.RawMessage) mcpManagedRecord {
	record := mcpManagedRecord{ID: hearthmateMcpID(mate, name), Name: name, Hearthmate: mate, Revision: hearthMcpDigest(entry)}
	var fields struct{ Disabled bool }
	_ = json.Unmarshal(entry, &fields)
	record.Off = fields.Disabled || !mcpServerEnabled(entry)
	config := mcpPortableEntry(entry, "pi")
	if config == nil || !mcpNamePattern.MatchString(name) || config.Type == "http" && !hearthmateMcpAddress(config.URL) {
		record.Invalid = true
		return record
	}
	record.Config = *config
	return record
}

// hearthmateMcpAddress tells whether Hearth can reach the address. One with a variable
// in it could send the variable anywhere.
func hearthmateMcpAddress(address string) bool {
	return mcpAddressUsable(address) && !strings.Contains(address, "${")
}

// hearthmateServers are the servers of a role that an agent can get now, by name. It
// runs with mu held.
func (s *McpSettings) hearthmateServers(ctx context.Context, mate string) (usable []mcpManagedRecord) {
	if mate == "" || s.hearthmateFolders().directory == "" {
		return nil
	}
	if err := s.readHearthmate(ctx, mate); err != nil {
		log.Printf("MCP servers of Hearthmate %s: %v", mate, mcpSafeError(err))
		return nil
	}
	env := s.environment()
	for _, id := range slices.Sorted(maps.Keys(s.managed)) {
		if record := s.managed[id]; record.Hearthmate == mate {
			if state, _ := s.hindrance(record, env); state == "" {
				usable = append(usable, record)
			}
		}
	}
	return usable
}

// reviewHearthmate tells a Chat which servers its role lacks at the moment, and that
// those it was told about before can be used again.
func (s *McpSettings) reviewHearthmate(ctx context.Context, thread, mate string) {
	if mate == "" || s.hearthmateFolders().directory == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.authChanged == nil {
		return
	}
	file := c.McpAuthorizationResult{ManagedID: hearthmateMcpID(mate, ""), Name: hearthmateMcpFile, State: c.HearthmateMcpInvalid, HearthmateID: mate}
	if err := s.readHearthmate(ctx, mate); err != nil {
		s.reportHearthmateServer(thread, file)
		return
	}
	s.hearthmateServerReady(file.ManagedID)
	env := s.environment()
	for id, record := range s.managed {
		if record.Hearthmate != mate {
			continue
		}
		state, _ := s.hindrance(record, env)
		switch {
		case state == "" && s.reported[id] == c.HearthmateMcpFailed:
			// The agent still lacks it. Only a launch tells whether that is over.
		case state == "" || state == c.HearthmateMcpOff:
			s.hearthmateServerReady(id)
		default:
			s.reportHearthmateServer(thread, c.McpAuthorizationResult{ManagedID: id, Name: record.Name, State: state, HearthmateID: mate})
		}
	}
}

// reportHearthmateServer shows in a Chat that its role lacks a server. It runs with mu held.
func (s *McpSettings) reportHearthmateServer(thread string, missing c.McpAuthorizationResult) {
	missing.ThreadID = thread
	s.reported[missing.ManagedID] = missing.State
	s.authChanged(missing)
}

// hearthmateServerReady takes back what Chats were told about a server. It runs with mu
// held.
func (s *McpSettings) hearthmateServerReady(id string) {
	if s.reported[id] != "" && s.authChanged != nil {
		delete(s.reported, id)
		s.authChanged(c.McpAuthorizationResult{ManagedID: id, State: c.HearthmateMcpReady})
	}
}

// hearthmateServersLaunched tells the Chats of a launch whether it got the servers of
// its role.
func (s *McpSettings) hearthmateServersLaunched(ctx context.Context, cfg c.ProviderInstanceConfig, scope mcpLaunchScope, ok bool) {
	if cfg.Hearthmate == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.authChanged == nil || scope == (mcpLaunchScope{}) {
		return
	}
	for _, record := range s.hearthmateServers(ctx, cfg.Hearthmate) {
		if ok {
			s.hearthmateServerReady(record.ID)
			continue
		}
		failed := c.McpAuthorizationResult{ManagedID: record.ID, Name: record.Name, State: c.HearthmateMcpFailed, HearthmateID: record.Hearthmate}
		if scope.sharedProvider {
			failed.ProviderInstanceID = cfg.InstanceID
		}
		s.reportHearthmateServer(scope.threadID, failed)
	}
}

// HandleHearthmate answers the requests about the MCP servers of one role.
func (s *McpSettings) HandleHearthmate(ctx context.Context, request c.Request) (any, error) {
	var in c.HearthmateMcpRequest
	if len(request.Params) > 1<<20 || json.Unmarshal(request.Params, &in) != nil {
		return nil, mcpError("MCP_FORM_INVALID")
	}
	folders := s.hearthmateFolders()
	if folders.directory == "" || !c.ValidAgentModelID(in.ID) {
		return nil, mcpError("MCP_INTERFACE_UNAVAILABLE")
	}
	if info, err := os.Stat(filepath.Join(folders.directory, in.ID)); err != nil || !info.IsDir() {
		return nil, mcpError("MCP_INTERFACE_UNAVAILABLE")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, mcpError("MCP_INTERFACE_UNAVAILABLE")
	}
	err := s.readHearthmate(ctx, in.ID)
	if request.Method == c.HearthmateMcpListMethod {
		return s.hearthmateMcp(in.ID, err != nil), nil
	}
	if err != nil {
		return nil, mcpSafeError(err)
	}
	switch request.Method {
	case c.HearthmateMcpSaveMethod:
		err = s.saveHearthmateServer(ctx, in)
	case c.HearthmateMcpRemoveMethod:
		err = s.writeHearthmate(ctx, in.ID, func(raw []byte) ([]byte, error) {
			return patchMcpDocument(raw, false, "mcpServers", in.Name, nil)
		})
		if err == nil {
			s.discardManagedAuth(ctx, hearthmateMcpID(in.ID, in.Name))
		}
	case c.HearthmateMcpAllowMethod:
		record, ok := s.managed[hearthmateMcpID(in.ID, in.Name)]
		if !ok || record.Invalid || record.Revision != in.Revision {
			return nil, mcpError("MCP_EDIT_CONFLICT")
		}
		record.Approved = record.approval()
		err = s.saveManagedAuth(ctx, record)
	default:
		err = mcpError("MCP_INTERFACE_UNAVAILABLE")
	}
	if err != nil {
		return nil, mcpSafeError(err)
	}
	env := s.environment()
	for id, record := range s.managed {
		if record.Hearthmate == in.ID {
			if state, _ := s.hindrance(record, env); state == "" {
				s.hearthmateServerReady(id)
			}
		}
	}
	s.changed()
	return s.hearthmateMcp(in.ID, false), nil
}

// hearthmateMcp lists the servers for the page of the role.
func (s *McpSettings) hearthmateMcp(mate string, unreadable bool) c.HearthmateMcp {
	view := c.HearthmateMcp{File: s.hearthmateFolders().mcp(mate), Servers: []c.HearthmateMcpServer{}, Unreadable: unreadable}
	if unreadable {
		return view
	}
	env := s.environment()
	for _, id := range slices.Sorted(maps.Keys(s.managed)) {
		record := s.managed[id]
		if record.Hearthmate != mate {
			continue
		}
		server := c.HearthmateMcpServer{Name: record.Name, Revision: record.Revision, ManagedID: id, State: c.HearthmateMcpReady}
		if state, detail := s.hindrance(record, env); state != "" {
			server.State, server.Detail = state, detail
		}
		if !record.Invalid {
			config := record.Config
			config.Env, config.Headers = record.withoutMissing("env", config.Env), record.withoutMissing("headers", config.Headers)
			server.Config = &config
			if record.Config.Type == "http" {
				server.AuthState = s.mcpState(record)
			}
		}
		view.Servers = append(view.Servers, server)
	}
	return view
}

// withoutMissing leaves the secrets empty that this computer does not have, for the user
// to enter them.
func (record mcpManagedRecord) withoutMissing(group string, values map[string]string) map[string]string {
	values = maps.Clone(values)
	for key, value := range values {
		if _, ok := record.Secrets[hearthmateMcpSecretKey(group, key)]; value == c.HearthmateMcpSecret && !ok {
			values[key] = ""
		}
	}
	return values
}

// writeHearthmate changes the file of a role and reads it again. The file keeps its
// order and what Hearth does not know, and gets a line for each value.
func (s *McpSettings) writeHearthmate(ctx context.Context, mate string, edit func([]byte) ([]byte, error)) error {
	path, current := s.hearthmateFolders().mcp(mate), []byte(nil)
	if text := s.hearthmates[mate].raw; text != "" {
		current = []byte(text)
	}
	base := current
	if len(bytes.TrimSpace(base)) == 0 {
		base = []byte("{}")
	}
	edited, err := edit(base)
	if err != nil {
		return err
	}
	var text bytes.Buffer
	if err := json.Indent(&text, bytes.TrimSpace(edited), "", "  "); err != nil {
		return err
	}
	text.WriteByte('\n')
	if err := mcpConfigWriteError(hearthconfig.Write(path, current, text.Bytes())); err != nil {
		return err
	}
	return s.readHearthmate(ctx, mate)
}

// saveHearthmateServer adds a server or changes one. The user entered it in Hearth, so
// it needs no further approval, and its plain values go to the secure storage.
func (s *McpSettings) saveHearthmateServer(ctx context.Context, in c.HearthmateMcpRequest) error {
	name := strings.TrimSpace(in.Name)
	if in.Config == nil || !mcpNamePattern.MatchString(name) {
		return mcpError("MCP_FORM_INVALID")
	}
	config, err := decodeMcpConfig(json.RawMessage(mcpJSON(in.Config)), "")
	if err != nil {
		return err
	}
	if config.Type == "http" && !hearthmateMcpAddress(config.URL) {
		return mcpError("MCP_FORM_INVALID")
	}
	previous := s.managed[hearthmateMcpID(in.ID, in.Previous)]
	if in.Previous != "" && (previous.ID == "" || previous.Revision != in.Revision) {
		return mcpError("MCP_EDIT_CONFLICT")
	}
	count := 0
	for _, record := range s.managed {
		if record.Hearthmate != in.ID || record.ID == previous.ID {
			continue
		}
		// Pi takes names that differ only in these signs for the same.
		if count++; strings.ReplaceAll(record.Name, "-", "_") == strings.ReplaceAll(name, "-", "_") {
			return mcpError("MCP_NAME_EXISTS")
		}
	}
	if count >= hearthmateMcpLimit {
		return mcpError("MCP_LIMIT_EXCEEDED")
	}
	secrets := map[string]string{}
	// seal replaces the values that only the secure storage may have. Those that the
	// file already showed, and references to variables, stay in it.
	seal := func(group string, values, before map[string]string) error {
		for key, value := range values {
			id := hearthmateMcpSecretKey(group, key)
			switch {
			case value == c.HearthmateMcpSecret:
				secret, ok := previous.Secrets[id]
				if !ok {
					return mcpError("MCP_FORM_INVALID")
				}
				secrets[id] = secret
			case value == "" || value == before[key] || hearthmateMcpVariable.MatchString(value):
			default:
				secrets[id], values[key] = value, c.HearthmateMcpSecret
			}
		}
		return nil
	}
	if err := seal("env", config.Env, previous.Config.Env); err != nil {
		return err
	}
	if err := seal("headers", config.Headers, previous.Config.Headers); err != nil {
		return err
	}
	entry, err := s.hearthmateMcpEntryText(in, config)
	if err != nil {
		return err
	}
	record := hearthmateMcpServer(in.ID, name, entry)
	if record.Invalid {
		return mcpError("MCP_FORM_INVALID")
	}
	if record.Config.Type == previous.Config.Type && record.Config.URL == previous.Config.URL {
		record.OAuthClient, record.OAuth, record.OAuthChallenge = previous.OAuthClient, previous.OAuth, previous.OAuthChallenge
		record.Verified = previous.Verified
	}
	record.AuthGeneration = uuid.NewString()
	record.Secrets = secrets
	if record.needsApproval() {
		record.Approved = record.approval()
	}
	// The values are stored before the file refers to them, and what was there comes
	// back if the file can't be written.
	replaced, existed := s.managed[record.ID]
	if len(secrets) > 0 || record.Approved != "" || record.OAuth != nil {
		if err := s.saveManagedAuth(ctx, record); err != nil {
			return err
		}
	} else {
		s.discardManagedAuth(ctx, record.ID)
		s.managed[record.ID] = record
	}
	err = s.writeHearthmate(ctx, in.ID, func(raw []byte) ([]byte, error) {
		if in.Previous != "" && in.Previous != name {
			var err error
			if raw, err = patchMcpDocument(raw, false, "mcpServers", in.Previous, nil); err != nil {
				return nil, err
			}
		}
		return patchMcpDocument(raw, false, "mcpServers", name, entry)
	})
	if err == nil {
		if in.Previous != "" && in.Previous != name {
			s.discardManagedAuth(ctx, previous.ID)
		}
		return nil
	}
	if !existed {
		delete(s.managed, record.ID)
		s.discardManagedAuth(ctx, record.ID)
	} else if undo := s.saveManagedAuth(ctx, replaced); undo != nil {
		log.Printf("Restore the MCP server of a Hearthmate: %v", undo)
	}
	return err
}

// hearthmateMcpEntryText is the entry for config, with the fields of the one it replaces
// that Hearth does not know.
func (s *McpSettings) hearthmateMcpEntryText(in c.HearthmateMcpRequest, config c.McpConfig) (json.RawMessage, error) {
	fields := map[string]any{}
	entries, err := parseHearthmateMcp([]byte(s.hearthmates[in.ID].raw))
	if err != nil {
		return nil, err
	}
	if raw := entries[in.Previous]; raw != nil {
		_ = json.Unmarshal(raw, &fields)
	}
	for _, name := range hearthmateMcpEntry {
		delete(fields, name)
	}
	maps.Copy(fields, nativeMcpEntry(config, "pi"))
	return json.Marshal(fields)
}

// ForgetHearthmates deletes the secrets of roles whose folder is gone, and of servers
// that somebody took out of the file of one. Agents that still work with one keep what
// they have until they end.
func (s *McpSettings) ForgetHearthmates(ctx context.Context) {
	folders := s.hearthmateFolders()
	if folders.directory == "" {
		return
	}
	if _, err := os.Stat(folders.directory); err != nil && !os.IsNotExist(err) {
		return // The folder may only be out of reach.
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	ids, err := s.hearthmateAuthIDs(ctx)
	if err != nil {
		log.Printf("Look for secrets of removed Hearthmates: %v", err)
		return
	}
	for _, id := range ids {
		mate, name, _ := strings.Cut(strings.TrimPrefix(id, hearthmateMcpIDs), "/")
		if _, err := os.Stat(filepath.Join(folders.directory, mate)); err == nil {
			raw, err := hearthconfig.Read(folders.mcp(mate))
			entries, parseErr := parseHearthmateMcp(raw)
			if err != nil || parseErr != nil || raw != nil && len(raw) == 0 || entries[name] != nil {
				continue
			}
		} else if !os.IsNotExist(err) {
			continue
		}
		if s.managed[id].ID != "" {
			s.dropHearthmateServer(id)
		}
		delete(s.hearthmates, mate)
		s.discardManagedAuth(ctx, id)
	}
}

// hearthmateAuthIDs lists the servers of roles that have something in the secure storage.
func (s *McpSettings) hearthmateAuthIDs(ctx context.Context) ([]string, error) {
	s.storage.mu.Lock()
	defer s.storage.mu.Unlock()
	rows, err := s.storage.conn.QueryContext(ctx, "SELECT id FROM mcp_oauth_credentials WHERE id LIKE ?", hearthmateMcpIDs+"%")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
