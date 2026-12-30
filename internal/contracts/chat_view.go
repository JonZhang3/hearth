package contracts

import (
	"cmp"
	"encoding/json"
	"strings"
)

// ViewTab is the original persisted union. Concrete payloads stay typed;
// only explicit placeholders retain unknown fields for forward recovery.
type ViewTab interface {
	TabIdentity() ViewTabBase
	viewTab()
}

type ViewTabBase struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Status    string `json:"status,omitempty"`
	CreatedAt string `json:"createdAt"`
}

func (t ViewTabBase) TabIdentity() ViewTabBase { return t }
func (ViewTabBase) viewTab()                   {}

type ChatTab struct {
	ViewTabBase
	WorktreeID string `json:"worktreeId"`
	ThreadID   string `json:"threadId"`
}

// PastedTextTab edits one block of its owning Chat draft, and shows it to read
// once it was sent.
type PastedTextTab struct {
	ViewTabBase
	WorktreeID string `json:"worktreeId"`
	ThreadID   string `json:"threadId"`
	PasteID    string `json:"pasteId"`
}

// SubagentTab belongs to the parent. An empty AgentID presents its Agents.
type SubagentTab struct {
	ViewTabBase
	WorktreeID     string `json:"worktreeId"`
	ParentThreadID string `json:"parentThreadId"`
	AgentID        string `json:"agentId"`
	// Hearthmates tells which list the Tab shows or goes back to: that of the
	// Agents with a profile, or that of the others.
	Hearthmates bool `json:"hearthmates,omitempty"`
}

