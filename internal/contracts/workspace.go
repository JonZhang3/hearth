package contracts

import (
	"encoding/json"
)

// WorkspaceTab is the original persisted union. Concrete payloads stay typed;
// only explicit placeholders retain unknown fields for forward recovery.
type WorkspaceTab interface {
	TabIdentity() WorkspaceTabBase
	workspaceTab()
}

type WorkspaceTabBase struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Status    string `json:"status,omitempty"`
	CreatedAt string `json:"createdAt"`
}

func (t WorkspaceTabBase) TabIdentity() WorkspaceTabBase { return t }
func (WorkspaceTabBase) workspaceTab()                   {}

type ChatTab struct {
	WorkspaceTabBase
	WorkspaceID string `json:"workspaceId"`
	ThreadID    string `json:"threadId"`
}
type SubagentTab struct {
	WorkspaceTabBase
	WorkspaceID    string `json:"workspaceId"`
	ParentThreadID string `json:"parentThreadId"`
	AgentID        string `json:"agentId"`
}
type SimulatorTab struct {
	WorkspaceTabBase
	WorkspaceID string  `json:"workspaceId"`
	ThreadID    *string `json:"threadId"`
}

type FileDiskBaseline struct {
	Kind  string   `json:"kind"`
	Mtime *float64 `json:"mtime,omitempty"`
	Size  *int64   `json:"size,omitempty"`
	ETag  string   `json:"etag,omitempty"`
}
type FileTab struct {
	WorkspaceTabBase
	WorkspaceID       string            `json:"workspaceId"`
	RelativePath      string            `json:"relativePath"`
	ExternalPath      *string           `json:"externalPath,omitempty"`
	ViewMode          string            `json:"viewMode"`
	DirtyDraftContent *string           `json:"dirtyDraftContent,omitempty"`
	DiskBaseline      *FileDiskBaseline `json:"diskBaseline,omitempty"`
}
type GitDiffSource struct {
	Kind         string  `json:"kind"`
	Area         string  `json:"area,omitempty"`
	Target       string  `json:"target,omitempty"`
	Commit       string  `json:"commit,omitempty"`
	ThreadID     string  `json:"threadId,omitempty"`
	ActivityID   string  `json:"activityId,omitempty"`
	TurnID       *string `json:"turnId,omitempty"`
	Path         string  `json:"path"`
	PreviousPath *string `json:"previousPath,omitempty"`
}
type GitDiffTab struct {
	WorkspaceTabBase
	WorkspaceID  string        `json:"workspaceId"`
	Collection   *string       `json:"collection,omitempty"`
	ExpandAll    *bool         `json:"expandAll,omitempty"`
	FocusRequest *string       `json:"focusRequest,omitempty"`
	Source       GitDiffSource `json:"source"`
}

