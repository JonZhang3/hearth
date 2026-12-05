package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

type mcpOperation struct {
	ID     string `json:"id"`
	Group  string `json:"groupId,omitempty"`
	Remove bool   `json:"remove,omitempty"`
	// A nil directory preserves each member's value. An empty value selects the default.
	Cwd     *string           `json:"cwd,omitempty"`
	Members []c.McpEditMember `json:"members"`
	After   map[string]string `json:"after,omitempty"`
}

func (s *McpSettings) operations(ctx context.Context) ([]mcpOperation, error) {
	s.storage.mu.Lock()
	defer s.storage.mu.Unlock()
	rows, err := s.storage.conn.QueryContext(ctx, "SELECT state_json FROM mcp_edit_operations")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var operations []mcpOperation
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		// Only complete, decodable records can participate in operation recovery.
		var operation mcpOperation
		if json.Unmarshal([]byte(raw), &operation) == nil && operation.After != nil {
			operations = append(operations, operation)
		}
	}
	return operations, rows.Err()
}

func (s *McpSettings) saveOperation(ctx context.Context, operation mcpOperation, complete bool) error {
	s.storage.mu.Lock()
	defer s.storage.mu.Unlock()
	if complete {
		_, err := s.storage.conn.ExecContext(ctx, "DELETE FROM mcp_edit_operations WHERE id=?", operation.ID)
		return err
	}
	data, err := json.Marshal(operation)
	if err != nil {
		return err
	}
	_, err = s.storage.conn.ExecContext(ctx, "INSERT INTO mcp_edit_operations(id,state_json) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET state_json=excluded.state_json", operation.ID, data)
	return err
}

func (s *McpSettings) operation(ctx context.Context, id string) (mcpOperation, error) {
	s.storage.mu.Lock()
	defer s.storage.mu.Unlock()
	var raw string
	err := s.storage.conn.QueryRowContext(ctx, "SELECT state_json FROM mcp_edit_operations WHERE id=?", id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return mcpOperation{}, mcpError("MCP_EDIT_EXPIRED")
	}
	if err != nil {
		return mcpOperation{}, err
	}
	var op mcpOperation
	if err = json.Unmarshal([]byte(raw), &op); err != nil || op.After == nil || op.ID != id {
		return mcpOperation{}, mcpError("MCP_EDIT_EXPIRED")
	}
	return op, nil
}