// SideChatTab belongs to the parent. An empty ThreadID presents its list.
type SideChatTab struct {
	ViewTabBase
	WorktreeID     string `json:"worktreeId"`
	ParentThreadID string `json:"parentThreadId"`
	ThreadID       string `json:"threadId"`
}
type SimulatorTab struct {
	ViewTabBase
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
	ViewTabBase
	WorktreeID string `json:"worktreeId"`
	// Checkout is the Worktree that has the file, if it is not the view's own but that
	// of another folder of the Project. RelativePath starts there.
	Checkout          string            `json:"checkout,omitempty"`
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
	// Checkout is the Worktree that holds the file, if a past turn changed it outside
	// its Chat's own. Path starts there.
	Checkout string `json:"checkout,omitempty"`
}
type GitDiffTab struct {
	ViewTabBase
	WorktreeID string `json:"worktreeId"`
	// Checkout is the Worktree whose changes the Tab shows, if it is not the view's own
	// but that of another repository of the Project.
	Checkout     string        `json:"checkout,omitempty"`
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
	ViewTabBase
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
type ViewBrowserState struct {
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
	ViewTabBase
	// WorktreeID names the Worktree the Terminal runs in when it is not its
	// view's, as when the draft it was opened in moved to another Worktree.
	WorktreeID   *string              `json:"worktreeId,omitempty"`
	CustomTitle  *string              `json:"customTitle"`
	ActivePaneID string               `json:"activePaneId"`
	Layout       TerminalLayoutNode   `json:"layout"`
	Panes        []TerminalPaneConfig `json:"panes"`
}

type PlaceholderTab struct {
	ViewTabBase
	Extra map[string]json.RawMessage `json:"-"`
}

func (t PlaceholderTab) MarshalJSON() ([]byte, error) {
	fields := make(map[string]json.RawMessage, len(t.Extra)+5)
	for key, value := range t.Extra {
		fields[key] = value
	}
	base, err := json.Marshal(t.ViewTabBase)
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

type ViewTabGroup struct {
	ID                string   `json:"id"`
	TabIDs            []string `json:"tabIds"`
	ActiveTabID       *string  `json:"activeTabId"`
	ActivationHistory []string `json:"activationHistory,omitzero"`
	PreviewTabID      *string  `json:"previewTabId"`
}

type ViewTabGroupLayoutNode struct {
	Kind      string                  `json:"kind"`
	GroupID   string                  `json:"groupId,omitempty"`
	Direction string                  `json:"direction,omitempty"`
	Ratio     float64                 `json:"ratio,omitempty"`
	First     *ViewTabGroupLayoutNode `json:"first,omitempty"`
	Second    *ViewTabGroupLayoutNode `json:"second,omitempty"`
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
type ViewSourceControlState struct {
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

// ViewSidebarState is one Chat view's right Sidebar: what it shows, how
// wide it is, and how its tools are arranged, independently of other Chats.
type ViewSidebarState struct {
	Visible bool `json:"visible"`
	// Width is the width of the tools and the empty launcher.
	Width int `json:"width"`
	// ContentWidth is the width of the Tabs, or nil for half of the main
	// area until the person resizes one.
	ContentWidth  *int                   `json:"contentWidth"`
	OpenTools     []string               `json:"openTools"`
	ItemOrder     []string               `json:"itemOrder"`
	ActiveTool    *string                `json:"activeTool"`
	TabIDs        []string               `json:"tabIds"`
	ActiveTabID   *string                `json:"activeTabId"`
	SourceControl ViewSourceControlState `json:"sourceControl"`
	// ExplorerExpanded lists the File explorer directories this view expanded.
	ExplorerExpanded []string `json:"explorerExpanded"`
}

const terminalViewPrefix = "terminal:"

// TerminalViewID names the view an agent Terminal session presents in, like a
// Chat's view, when chosen from the Sidebar.
func TerminalViewID(tabID string) string { return terminalViewPrefix + tabID }

// IsBlankView reports whether this is the Worktree's blank view, which holds
// its new-chat page.
func (s *ChatView) IsBlankView() bool { return s.ViewID == s.WorktreeID }

// ViewIdentity names this view for as long as it exists. Unlike ViewID it
// does not change when a blank view's new-chat page starts its first Chat
// and the view takes that Chat's ID: the view's browser storage scope is
// created with the view, unique to it, and carried through that change.
func (s *ChatView) ViewIdentity() string {
	if s.Browser.ProfileScopeID != "" {
		return s.Browser.ProfileScopeID
	}
	return s.ViewID
}

// TerminalViewTab names the Terminal Tab this view exists to show, when it is
// an agent Terminal session's view. Any other view names none.
func (s *ChatView) TerminalViewTab() (string, bool) {
	tab, ok := strings.CutPrefix(s.ViewID, terminalViewPrefix)
	if !ok {
		return "", false
	}
	return tab, true
}

// ChatView is one Chat's view of its Worktree: its Tabs, their layout
// and its right Sidebar. A Worktree has one view per Chat plus a blank view,
// whose ViewID is the Worktree ID, for its new-chat page, and one per agent
// Terminal session started from a Project's "+" menu. File Tabs are shared:
// views that show the same file use the same Tab ID, so they share its editor
// and draft. A Terminal Tab belongs to the one view that opened it and ends
// with that view.
type ChatView struct {
	SideChatOpenedAt map[string]string      `json:"sideChatOpenedAt,omitempty"`
	SchemaVersion    int                    `json:"schemaVersion"`
	WorktreeID       string                 `json:"worktreeId"`
	ViewID           string                 `json:"viewId"`
	Tabs             []ViewTab              `json:"tabs"`
	ActiveTabID      *string                `json:"activeTabId"`
	Browser          ViewBrowserState       `json:"browser"`
	Sidebar          ViewSidebarState       `json:"sidebar"`
	TabGroups        []ViewTabGroup         `json:"tabGroups"`
	MainLayout       ViewTabGroupLayoutNode `json:"mainLayout"`
	FocusedGroupID   string                 `json:"focusedGroupId"`
	UpdatedAt        string                 `json:"updatedAt"`
	// SharedTabIDs lists this view's File Tabs that another view also shows.
	// Runtime reports it on every read and never stores it; closing a shared
	// Tab only takes it out of this view. A Terminal is never shared.
	SharedTabIDs []string `json:"sharedTabIds,omitempty"`
}

// UnmarshalJSON uses the complete contract parser and only replaces the receiver
// after successful validation. Core recovery remains an explicit subsequent step.
func (s *ChatView) UnmarshalJSON(data []byte) error {
	next, err := ParseChatView(data)
	if err != nil {
		return err
	}
	*s = *next
	return nil
}

// In names the Worktree that has the file.
func (t *FileTab) In() string { return cmp.Or(t.Checkout, t.WorktreeID) }

// In names the Worktree whose changes the Tab shows. A turn's changes belong to the
// Worktree of its Chat, and each file says for itself where it is.
func (t *GitDiffTab) In() string {
	if t.Source.Kind == "chat-activity" {
		return t.WorktreeID
	}
	return cmp.Or(t.Checkout, t.WorktreeID)
}

// RunsIn names the Worktree a Terminal Tab of a view in worktree runs in.
func (t *TerminalTab) RunsIn(worktree string) string {
	if t.WorktreeID != nil {
		return *t.WorktreeID
	}
	return worktree
}