type BrowserViewport struct {
	Mode   string `json:"mode"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}
type BrowserTab struct {
	WorkspaceTabBase
	WorkspaceID string          `json:"workspaceId"`
	URL         string          `json:"url"`
	ProfileID   string          `json:"profileId"`
	Viewport    BrowserViewport `json:"viewport"`
	Zoom        float64         `json:"zoom"`
	ColorScheme string          `json:"colorScheme"`
	FaviconURL  *string         `json:"faviconUrl,omitempty"`
}
type BrowserPendingReference struct {
	ID        string `json:"id"`
	URL       string `json:"url"`
	Selector  string `json:"selector"`
	TagName   string `json:"tagName"`
	Text      string `json:"text"`
	CreatedAt string `json:"createdAt"`
}
type BrowserRecentEntry struct {
	URL        string  `json:"url"`
	Title      *string `json:"title,omitempty"`
	FaviconURL *string `json:"faviconUrl,omitempty"`
}
type WorkspaceBrowserState struct {
	PendingReferences []BrowserPendingReference `json:"pendingReferences"`
	RecentEntries     []BrowserRecentEntry      `json:"recentEntries"`
}

type TerminalExecutionTarget struct {
	Kind                string `json:"kind"`
	Distro              string `json:"distro,omitempty"`
	ConnectionProfileID string `json:"connectionProfileId,omitempty"`
}
type TerminalCwd struct {
	Kind string `json:"kind"`
	Path string `json:"path,omitempty"`
}
type TerminalPaneConfig struct {
	ID                 string                  `json:"id"`
	ProviderInstanceID *string                 `json:"providerInstanceId,omitempty"`
	Target             TerminalExecutionTarget `json:"target"`
	ShellProfileID     *string                 `json:"shellProfileId,omitempty"`
	Cwd                TerminalCwd             `json:"cwd"`
	CreatedAt          string                  `json:"createdAt"`
}
type TerminalLayoutNode struct {
	Kind      string              `json:"kind"`
	PaneID    string              `json:"paneId,omitempty"`
	Direction string              `json:"direction,omitempty"`
	Ratio     float64             `json:"ratio,omitempty"`
	First     *TerminalLayoutNode `json:"first,omitempty"`
	Second    *TerminalLayoutNode `json:"second,omitempty"`
}
type TerminalTab struct {
	WorkspaceTabBase
	CustomTitle  *string              `json:"customTitle"`
	ActivePaneID string               `json:"activePaneId"`
	Layout       TerminalLayoutNode   `json:"layout"`
	Panes        []TerminalPaneConfig `json:"panes"`
}

type PlaceholderTab struct {
	WorkspaceTabBase
	Extra map[string]json.RawMessage `json:"-"`
}

func (t PlaceholderTab) MarshalJSON() ([]byte, error) {
	fields := make(map[string]json.RawMessage, len(t.Extra)+5)
	for key, value := range t.Extra {
		fields[key] = value
	}
	base, err := json.Marshal(t.WorkspaceTabBase)
	if err != nil {
		return nil, err
	}
	var known map[string]json.RawMessage
	if err = json.Unmarshal(base, &known); err != nil {
		return nil, err
	}
	for key, value := range known {
		fields[key] = value
	}
	return json.Marshal(fields)
}

type WorkspaceTabGroup struct {
	ID                string   `json:"id"`
	TabIDs            []string `json:"tabIds"`
	ActiveTabID       *string  `json:"activeTabId"`
	ActivationHistory []string `json:"activationHistory,omitempty"`
	PreviewTabID      *string  `json:"previewTabId"`
}

// MarshalJSON distinguishes legacy snapshots without activationHistory from
// snapshots whose history was explicitly emptied after closing their last tab.
func (g WorkspaceTabGroup) MarshalJSON() ([]byte, error) {
	type group WorkspaceTabGroup
	var history *[]string
	if g.ActivationHistory != nil {
		history = &g.ActivationHistory
	}
	return json.Marshal(struct {
		group
		ActivationHistory *[]string `json:"activationHistory,omitempty"`
	}{group(g), history})
}

type WorkspaceTabGroupLayoutNode struct {
	Kind      string                       `json:"kind"`
	GroupID   string                       `json:"groupId,omitempty"`
	Direction string                       `json:"direction,omitempty"`
	Ratio     float64                      `json:"ratio,omitempty"`
	First     *WorkspaceTabGroupLayoutNode `json:"first,omitempty"`
	Second    *WorkspaceTabGroupLayoutNode `json:"second,omitempty"`
}
type SourceControlSectionHeights struct {
	Commits  *int `json:"commits"`
	Branches *int `json:"branches"`
	Remotes  *int `json:"remotes"`
}
type SourceControlHistoryRefFilter struct {
	Mode string   `json:"mode"`
	Refs []string `json:"refs,omitempty"`
}
type WorkspaceSourceControlState struct {
	ViewMode                string                        `json:"viewMode"`
	HistoryViewMode         string                        `json:"historyViewMode"`
	CollapsedSections       []string                      `json:"collapsedSections"`
	CollapsedChangeAreas    []string                      `json:"collapsedChangeAreas"`
	SectionHeights          SourceControlSectionHeights   `json:"sectionHeights"`
	TargetBranch            *string                       `json:"targetBranch"`
	HistoryFollowComparison bool                          `json:"historyFollowComparison"`
	HistoryRefFilter        SourceControlHistoryRefFilter `json:"historyRefFilter"`
	CollapsedBranchPaths    []string                      `json:"collapsedBranchPaths"`
}
type WorkspaceSidebarState struct {
	Visible       bool                        `json:"visible"`
	Width         int                         `json:"width"`
	OpenTools     []string                    `json:"openTools"`
	ItemOrder     []string                    `json:"itemOrder"`
	ActiveTool    *string                     `json:"activeTool"`
	TabIDs        []string                    `json:"tabIds"`
	ActiveTabID   *string                     `json:"activeTabId"`
	SourceControl WorkspaceSourceControlState `json:"sourceControl"`
}
type WorkspaceSession struct {
	SchemaVersion  int                         `json:"schemaVersion"`
	WorkspaceID    string                      `json:"workspaceId"`
	Tabs           []WorkspaceTab              `json:"tabs"`
	ActiveTabID    *string                     `json:"activeTabId"`
	Browser        WorkspaceBrowserState       `json:"browser"`
	Sidebar        WorkspaceSidebarState       `json:"sidebar"`
	TabGroups      []WorkspaceTabGroup         `json:"tabGroups"`
	MainLayout     WorkspaceTabGroupLayoutNode `json:"mainLayout"`
	FocusedGroupID string                      `json:"focusedGroupId"`
	UpdatedAt      string                      `json:"updatedAt"`
}

// UnmarshalJSON uses the complete contract parser and only replaces the receiver
// after successful validation. Core recovery remains an explicit subsequent step.
func (s *WorkspaceSession) UnmarshalJSON(data []byte) error {
	next, err := ParseWorkspaceSession(data)
	if err != nil {
		return err
	}
	*s = *next
	return nil
}
