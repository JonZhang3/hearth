package contracts

import (
	"encoding/json"
	"fmt"
	"strings"
)

// RuntimeEvent covers migrated Sidebar, SSH and Provider changed events. Other original event
// families must add their complete payload schema before enabling publishers.
type RuntimeEvent struct {
	ChatAgentUpdated *ChatAgentUpdatedEvent     `json:"-"`
	ProviderUsage    *ProviderAccountUsage      `json:"-"`
	McpChanged       *McpAuthorizationResult    `json:"-"`
	FilesChanged     *FileChangedEvent          `json:"-"`
	GitChanged       *GitChangedEvent           `json:"-"`
	ChatNavigation   *ChatNavigationEvent       `json:"-"`
	ChatUpdated      *ChatUpdatedEvent          `json:"-"`
	ChatResyncHost   string                     `json:"-"`
	CloneProgress    *ProjectCloneProgressEvent `json:"-"`
	Type             string                     `json:"type"`
	SSH              *SSHConnectionEvent        `json:"-"`
	ProviderChanged  *ProviderChangedEvent      `json:"-"`
	ScriptRun        *ScriptRun                 `json:"-"`
	// Origin names the SSH host whose Relay published the event, for observers
	// inside the desktop Runtime. It is not part of the wire format.
	Origin string `json:"-"`
}

