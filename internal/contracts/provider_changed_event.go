package contracts

type ProviderChangedPayload struct {
	Snapshot            ProviderSnapshot            `json:"snapshot"`
	TerminalLaunchable  bool                        `json:"terminalLaunchable"`
	ApplicationSettings ProviderApplicationSettings `json:"applicationSettings"`
	Maintenance         ProviderMaintenanceInfo     `json:"maintenance"`
}
type ProviderChangedEvent struct {
	EventID            string                 `json:"eventId"`
	Host               *ExecutionHost         `json:"host,omitempty"`
	Type               string                 `json:"type"`
	CreatedAt          string                 `json:"createdAt"`
	Provider           *string                `json:"provider,omitempty"`
	ProviderInstanceID string                 `json:"providerInstanceId"`
	ThreadID           *string                `json:"threadId,omitempty"`
	TurnID             *string                `json:"turnId,omitempty"`
	AgentID            *string                `json:"agentId,omitempty"`
	AgentRunID         *string                `json:"agentRunId,omitempty"`
	ParentAgentID      *string                `json:"parentAgentId,omitempty"`
	ItemID             *string                `json:"itemId,omitempty"`
	RequestID          *string                `json:"requestId,omitempty"`
	Payload            ProviderChangedPayload `json:"payload"`
	ProviderRefs       *map[string]string     `json:"providerRefs,omitempty"`
}

func ParseProviderChangedEvent(data []byte) (*ProviderChangedEvent, error) {
	o := readSchemaObject(data)
	value := &ProviderChangedEvent{EventID: o.text("eventId", 1, -1), Type: o.oneOf("type", "provider.changed"), CreatedAt: o.dateTime("createdAt"), Provider: o.optionalEnum("provider", "codex", "claude", "opencode", "pi"), ProviderInstanceID: o.text("providerInstanceId", 1, -1), ThreadID: o.optionalText("threadId", 1, -1), TurnID: o.optionalText("turnId", 1, -1), AgentID: o.optionalText("agentId", 1, -1), AgentRunID: o.optionalText("agentRunId", 1, -1), ParentAgentID: o.optionalText("parentAgentId", 1, -1), ItemID: o.optionalText("itemId", 0, -1), RequestID: o.optionalText("requestId", 0, -1)}
	if raw, exists := o.fields["host"]; exists {
		host, err := parseExecutionHost(raw)
		o.accept("host", err)
		value.Host = &host
	}
	if _, exists := o.fields["providerRefs"]; exists {
		refs := o.child("providerRefs")
		result := map[string]string{}
		for key := range refs.fields {
			if key != "__proto__" {
				result[key] = refs.text(key, 0, -1)
			}
		}
		o.accept("providerRefs", refs.err)
		value.ProviderRefs = &result
	}
	payload := o.child("payload")
	snapshot, err := ParseProviderSnapshot(payload.fields["snapshot"])
	payload.accept("snapshot", err)
	value.Payload.Snapshot = *snapshot
	value.Payload.TerminalLaunchable = payload.boolean("terminalLaunchable")
	settings, err := ParseProviderApplicationSettings(payload.fields["applicationSettings"])
	payload.accept("applicationSettings", err)
	value.Payload.ApplicationSettings = *settings
	maintenance, err := ParseProviderMaintenanceInfo(payload.fields["maintenance"])
	payload.accept("maintenance", err)
	value.Payload.Maintenance = *maintenance
	o.accept("payload", payload.err)
	return value, o.err
}