func (s *McpSettings) editRead(ctx context.Context, in mcpSettingsInput) (c.McpEditSnapshot, error) {
	var snapshot c.McpEditSnapshot
	if in.Name == "" || len(in.Name) > 256 {
		return snapshot, mcpError("MCP_FORM_INVALID")
	}
	native, err := s.native(in.ProviderID)
	if err != nil {
		return snapshot, err
	}
	_ = s.readManaged(ctx)
	record, managed := s.managedRecord(in.ProviderID, in.Name)
	if in.ManagedID != "" && (!managed || record.ID != in.ManagedID) {
		return snapshot, mcpError("MCP_EDIT_CONFLICT")
	}
	if managed {
		return s.managedSnapshot(record)
	}
	for _, editor := range s.editors {
		for _, member := range editor.snapshot.Members {
			if member.Target == native.target && member.Name == in.Name {
				return snapshot, mcpError("MCP_EDIT_CONFLICT")
			}
		}
	}
	entries, err := native.read(ctx)
	if err != nil {
		return snapshot, err
	}
	raw := entries[in.Name]
	if raw == nil {
		return snapshot, mcpError("MCP_EDIT_CONFLICT")
	}
	var group string
	for _, item := range s.inventory(ctx, native, entries).Servers {
		if item.Name == in.Name {
			group = item.GroupID
			break
		}
	}
	snapshot = c.McpEditSnapshot{EditID: uuid.NewString(), Name: in.Name, GroupID: group,
		Members: []c.McpEditMember{mcpEditMember(native, in.Name, raw)}}
	snapshot.Config, _ = mcpPortableEntry(raw, native.config.Kind)
	if native.config.Kind == "opencode" && native.config.ServerURL != nil {
		snapshot.Config = nil
	}
	if snapshot.Config == nil {
		snapshot.ReadOnlyDetails = mcpReadOnly(raw)
	}
	var commonCwd *string
	readCwd := func(member c.McpEditMember, entry json.RawMessage) {
		if snapshot.Config == nil || snapshot.Config.Type != "stdio" || !member.SupportsCwd || entry == nil {
			return
		}
		var value struct{ Cwd string }
		if json.Unmarshal(entry, &value) != nil {
			return
		}
		if commonCwd == nil {
			commonCwd = &value.Cwd
		} else if *commonCwd != value.Cwd {
			snapshot.MixedCwd = true
		}
	}
	readCwd(snapshot.Members[0], raw)
	if group != "" {
		providers, err := s.storage.ListProviders()
		if err != nil {
			return snapshot, err
		}
		for _, provider := range providers {
			if provider.InstanceID == in.ProviderID {
				continue
			}
			other, err := s.native(provider.InstanceID)
			if err != nil {
				continue
			}
			links, err := s.associations(ctx, provider.InstanceID, other.target)
			if err != nil {
				return snapshot, err
			}
			for name, a := range links {
				if a.Group != group {
					continue
				}
				member := mcpEditMember(other, name, nil)
				values, err := other.read(ctx)
				if err != nil {
					member.Status, member.Error = "failed", "MCP_OPERATION_FAILED"
				} else if values[name] == nil || a.Fingerprint != "" && a.Fingerprint != mcpFingerprint(values[name]) {
					continue
				} else {
					member.Revision = mcpFingerprint(values[name])
					readCwd(member, values[name])
				}
				snapshot.Members = append(snapshot.Members, member)
			}
		}
	}
	if commonCwd != nil {
		snapshot.Config.Cwd = ""
		if !snapshot.MixedCwd {
			snapshot.Config.Cwd = *commonCwd
		}
	}

	ops, err := s.operations(ctx)
	if err != nil {
		return snapshot, err
	}
	for _, op := range ops {
		for _, member := range op.Members {
			if member.ProviderID == in.ProviderID && member.Target == native.target && member.Name == in.Name {
				snapshot.OperationID, snapshot.Members = op.ID, op.Members
				break
			}
		}
	}
	if len(s.editors) >= 20 {
		return snapshot, mcpError("MCP_LIMIT_EXCEEDED")
	}
	s.editors[snapshot.EditID] = mcpEditor{snapshot, time.Now().Add(30 * time.Minute)}
	return snapshot, nil
}

func mcpEditMember(native mcpNativeConfig, name string, raw json.RawMessage) c.McpEditMember {
	member := c.McpEditMember{ProviderID: native.config.InstanceID, Name: name, Target: native.target,
		DisplayName: native.config.DisplayName, Kind: native.config.Kind, Status: "pending",
		SupportsCwd: c.McpSupportsWorkingDirectory(native.config.Kind, native.config.ServerURL)}
	if raw != nil {
		member.Revision = mcpFingerprint(raw)
	}
	return member
}

