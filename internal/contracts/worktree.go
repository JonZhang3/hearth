package contracts

import (
	"encoding/json"
	"strings"
)

// WorktreeTab is the original persisted union. Concrete payloads stay typed;
// only explicit placeholders retain unknown fields for forward recovery.
type WorktreeTab interface {
	TabIdentity() WorktreeTabBase
	worktreeTab()
}

type WorktreeTabBase struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Status    string `json:"status,omitempty"`
	CreatedAt string `json:"createdAt"`
}

func (t WorktreeTabBase) TabIdentity() WorktreeTabBase { return t }
func (WorktreeTabBase) worktreeTab()                   {}

type ChatTab struct {
	WorktreeTabBase
	WorktreeID string `json:"worktreeId"`
	ThreadID   string `json:"threadId"`
}

// PastedTextTab edits one block of its owning Chat draft.
type PastedTextTab struct {
	WorktreeTabBase
	WorktreeID string `json:"worktreeId"`
	ThreadID   string `json:"threadId"`
	PasteID    string `json:"pasteId"`
}

// SubagentTab belongs to the parent. An empty AgentID presents its Agents.
type SubagentTab struct {
	WorktreeTabBase
	WorktreeID     string `json:"worktreeId"`
	ParentThreadID string `json:"parentThreadId"`
	AgentID        string `json:"agentId"`
}

// SideChatTab belongs to the parent. An empty ThreadID presents its list.
type SideChatTab struct {
	WorktreeTabBase
	WorktreeID     string `json:"worktreeId"`
	ParentThreadID string `json:"parentThreadId"`
	ThreadID       string `json:"threadId"`
}
type SimulatorTab struct {
	WorktreeTabBase
	WorktreeID string  `json:"worktreeId"`
	ThreadID   *string `json:"threadId"`
	// DeviceID is the device the user connected this view to. Only it is
	// reconnected without asking, and only while it is still running.
	DeviceID string `json:"deviceId,omitempty"`
}

type FileDiskBaseline struct {
	Kind  string   `json:"kind"`
	Mtime *float64 `json:"mtime,omitempty"`
	Size  *int64   `json:"size,omitempty"`
	ETag  string   `json:"etag,omitempty"`
}
type FileTab struct {
	WorktreeTabBase
	WorktreeID        string            `json:"worktreeId"`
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
	WorktreeTabBase
	WorktreeID   string        `json:"worktreeId"`
	Collection   *string       `json:"collection,omitempty"`
	ExpandAll    *bool         `json:"expandAll,omitempty"`
	FocusRequest *string       `json:"focusRequest,omitempty"`
	Source       GitDiffSource `json:"source"`
}

const (
	// BrowserViewportModeDevice enables a fixed-size preview in a Browser tab.
	BrowserViewportModeDevice = "device"
	// BrowserViewportMinSize and BrowserViewportMaxSize bound both preview axes.
	BrowserViewportMinSize = 100
	BrowserViewportMaxSize = 4096
)

