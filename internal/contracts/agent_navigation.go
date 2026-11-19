package contracts

import (
	"encoding/json"
	"errors"
	"slices"
	"time"
)

// WorkspaceAgentSummary is the transport-neutral navigation projection. Only
// the owning Runtime may assert executionLive; persisted status cannot do so.
type WorkspaceAgentSummary struct {
	Kind               string  `json:"kind"`
	ExecutionLive      *bool   `json:"executionLive,omitempty"`
	WorkspaceID        string  `json:"workspaceId"`
	Title              string  `json:"title"`
	ProviderKind       *string `json:"providerKind"`
	ModelID            *string `json:"modelId,omitempty"`
	ProviderInstanceID *string `json:"providerInstanceId"`
	Activity           string  `json:"activity"`
	CreatedAt          string  `json:"createdAt"`
	UpdatedAt          string  `json:"updatedAt"`
	LastResponseAt     *string `json:"lastResponseAt"`
	CompletionID       *string `json:"completionId"`
	CanArchive         *bool   `json:"canArchive,omitempty"`
	ReadOnly           bool    `json:"readOnly,omitempty"`
	SortAt             string  `json:"sortAt,omitempty"`
	TabID              *string `json:"tabId"`
	ThreadID           string  `json:"threadId,omitempty"`
	Sequence           *int64  `json:"sequence,omitempty"`
	ProviderSessionID  *string `json:"providerSessionId,omitempty"`
	PaneID             string  `json:"paneId,omitempty"`
	SessionID          *string `json:"sessionId,omitempty"`
	StatusSequence     *int64  `json:"statusSequence,omitempty"`
}

// MarshalJSON retains the required nullable Terminal session field while the
// Chat branch omits fields belonging to the other union member.
func (s WorkspaceAgentSummary) MarshalJSON() ([]byte, error) {
	type alias WorkspaceAgentSummary
	if s.Kind == "terminal" {
		return json.Marshal(struct {
			alias
			SessionID *string `json:"sessionId"`
		}{alias(s), s.SessionID})
	}
	return json.Marshal(alias(s))
}
func (s WorkspaceAgentSummary) Key() string {
	if s.Kind == "chat" {
		return "chat:" + s.ThreadID
	}
	return "terminal:" + s.WorkspaceID + ":" + s.PaneID
}
func (s WorkspaceAgentSummary) Validate() error {
	if s.WorkspaceID == "" || s.Title == "" || !slices.Contains([]string{"idle", "connecting", "working", "waiting-input", "waiting-permission", "plan-ready", "failed", "interrupted", "done"}, s.Activity) {
		return errors.New("invalid Agent ownership/activity")
	}
	timestamps := []string{s.CreatedAt, s.UpdatedAt}
	if s.LastResponseAt != nil {
		timestamps = append(timestamps, *s.LastResponseAt)
	}
	if s.CompletionID != nil && *s.CompletionID == "" {
		return errors.New("invalid Agent completion identity")
	}
	for _, v := range timestamps {
		if _, err := time.Parse(time.RFC3339Nano, v); err != nil {
			return errors.New("invalid Agent timestamp")
		}
	}
	if s.Kind == "chat" {
		if s.ThreadID == "" || s.Sequence == nil || *s.Sequence < 0 {
			return errors.New("invalid Chat summary")
		}
		if _, err := time.Parse(time.RFC3339Nano, s.SortAt); err != nil {
			return err
		}
	} else if s.Kind == "terminal" {
		if s.TabID == nil || *s.TabID == "" || s.PaneID == "" || s.StatusSequence == nil || *s.StatusSequence < 0 {
			return errors.New("invalid Terminal summary")
		}
	} else {
		return errors.New("invalid Agent kind")
	}
	return nil
}

type AgentNavigationSnapshot struct {
	RuntimeInstanceID string                  `json:"runtimeInstanceId"`
	Sequence          uint64                  `json:"sequence"`
	Items             []WorkspaceAgentSummary `json:"items"`
}
type AgentNavigationChange struct {
	Operation    string                 `json:"operation"`
	Summary      *WorkspaceAgentSummary `json:"summary,omitempty"`
	Active       *bool                  `json:"active,omitempty"`
	Key          string                 `json:"key,omitempty"`
	WorkspaceID  string                 `json:"workspaceId,omitempty"`
	Version      *int64                 `json:"version,omitempty"`
	RefreshChats *bool                  `json:"refreshChats,omitempty"`
}
type AgentNavigationEvent struct {
	Type      string                  `json:"type"`
	EventID   string                  `json:"eventId"`
	CreatedAt string                  `json:"createdAt"`
	Changes   []AgentNavigationChange `json:"changes"`
}

func ParseAgentNavigationEvent(raw []byte) (*AgentNavigationEvent, error) {
	var e AgentNavigationEvent
	if err := json.Unmarshal(raw, &e); err != nil {
		return nil, err
	}
	if e.Type != "agent.navigation.changed" || e.EventID == "" || e.CreatedAt == "" || e.Changes == nil {
		return nil, errors.New("invalid Agent event")
	}
	for _, change := range e.Changes {
		switch change.Operation {
		case "upsert":
			if change.Summary == nil || change.Active == nil {
				return nil, errors.New("incomplete Agent upsert")
			}
			if err := change.Summary.Validate(); err != nil {
				return nil, err
			}
		case "remove":
			if change.Key == "" || change.WorkspaceID == "" {
				return nil, errors.New("incomplete Agent removal")
			}
		case "invalidate":
			if change.WorkspaceID == "" || change.Version == nil || *change.Version < 0 {
				return nil, errors.New("incomplete Agent invalidation")
			}
		default:
			return nil, errors.New("unknown Agent operation")
		}
	}
	return &e, nil
}

type AgentHistoryCursor struct {
	SortAt   string `json:"sortAt"`
	ThreadID string `json:"threadId"`
}

type AgentHistoryRead struct {
	WorkspaceID string              `json:"workspaceId"`
	Cursor      *AgentHistoryCursor `json:"cursor,omitempty"`
}

// Valid requires both components of a populated keyset cursor.
func (input AgentHistoryRead) Valid() bool {
	return input.WorkspaceID != "" && (input.Cursor == nil || input.Cursor.SortAt != "" && input.Cursor.ThreadID != "")
}

type AgentHistoryResult struct {
	AgentNavigationSnapshot
	WorkspaceID string              `json:"workspaceId"`
	NextCursor  *AgentHistoryCursor `json:"nextCursor"`
}