func (s *McpSettings) edit(ctx context.Context, method string, in mcpSettingsInput) (any, error) {
	var operation mcpOperation
	var config c.McpConfig
	var before *c.McpConfig
	var err error
	if method == "provider.mcp.editRetry" {
		if !mcpUUID(in.OperationID) {
			return nil, mcpError("MCP_FORM_INVALID")
		}
		operation, err = s.operation(ctx, in.OperationID)
		if err != nil {
			return nil, err
		}
	} else {
		editor, ok := s.editors[in.EditID]
		if !ok {
			return nil, mcpError("MCP_EDIT_EXPIRED")
		}
		if editor.snapshot.ManagedID != "" {
			return s.editManaged(ctx, method, in, editor.snapshot)
		}
		if editor.snapshot.OperationID != "" {
			return s.edit(ctx, "provider.mcp.editRetry", mcpSettingsInput{OperationID: editor.snapshot.OperationID})
		}
		operation = mcpOperation{ID: uuid.NewString(), Group: editor.snapshot.GroupID, Members: editor.snapshot.Members,
			Remove: method == "provider.mcp.remove", After: map[string]string{}}
		before = editor.snapshot.Config
		if !operation.Remove {
			if before == nil || in.OAuthClient != nil {
				return nil, mcpError("MCP_INTERFACE_UNAVAILABLE")
			}
			config, err = decodeMcpConfig(in.Config, "")
			if err != nil {
				return nil, err
			}
			if config.Type != before.Type {
				return nil, mcpError("MCP_TRANSPORT_IMMUTABLE")
			}
			if config.Type == "stdio" && config.Cwd != before.Cwd {
				cwd := config.Cwd
				operation.Cwd = &cwd
			}
		}
		ops, err := s.operations(ctx)
		if err != nil {
			return nil, err
		}
		for _, old := range ops {
			for _, member := range old.Members {
				for _, next := range operation.Members {
					if member.Target == next.Target && member.Name == next.Name {
						return nil, mcpError("MCP_EDIT_CONFLICT")
					}
				}
			}
		}
		if err := s.saveOperation(ctx, operation, false); err != nil {
			return nil, err
		}
	}
	if !operation.Remove && config.Type == "" {
		for _, member := range operation.Members {
			revision := operation.After[mcpOperationKey(member)]
			if revision == "" {
				continue
			}
			native, err := s.native(member.ProviderID)
			if err != nil || native.target != member.Target {
				continue
			}
			entries, err := native.read(ctx)
			if err != nil || mcpFingerprint(entries[member.Name]) != revision {
				continue
			}
			recovered, _ := mcpPortableEntry(entries[member.Name], member.Kind)
			if recovered != nil {
				config = *recovered
				break
			}
		}
		if config.Type == "" {
			return nil, mcpError("MCP_EDIT_CONFLICT")
		}
	}
	result := c.McpEditResult{OperationID: operation.ID, Inventories: []c.McpInventory{}, Complete: true}
	for index := range operation.Members {
		member := &operation.Members[index]
		if member.Status == "saved" {
			continue
		}
		inventory, err := s.applyMcpEdit(ctx, operation, *member, config)
		member.Status, member.Error = "saved", ""
		if err != nil {
			member.Status, member.Error = "failed", mcpErrorCode(err)
			result.Complete = false
		} else {
			result.Inventories = append(result.Inventories, inventory)
		}
		if err := s.saveOperation(ctx, operation, false); err != nil {
			return nil, err
		}
	}
	result.Members = operation.Members
	result.Pending = !result.Complete && (operation.Remove || len(operation.After) > 0)
	if !result.Pending {
		if err := s.saveOperation(ctx, operation, true); err != nil {
			return nil, err
		}
	}
	if result.Complete || result.Pending {
		for id, editor := range s.editors {
			if id == in.EditID || editor.snapshot.OperationID == operation.ID {
				delete(s.editors, id)
			}
		}
	}
	s.changed()
	return result, nil
}

func mcpErrorCode(err error) string {
	var value *c.RuntimeError
	if errors.As(mcpSafeError(err), &value) {
		return value.Code
	}
	return "MCP_OPERATION_FAILED"
}

func mcpOperationKey(member c.McpEditMember) string {
	return member.ProviderID + "\x00" + member.Target + "\x00" + member.Name
}