func (e RuntimeEvent) MarshalJSON() ([]byte, error) {
	if e.Type == "provider.accountUsage.updated" {
		if e.ProviderUsage == nil {
			return nil, fmt.Errorf("Provider account usage payload missing")
		}
		return json.Marshal(struct {
			Type     string `json:"type"`
			Instance string `json:"providerInstanceId"`
			Payload  struct {
				Snapshot *ProviderAccountUsage `json:"snapshot"`
			} `json:"payload"`
		}{e.Type, e.ProviderUsage.ProviderInstanceID, struct {
			Snapshot *ProviderAccountUsage `json:"snapshot"`
		}{e.ProviderUsage}})
	}
	if e.Type == "provider.mcp.changed" && e.McpChanged != nil {
		return json.Marshal(struct {
			Type    string                  `json:"type"`
			Payload *McpAuthorizationResult `json:"payload"`
		}{e.Type, e.McpChanged})
	}
	if e.Type == "files.changed" {
		if e.FilesChanged == nil || e.FilesChanged.Type != e.Type {
			return nil, fmt.Errorf("File event payload/type mismatch")
		}
		return json.Marshal(e.FilesChanged)
	}
	if e.Type == "git.changed" {
		if e.GitChanged == nil || e.GitChanged.Type != e.Type {
			return nil, fmt.Errorf("Git event payload/type mismatch")
		}
		return json.Marshal(e.GitChanged)
	}
	if e.Type == "chat.navigation.changed" {
		if e.ChatNavigation == nil || e.ChatNavigation.Type != e.Type {
			return nil, fmt.Errorf("Agent event payload/type mismatch")
		}
		return json.Marshal(e.ChatNavigation)
	}
	if e.Type == "chat.agent.updated" && e.ChatAgentUpdated != nil {
		return json.Marshal(e.ChatAgentUpdated)
	}
	if e.Type == "chat.updated" {
		if e.ChatUpdated == nil || e.ChatUpdated.Type != e.Type {
			return nil, fmt.Errorf("Chat event payload/type mismatch")
		}
		return json.Marshal(e.ChatUpdated)
	}
	if e.Type == "chat.resync" {
		return json.Marshal(struct {
			Type string `json:"type"`
			Host string `json:"connectionProfileId"`
		}{e.Type, e.ChatResyncHost})
	}
	if e.Type == "project.clone.progress" {
		if e.CloneProgress == nil || e.CloneProgress.Type != e.Type {
			return nil, fmt.Errorf("clone progress payload/type mismatch")
		}
		return e.CloneProgress.marshal()
	}

	if e.Type == "provider.changed" {
		if e.ProviderChanged == nil || e.ProviderChanged.Type != e.Type {
			return nil, fmt.Errorf("Provider changed payload/type mismatch")
		}
		return json.Marshal(e.ProviderChanged)
	}
	if e.Type == "script.runs.changed" {
		if e.ScriptRun == nil {
			return nil, fmt.Errorf("Command run payload missing")
		}
		return json.Marshal(struct {
			Type    string     `json:"type"`
			Payload *ScriptRun `json:"payload"`
		}{e.Type, e.ScriptRun})
	}
	if strings.HasPrefix(e.Type, "ssh.") {
		if e.SSH == nil || e.SSH.Type != e.Type {
			return nil, fmt.Errorf("SSH event payload/type mismatch")
		}
		return json.Marshal(e.SSH)
	}
	return json.Marshal(struct {
		Type string `json:"type"`
	}{e.Type})
}
func ParseRuntimeEvent(data []byte) (RuntimeEvent, error) {
	o := readSchemaObject(data)
	event := RuntimeEvent{Type: o.text("type", 1, -1)}
	if event.Type == "files.changed" {
		value, err := ParseFileChangedEvent(data)
		o.accept("event", err)
		event.FilesChanged = value
	} else if event.Type == "git.changed" {
		value, err := ParseGitChangedEvent(data)
		o.accept("event", err)
		event.GitChanged = value
	} else if event.Type == "chat.navigation.changed" {
		value, err := ParseChatNavigationEvent(data)
		o.accept("event", err)
		event.ChatNavigation = value
	} else if event.Type == "chat.agent.updated" {
		var v ChatAgentUpdatedEvent
		if err := json.Unmarshal(data, &v); err != nil {
			o.fail("event", err.Error())
		}
		if v.SubscriptionID == "" || v.AgentID == "" || v.AgentID != v.Agent.ID || v.ThreadID != v.Agent.ParentThreadID || v.Sequence < v.BaseSequence {
			o.fail("event", "invalid agent event ownership")
		}
		event.ChatAgentUpdated = &v
	} else if event.Type == "chat.updated" {
		var value ChatUpdatedEvent
		if err := json.Unmarshal(data, &value); err != nil {
			o.fail("event", err.Error())
		}
		if value.ThreadID == "" || value.Thread.ID != value.ThreadID || value.Thread.WorktreeID != value.WorktreeID || value.EventID == "" || value.Sequence < 0 {
			o.fail("event", "invalid Chat event ownership")
		}
		if base := value.BaseSequence; base != nil {
			if value.WorktreeID == "" || *base < 0 || *base >= value.Sequence || value.Invalidate || value.Thread.Status != "running" || value.Thread.ArchivedAt != nil ||
				value.Agents != nil || value.SideChats != nil || value.PendingInteractions != nil || value.ActivePlan != nil {
				o.fail("event", "invalid Chat delta")
			}
			for _, row := range value.Messages {
				if row.ID == "" || row.ThreadID != value.ThreadID || row.Role != "assistant" {
					o.fail("event", "invalid Chat delta message ownership")
				}
			}
			for _, row := range value.Activities {
				if row.ID == "" || row.ThreadID != value.ThreadID || row.Kind != "tool" {
					o.fail("event", "invalid Chat delta activity ownership")
				}
			}
		}
		event.ChatUpdated = &value
	} else if event.Type == "chat.resync" {
		event.ChatResyncHost = o.text("connectionProfileId", 1, -1)
	} else if event.Type == "project.clone.progress" {
		progress, err := ParseProjectCloneProgressEvent(data)
		o.accept("event", err)
		event.CloneProgress = progress
	} else if strings.HasPrefix(event.Type, "ssh.") {
		ssh, err := ParseSSHConnectionEvent(data)
		o.accept("event", err)
		event.SSH = &ssh
	} else if event.Type == "script.runs.changed" {
		run, err := parseScriptRun(o.fields["payload"])
		o.accept("payload", err)
		event.ScriptRun = run
	} else if event.Type == "provider.changed" {
		changed, err := ParseProviderChangedEvent(data)
		o.accept("event", err)
		event.ProviderChanged = changed
	} else if event.Type == "provider.accountUsage.updated" {
		var payload struct {
			Snapshot *ProviderAccountUsage `json:"snapshot"`
		}
		if json.Unmarshal(o.fields["payload"], &payload) != nil || payload.Snapshot == nil ||
			payload.Snapshot.ProviderInstanceID != o.text("providerInstanceId", 1, -1) || payload.Snapshot.UpdatedAt.IsZero() ||
			!ProviderReportsUsage(payload.Snapshot.Provider) ||
			!strings.Contains("|fetching|ok|error|unavailable|unread|", "|"+payload.Snapshot.Status+"|") {
			o.fail("payload", "invalid Provider account usage")
		}
		event.ProviderUsage = payload.Snapshot
	} else if event.Type == "provider.mcp.changed" {
		if raw := o.fields["payload"]; len(raw) > 0 {
			var state McpAuthorizationResult
			if json.Unmarshal(raw, &state) != nil || state.ManagedID == "" ||
				!strings.Contains("|unauthorized|authorizing|authorized|configured|required|permission|client_required|client_failed|client_port_unavailable|failed|removed|ready|approval|secretMissing|variableMissing|commandMissing|invalid|", "|"+state.State+"|") ||
				(state.ThreadID != "" || state.ProviderInstanceID != "") && (state.State != "required" && state.State != "permission" && state.HearthmateID == "" || state.Name == "") ||
				state.ThreadID != "" && state.ProviderInstanceID != "" {
				o.fail("payload", "invalid MCP state")
			}
			event.McpChanged = &state
		}
	} else if event.Type != "sidebar.changed" && event.Type != "projects.changed" && event.Type != "provider.skills.changed" && event.Type != "provider.accounts.changed" && event.Type != "plugins.changed" && event.Type != "plugins.approvals.changed" && event.Type != HearthmatesChanged && event.Type != RemoteControlChanged && event.Type != HostProvidersChanged {
		o.fail("type", "unported or invalid Runtime event")
	}
	return event, o.err
}

type RuntimeEventEnvelope struct {
	Kind              string       `json:"kind"`
	RuntimeInstanceID string       `json:"runtimeInstanceId"`
	Sequence          uint64       `json:"sequence"`
	Event             RuntimeEvent `json:"event"`
}

type RuntimeEventWatermark struct {
	RuntimeInstanceID string `json:"runtimeInstanceId"`
	Sequence          uint64 `json:"sequence"`
}

// ParseRuntimeEventEnvelope validates before a consumer advances its watermark.
func ParseRuntimeEventEnvelope(data []byte) (RuntimeEventEnvelope, error) {
	o := readSchemaObject(data)
	envelope := RuntimeEventEnvelope{Kind: o.oneOf("kind", "event"), RuntimeInstanceID: o.text("runtimeInstanceId", 1, -1), Sequence: uint64(o.number("sequence", 0, 9007199254740991, true))}
	event, err := ParseRuntimeEvent(o.fields["event"])
	o.accept("event", err)
	envelope.Event = event
	return envelope, o.err
}
