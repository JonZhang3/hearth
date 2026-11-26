package contracts

import (
	"encoding/json"
	"errors"
	"slices"
	"time"
)

// WorktreeAgentSummary is the transport-neutral navigation projection. Only
// the owning Runtime may assert executionLive; persisted status cannot do so.
type WorktreeAgentSummary struct {
	Kind               string  `json:"kind"`
	ExecutionLive      *bool   `json:"executionLive,omitempty"`
	WorktreeID         string  `json:"worktreeId"`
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
func (s WorktreeAgentSummary) MarshalJSON() ([]byte, error) {
	type alias WorktreeAgentSummary
	if s.Kind == "terminal" {
		return json.Marshal(struct {
			alias
			SessionID *string `json:"sessionId"`
		}{alias(s), s.SessionID})
	}
	return json.Marshal(alias(s))
}
func (s WorktreeAgentSummary) Key() string {
	if s.Kind == "chat" {
		return "chat:" + s.ThreadID
	}
	return "terminal:" + s.WorktreeID + ":" + s.PaneID
}
func (s WorktreeAgentSummary) Validate() error {
	if s.WorktreeID == "" || s.Title == "" || !slices.Contains([]string{"idle", "connecting", "working", "waiting-input", "waiting-permission", "plan-ready", "failed", "interrupted", "done"}, s.Activity) {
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
	switch s.Kind {
	case "chat":
		if s.ThreadID == "" || s.Sequence == nil || *s.Sequence < 0 {
			return errors.New("invalid Chat summary")
		}
		if _, err := time.Parse(time.RFC3339Nano, s.SortAt); err != nil {
			return err
		}
	case "terminal":
		if s.TabID == nil || *s.TabID == "" || s.PaneID == "" || s.StatusSequence == nil || *s.StatusSequence < 0 {
			return errors.New("invalid Terminal summary")
		}
	default:
		return errors.New("invalid Agent kind")
	}
	return nil
}

type AgentNavigationSnapshot struct {
	RuntimeInstanceID string                 `json:"runtimeInstanceId"`
	Sequence          uint64                 `json:"sequence"`
	Items             []WorktreeAgentSummary `json:"items"`
}
type AgentNavigationChange struct {
	Operation    string                `json:"operation"`
	Summary      *WorktreeAgentSummary `json:"summary,omitempty"`
	Active       *bool                 `json:"active,omitempty"`
	Key          string                `json:"key,omitempty"`
	WorktreeID   string                `json:"worktreeId,omitempty"`
	Version      *int64                `json:"version,omitempty"`
	RefreshChats *bool                 `json:"refreshChats,omitempty"`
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
			if change.Key == "" || change.WorktreeID == "" {
				return nil, errors.New("incomplete Agent removal")
			}
		case "invalidate":
			if change.WorktreeID == "" || change.Version == nil || *change.Version < 0 {
				return nil, errors.New("incomplete Agent invalidation")
			}
		default:
			return nil, errors.New("unknown Agent operation")
		}
	}
	return &e, nil
}

// AgentHistoryPageSize is how many history rows one page holds. A desktop
// that merges several Worktrees' pages relies on the same size.
const AgentHistoryPageSize = 8

type AgentHistoryCursor struct {
	SortAt   string `json:"sortAt"`
	ThreadID string `json:"threadId"`
}

// MaxAgentHistoryLimit bounds the rows one history read may ask for.
const MaxAgentHistoryLimit = 200

type AgentHistoryRead struct {
	WorktreeID string              `json:"worktreeId"`
	Cursor     *AgentHistoryCursor `json:"cursor,omitempty"`
	// Limit asks for this many rows instead of AgentHistoryPageSize, as when
	// the Sidebar reloads the rows it already shows in one read.
	Limit int `json:"limit,omitempty"`
}

// Valid requires both components of a populated keyset cursor.
func (input AgentHistoryRead) Valid() bool {
	return input.WorktreeID != "" && (input.Cursor == nil || input.Cursor.SortAt != "" && input.Cursor.ThreadID != "") &&
		input.Limit >= 0 && input.Limit <= MaxAgentHistoryLimit
}

type AgentHistoryResult struct {
	AgentNavigationSnapshot
	WorktreeID string              `json:"worktreeId"`
	NextCursor *AgentHistoryCursor `json:"nextCursor"`
}
