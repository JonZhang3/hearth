package contracts

import (
	"encoding/json"
	"errors"
	"slices"
	"time"
)

// ChatSortAtFormat is how a ChatSummary's SortAt is written: fixed-width UTC
// to the millisecond, so its text orders as its time wherever rows are
// compared as text. RFC 3339 drops trailing zeros and would not.
const ChatSortAtFormat = "2006-01-02T15:04:05.000Z"

// ChatSortAt writes an RFC 3339 time as ChatSortAtFormat, or returns it as it
// is when it does not parse.
func ChatSortAt(value string) string {
	if at, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return at.UTC().Format(ChatSortAtFormat)
	}
	return value
}

// ChatSummary is the transport-neutral navigation projection. Only
// the owning Runtime may assert executionLive; persisted status cannot do so.
type ChatSummary struct {
	Kind string `json:"kind"`
	// ChatID and ProjectID name the Chat a history row lists: a provider
	// Chat's own Thread, or an agent Terminal session's Tab.
	ChatID             string  `json:"chatId,omitempty"`
	ProjectID          string  `json:"projectId,omitempty"`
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
	// ParentThreadID is set for the Chat of a child agent. It is reported while
	// it runs, so the computer stays awake for it, but has no row of its own.
	ParentThreadID *string `json:"parentThreadId,omitempty"`
	// Archived marks a Chat that left the list for the archive.
	Archived bool `json:"archived,omitempty"`
	// Steps is how far the agent is with its to-do list, while it works on one.
	Steps             *ChatStepProgress `json:"steps,omitempty"`
	Sequence          *int64            `json:"sequence,omitempty"`
	ProviderSessionID *string           `json:"providerSessionId,omitempty"`
	PaneID            string            `json:"paneId,omitempty"`
	SessionID         *string           `json:"sessionId,omitempty"`
	StatusSequence    *int64            `json:"statusSequence,omitempty"`
	// AgentMessage is what a Terminal's agent says for its Activity: its
	// answer once done, or what it asks while it waits.
	AgentMessage string `json:"agentMessage,omitempty"`
	// AgentPanes are the Terminal's panes that run an agent, each with its
	// own state. The fields above show the one that needs the user most;
	// notifications follow each pane.
	AgentPanes []TerminalAgentPane `json:"agentPanes,omitempty"`
}

// ChatStepProgress counts the steps of an agent's to-do list.
type ChatStepProgress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

// TerminalAgentPane is the state of the agent in one pane of a Terminal.
type TerminalAgentPane struct {
	PaneID         string `json:"paneId"`
	Activity       string `json:"activity"`
	StatusSequence int64  `json:"statusSequence"`
	ProviderKind   string `json:"providerKind,omitempty"`
	AgentMessage   string `json:"agentMessage,omitempty"`
}

// MarshalJSON retains the required nullable Terminal session field while the
// Chat branch omits fields belonging to the other union member.
func (s ChatSummary) MarshalJSON() ([]byte, error) {
	type alias ChatSummary
	if s.Kind == "terminal" {
		return json.Marshal(struct {
			alias
			SessionID *string `json:"sessionId"`
		}{alias(s), s.SessionID})
	}
	return json.Marshal(alias(s))
}
func (s ChatSummary) Key() string {
	if s.Kind == "chat" {
		return "chat:" + s.ThreadID
	}
	if s.TabID != nil {
		return TerminalChatKey(*s.TabID)
	}
	return TerminalChatKey(s.ChatID)
}

// TerminalChatKey is the navigation key of the agent Terminal session whose
// Terminal Tab is tab.
func TerminalChatKey(tab string) string { return "terminal:" + tab }
func (s ChatSummary) Validate() error {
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
		if s.Steps != nil && (s.Steps.Done < 0 || s.Steps.Total < 1 || s.Steps.Done > s.Steps.Total) {
			return errors.New("invalid Chat progress")
		}
		if _, err := time.Parse(time.RFC3339Nano, s.SortAt); err != nil {
			return err
		}
	case "terminal":
		if s.TabID == nil || *s.TabID == "" || s.StatusSequence != nil && *s.StatusSequence < 0 || len(s.AgentMessage) > 16<<10 || len(s.AgentPanes) > 64 {
			return errors.New("invalid Terminal summary")
		}
		for _, pane := range s.AgentPanes {
			if pane.PaneID == "" || pane.Activity == "" || pane.StatusSequence < 0 || len(pane.AgentMessage) > 16<<10 {
				return errors.New("invalid Terminal summary")
			}
		}
	default:
		return errors.New("invalid Agent kind")
	}
	return nil
}

type ChatNavigationSnapshot struct {
	RuntimeInstanceID string        `json:"runtimeInstanceId"`
	Sequence          uint64        `json:"sequence"`
	Items             []ChatSummary `json:"items"`
}
type ChatNavigationChange struct {
	Operation    string       `json:"operation"`
	Summary      *ChatSummary `json:"summary,omitempty"`
	Active       *bool        `json:"active,omitempty"`
	Key          string       `json:"key,omitempty"`
	WorktreeID   string       `json:"worktreeId,omitempty"`
	Version      *int64       `json:"version,omitempty"`
	RefreshChats *bool        `json:"refreshChats,omitempty"`
}
type ChatNavigationEvent struct {
	Type      string                 `json:"type"`
	EventID   string                 `json:"eventId"`
	CreatedAt string                 `json:"createdAt"`
	Changes   []ChatNavigationChange `json:"changes"`
}

func ParseChatNavigationEvent(raw []byte) (*ChatNavigationEvent, error) {
	var e ChatNavigationEvent
	if err := json.Unmarshal(raw, &e); err != nil {
		return nil, err
	}
	if e.Type != "chat.navigation.changed" || e.EventID == "" || e.CreatedAt == "" || e.Changes == nil {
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

// ChatListPageSize is how many history rows one page holds. A desktop
// that merges a Project's page with its SSH Worktrees' pages relies on the
// same size.
const ChatListPageSize = 8

type ChatListCursor struct {
	SortAt string `json:"sortAt"`
	ChatID string `json:"chatId"`
}

// MaxChatListLimit bounds the rows one history read may ask for.
const MaxChatListLimit = 200

// ChatListRead reads a Project's Chats, or those of one Worktree, as an SSH
// host lists the Worktrees it runs.
type ChatListRead struct {
	ProjectID  string          `json:"projectId,omitempty"`
	WorktreeID string          `json:"worktreeId,omitempty"`
	Cursor     *ChatListCursor `json:"cursor,omitempty"`
	// Limit asks for this many rows instead of ChatListPageSize, as when
	// the Sidebar reloads the rows it already shows in one read.
	Limit int `json:"limit,omitempty"`
	// ConnectedOnly fails the read of an SSH Worktree whose host is not
	// connected, instead of connecting it. The desktop Runtime consumes it.
	ConnectedOnly bool `json:"connectedOnly,omitempty"`
}

// Valid requires both components of a populated keyset cursor.
func (input ChatListRead) Valid() bool {
	return (input.ProjectID == "") != (input.WorktreeID == "") && (input.Cursor == nil || input.Cursor.SortAt != "" && input.Cursor.ChatID != "") &&
		input.Limit >= 0 && input.Limit <= MaxChatListLimit
}

type ChatListResult struct {
	ChatNavigationSnapshot
	ProjectID  string          `json:"projectId,omitempty"`
	WorktreeID string          `json:"worktreeId,omitempty"`
	NextCursor *ChatListCursor `json:"nextCursor"`
}