type BrowserViewport struct {
	Mode         string `json:"mode"`
	Width        int    `json:"width,omitempty"`
	Height       int    `json:"height,omitempty"`
	PresetID     string `json:"presetId,omitempty"`
	ScalePercent int    `json:"scalePercent,omitempty"` // Zero fits the preview to the panel.
}
type BrowserTab struct {
	WorktreeTabBase
	WorktreeID  string          `json:"worktreeId"`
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
type WorktreeBrowserState struct {
	// ProfileScopeID follows the view's storage through new-chat promotion.
	ProfileScopeID    string                    `json:"profileScopeId,omitempty"`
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
	WorktreeTabBase
	CustomTitle  *string              `json:"customTitle"`
	ActivePaneID string               `json:"activePaneId"`
	Layout       TerminalLayoutNode   `json:"layout"`
	Panes        []TerminalPaneConfig `json:"panes"`
}

type PlaceholderTab struct {
	WorktreeTabBase
	Extra map[string]json.RawMessage `json:"-"`
}

func (t PlaceholderTab) MarshalJSON() ([]byte, error) {
	fields := make(map[string]json.RawMessage, len(t.Extra)+5)
	for key, value := range t.Extra {
		fields[key] = value
	}
	base, err := json.Marshal(t.WorktreeTabBase)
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

type WorktreeTabGroup struct {
	ID                string   `json:"id"`
	TabIDs            []string `json:"tabIds"`
	ActiveTabID       *string  `json:"activeTabId"`
	ActivationHistory []string `json:"activationHistory,omitzero"`
	PreviewTabID      *string  `json:"previewTabId"`
}

type WorktreeTabGroupLayoutNode struct {
	Kind      string                      `json:"kind"`
	GroupID   string                      `json:"groupId,omitempty"`
	Direction string                      `json:"direction,omitempty"`
	Ratio     float64                     `json:"ratio,omitempty"`
	First     *WorktreeTabGroupLayoutNode `json:"first,omitempty"`
	Second    *WorktreeTabGroupLayoutNode `json:"second,omitempty"`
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
type WorktreeSourceControlState struct {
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

// WorktreeSidebarState is one Chat view's right Sidebar: what it shows, how
// wide it is, and how its tools are arranged, independently of other Chats.
type WorktreeSidebarState struct {
	Visible       bool                       `json:"visible"`
	Width         int                        `json:"width"`
	OpenTools     []string                   `json:"openTools"`
	ItemOrder     []string                   `json:"itemOrder"`
	ActiveTool    *string                    `json:"activeTool"`
	TabIDs        []string                   `json:"tabIds"`
	ActiveTabID   *string                    `json:"activeTabId"`
	SourceControl WorktreeSourceControlState `json:"sourceControl"`
	// ExplorerExpanded lists the File explorer directories this view expanded.
	ExplorerExpanded []string `json:"explorerExpanded"`
}

const terminalViewPrefix = "terminal:"

// TerminalViewID names the view an agent Terminal session presents in, like a
// Chat's view, when chosen from the Sidebar.
func TerminalViewID(tabID string) string { return terminalViewPrefix + tabID }

// IsBlankView reports whether this is the Worktree's blank view, which holds
// its new-chat page.
func (s *WorktreeSession) IsBlankView() bool { return s.ViewID == s.WorktreeID }

// ViewIdentity names this view for as long as it exists. Unlike ViewID it
// does not change when a blank view's new-chat page starts its first Chat
// and the view takes that Chat's ID: the view's browser storage scope is
// created with the view, unique to it, and carried through that change.
func (s *WorktreeSession) ViewIdentity() string {
	if s.Browser.ProfileScopeID != "" {
		return s.Browser.ProfileScopeID
	}
	return s.ViewID
}

// TerminalViewTab names the Terminal Tab this view exists to show, when it is
// an agent Terminal session's view.
func (s *WorktreeSession) TerminalViewTab() (string, bool) {
	return strings.CutPrefix(s.ViewID, terminalViewPrefix)
}

// WorktreeSession is one Chat's view of its Worktree: its Tabs, their layout
// and its right Sidebar. A Worktree has one view per Chat plus a blank view,
// whose ViewID is the Worktree ID, for its new-chat page, and one per agent
// Terminal session started from a Project's "+" menu. File Tabs are shared:
// views that show the same file use the same Tab ID, so they share its editor
// and draft. A Terminal Tab belongs to the one view that opened it and ends
// with that view.
type WorktreeSession struct {
	SideChatOpenedAt map[string]string          `json:"sideChatOpenedAt,omitempty"`
	SchemaVersion    int                        `json:"schemaVersion"`
	WorktreeID       string                     `json:"worktreeId"`
	ViewID           string                     `json:"viewId"`
	Tabs             []WorktreeTab              `json:"tabs"`
	ActiveTabID      *string                    `json:"activeTabId"`
	Browser          WorktreeBrowserState       `json:"browser"`
	Sidebar          WorktreeSidebarState       `json:"sidebar"`
	TabGroups        []WorktreeTabGroup         `json:"tabGroups"`
	MainLayout       WorktreeTabGroupLayoutNode `json:"mainLayout"`
	FocusedGroupID   string                     `json:"focusedGroupId"`
	UpdatedAt        string                     `json:"updatedAt"`
	// SharedTabIDs lists this view's File Tabs that another view also shows.
	// Runtime reports it on every read and never stores it; closing a shared
	// Tab only takes it out of this view. A Terminal is never shared.
	SharedTabIDs []string `json:"sharedTabIds,omitempty"`
}

// UnmarshalJSON uses the complete contract parser and only replaces the receiver
// after successful validation. Core recovery remains an explicit subsequent step.
func (s *WorktreeSession) UnmarshalJSON(data []byte) error {
	next, err := ParseWorktreeSession(data)
	if err != nil {
		return err
	}
	*s = *next
	return nil
}