func (s *McpSettings) applyMcpEdit(ctx context.Context, operation mcpOperation, member c.McpEditMember, config c.McpConfig) (c.McpInventory, error) {
	var empty c.McpInventory
	native, err := s.native(member.ProviderID)
	if err != nil || native.target != member.Target {
		return empty, mcpError("MCP_PROVIDER_MISSING")
	}
	canSetCwd := c.McpSupportsWorkingDirectory(native.config.Kind, native.config.ServerURL)
	key := mcpMemberKey{member.ProviderID, member.Target, member.Name}
	mode := "edit"
	if operation.Remove {
		mode = "remove"
	}
	completed := operation.After[mcpOperationKey(member)]
	if completed == "" {
		for _, other := range operation.Members {
			if other.Kind == member.Kind && other.Name == member.Name && other.Target == member.Target {
				completed = operation.After[mcpOperationKey(other)]
				if completed != "" {
					break
				}
			}
		}
	}
	var entries mcpEntries
	if completed != "" {
		entries, err = native.read(ctx)
		if err != nil || mcpFingerprint(entries[member.Name]) != completed {
			return empty, mcpError("MCP_EDIT_CONFLICT")
		}
	} else {
		if member.Revision == "" {
			return empty, mcpError("MCP_EDIT_CONFLICT")
		}
		if !operation.Remove {
			config.Cwd = ""
			portable, _ := json.Marshal(config)
			if config, err = decodeMcpConfig(portable, member.Kind); err != nil {
				return empty, err
			}
			if operation.Cwd != nil && canSetCwd {
				if *operation.Cwd == "" {
					config.Cwd = s.defaultWorkingDirectory()
					if err := os.MkdirAll(config.Cwd, 0755); err != nil {
						return empty, err
					}
				} else {
					config.Cwd = ExpandProviderHome(*operation.Cwd, native.home, native.home)
				}
			}
		}
		entries, err = native.mutate(ctx, member.Name, mode, member.Revision, func(raw json.RawMessage) (json.RawMessage, error) {
			if operation.Remove {
				return nil, nil
			}
			var fields map[string]any
			if json.Unmarshal(raw, &fields) != nil || fields == nil {
				return nil, mcpError("MCP_CONFIG_INVALID")
			}
			if config.Type != "stdio" || operation.Cwd != nil && canSetCwd {
				delete(fields, "cwd")
			}
			for _, field := range []string{"type", "command", "args", "env", "env_vars", "environment", "url", "headers", "http_headers", "env_http_headers", "bearer_token_env_var"} {
				delete(fields, field)
			}
			for field, value := range nativeMcpEntry(config, member.Kind) {
				fields[field] = value
			}
			return json.Marshal(fields)
		})
		if err != nil {
			return empty, err
		}
	}
	operation.After[mcpOperationKey(member)] = mcpFingerprint(entries[member.Name])
	if err := s.updateNativeMcpCopy(member.Name, member.ProviderID, func(existing map[string]any) any {
		if existing == nil || operation.Remove {
			return nil
		}
		portable, _ := mcpPortableEntry(entries[member.Name], member.Kind)
		if portable == nil {
			return existing
		}
		return hearthNativeEntry(*portable, mcpServerEnabled(entries[member.Name]))
	}); err != nil {
		return empty, err
	}
	a := mcpAssociation{}
	if !operation.Remove {
		a = mcpAssociation{operation.Group, mcpFingerprint(entries[member.Name])}
	}
	if err := s.saveAssociation(ctx, key, a); err != nil {
		return empty, mcpError("MCP_ASSOCIATION_FAILED")
	}
	delete(s.unrecorded, key)
	return s.inventory(ctx, native, entries), nil
}

func mcpReadOnly(raw json.RawMessage) string {
	var values map[string]any
	if json.Unmarshal(raw, &values) != nil || values == nil {
		return "{}"
	}
	var mask func(any) any
	mask = func(v any) any {
		switch item := v.(type) {
		case string:
			return "••••••"
		case []any:
			for i, data := range item {
				item[i] = mask(data)
			}
			return item
		case map[string]any:
			for key, data := range item {
				item[key] = mask(data)
			}
			return item
		default:
			return item
		}
	}
	for k, v := range values {
		switch k {
		case "type", "command", "cwd":
			if _, ok := v.(string); ok {
				continue
			}
		case "url":
			if addr, _ := v.(string); redactMcpURL(addr) != "" {
				values[k] = redactMcpURL(addr)
				continue
			}
		}
		values[k] = mask(v)
	}
	data, _ := json.MarshalIndent(values, "", "  ")
	return string(data)
}
