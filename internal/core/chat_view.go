package core

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

const DefaultViewSidebarWidth = 320
const MaxViewTabGroups = 4
const MaxViewLayoutDepth = 2

func stringRef(value string) *string { return &value }
func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
func firstID(ids []string) *string {
	if len(ids) == 0 {
		return nil
	}
	return stringRef(ids[0])
}
func without(ids []string, id string) []string {
	result := make([]string, 0, len(ids))
	for _, v := range ids {
		if v != id {
			result = append(result, v)
		}
	}
	return result
}
func viewTime() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

// ViewRootGroupID is stable across processes and restarts. Each view has
// its own root group, so group-keyed UI state never crosses Chats.
func ViewRootGroupID(viewID string) string { return viewID + ":root" }

// CreateBlankChatView creates a Worktree's blank view, whose ViewID is the
// Worktree ID. It creates no resource entities or running processes.
func CreateBlankChatView(worktreeID string) (*c.ChatView, error) {
	return CreateChatView(worktreeID, worktreeID, DefaultViewSidebarWidth)
}

// CreateChatView creates an empty view of a Worktree for one Chat, with
// the right Sidebar width the person last chose.
func CreateChatView(worktreeID, viewID string, sidebarWidth int) (*c.ChatView, error) {
	root := ViewRootGroupID(viewID)
	if sidebarWidth < c.MinViewSidebarWidth {
		sidebarWidth = DefaultViewSidebarWidth
	}
	s := &c.ChatView{SchemaVersion: 1, WorktreeID: worktreeID, ViewID: viewID, Tabs: []c.ViewTab{}, TabGroups: []c.ViewTabGroup{{ID: root, TabIDs: []string{}}}, MainLayout: c.ViewTabGroupLayoutNode{Kind: "leaf", GroupID: root}, FocusedGroupID: root,
		Browser: c.ViewBrowserState{ProfileScopeID: uuid.NewString(), PendingReferences: []c.BrowserPendingReference{}, RecentEntries: []c.BrowserRecentEntry{}},
		Sidebar: c.ViewSidebarState{Width: sidebarWidth, OpenTools: []string{}, ItemOrder: []string{}, TabIDs: []string{}, ExplorerExpanded: []string{}, SourceControl: c.ViewSourceControlState{ViewMode: "tree", HistoryViewMode: "tree", CollapsedSections: []string{"commits", "branches", "remotes"}, CollapsedChangeAreas: []string{}, HistoryFollowComparison: true, HistoryRefFilter: c.SourceControlHistoryRefFilter{Mode: "auto"}, CollapsedBranchPaths: []string{}}}}
	return finishView(s)
}

// fileTabNamespace derives File Tab IDs; see FileTabID.
var fileTabNamespace = uuid.MustParse("6f3b7c2e-1f0a-5d7e-9c41-2b8e4a9d0c13")

// FileTabID names a Worktree file's Tab the same way in every view, so views
// that open the same file share one editor and one unsaved draft.
func FileTabID(worktreeID, relativePath string) string {
	return uuid.NewSHA1(fileTabNamespace, []byte(worktreeID+"\x00"+relativePath)).String()
}

func cloneView(s *c.ChatView) *c.ChatView {
	next := *s
	next.Tabs = slices.Clone(s.Tabs)
	next.TabGroups = slices.Clone(s.TabGroups)
	for i := range next.TabGroups {
		next.TabGroups[i].TabIDs = slices.Clone(s.TabGroups[i].TabIDs)
		next.TabGroups[i].ActivationHistory = slices.Clone(s.TabGroups[i].ActivationHistory)
	}
	next.Sidebar.TabIDs = slices.Clone(s.Sidebar.TabIDs)
	next.Sidebar.ItemOrder = slices.Clone(s.Sidebar.ItemOrder)
	next.Sidebar.OpenTools = slices.Clone(s.Sidebar.OpenTools)
	next.Sidebar.ExplorerExpanded = slices.Clone(s.Sidebar.ExplorerExpanded)
	return &next
}

// normalizeViewSidebar is the original schema's post-parse transform. It
// keeps tools and documents in one ordering while retaining separate ownership.
func normalizeViewSidebar(s *c.ViewSidebarState) {
	c.NormalizeViewSidebar(s)
}

func finishView(s *c.ChatView) (*c.ChatView, error) {
	s.UpdatedAt = viewTime()
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return c.ParseChatView(raw)
}

func CollectViewTabGroupIDs(node c.ViewTabGroupLayoutNode) []string {
	if node.Kind == "leaf" {
		return []string{node.GroupID}
	}
	if node.First == nil || node.Second == nil {
		return nil
	}
	return append(CollectViewTabGroupIDs(*node.First), CollectViewTabGroupIDs(*node.Second)...)
}
func ViewLayoutDepth(node c.ViewTabGroupLayoutNode) int {
	if node.Kind == "leaf" {
		return 0
	}
	if node.First == nil || node.Second == nil {
		return MaxViewLayoutDepth + 1
	}
	return 1 + max(ViewLayoutDepth(*node.First), ViewLayoutDepth(*node.Second))
}
func replaceViewLeaf(node c.ViewTabGroupLayoutNode, id string, replacement c.ViewTabGroupLayoutNode) c.ViewTabGroupLayoutNode {
	if node.Kind == "leaf" {
		if node.GroupID == id {
			return replacement
		}
		return node
	}
	first, second := replaceViewLeaf(*node.First, id, replacement), replaceViewLeaf(*node.Second, id, replacement)
	node.First, node.Second = &first, &second
	return node
}
func removeViewLeaf(node c.ViewTabGroupLayoutNode, id string) *c.ViewTabGroupLayoutNode {
	if node.Kind == "leaf" {
		if node.GroupID == id {
			return nil
		}
		return &node
	}
	first, second := removeViewLeaf(*node.First, id), removeViewLeaf(*node.Second, id)
	if first == nil {
		return second
	}
	if second == nil {
		return first
	}
	node.First, node.Second = first, second
	return &node
}
func groupIndex(s *c.ChatView, id string) int {
	return slices.IndexFunc(s.TabGroups, func(g c.ViewTabGroup) bool { return g.ID == id })
}
func tabIndex(s *c.ChatView, id string) int {
	return slices.IndexFunc(s.Tabs, func(t c.ViewTab) bool { return t.TabIdentity().ID == id })
}

// HasViewTab reports whether a view holds the Tab.
func HasViewTab(s *c.ChatView, id string) bool { return s != nil && tabIndex(s, id) >= 0 }
func activationHistory(group c.ViewTabGroup, ids []string, active *string) []string {
	result := []string{}
	for _, id := range append([]string{stringValue(active), stringValue(group.ActiveTabID)}, group.ActivationHistory...) {
		if id != "" && slices.Contains(ids, id) && !slices.Contains(result, id) {
			result = append(result, id)
		}
	}
	return result
}
func CanPlaceViewTabInSidebar(tab c.ViewTab) bool {
	return c.SupportsViewSidebar(tab)
}
func CanPreviewViewTab(tab c.ViewTab) bool {
	b := tab.TabIdentity()
	return b.Status == "ready" && slices.Contains([]string{"file", "chat", "git-diff", "subagent"}, b.Kind)
}

// InsertViewTab is called after resource creation succeeds. Empty groupID
// uses the focused main group; an existing identity is never duplicated.
func InsertViewTab(s *c.ChatView, tab c.ViewTab, groupID string) (*c.ChatView, error) {
	if groupID == "" {
		groupID = s.FocusedGroupID
	}
	id := tab.TabIdentity().ID
	i := groupIndex(s, groupID)
	if tabIndex(s, id) >= 0 || i < 0 {
		return s, nil
	}
	n := cloneView(s)
	g := &n.TabGroups[i]
	g.TabIDs = append(g.TabIDs, id)
	g.ActivationHistory = activationHistory(*g, g.TabIDs, stringRef(id))
	g.ActiveTabID = stringRef(id)
	n.Tabs = append(n.Tabs, tab)
	n.ActiveTabID = stringRef(id)
	n.FocusedGroupID = groupID
	return finishView(n)
}

// InsertViewSidebarTab opens a new resource without changing the main group.
func InsertViewSidebarTab(s *c.ChatView, tab c.ViewTab) (*c.ChatView, error) {
	id := tab.TabIdentity().ID
	if !CanPlaceViewTabInSidebar(tab) || tabIndex(s, id) >= 0 {
		return s, nil
	}
	n := cloneView(s)
	n.Tabs = append(n.Tabs, tab)
	n.Sidebar.TabIDs = append(n.Sidebar.TabIDs, id)
	n.Sidebar.ItemOrder = append(n.Sidebar.ItemOrder, id)
	n.Sidebar.Visible = true
	n.Sidebar.ActiveTabID = stringRef(id)
	n.ActiveTabID = stringRef(id)
	return finishView(n)
}

// OpenViewSidebarTab shows a resource beside the main group: a new one opens in
// the Sidebar, and one the view already holds moves there.
func OpenViewSidebarTab(s *c.ChatView, tab c.ViewTab) (*c.ChatView, error) {
	id := tab.TabIdentity().ID
	if tabIndex(s, id) < 0 {
		return InsertViewSidebarTab(s, tab)
	}
	if !slices.Contains(s.Sidebar.TabIDs, id) {
		return MoveViewTab(s, id, ViewTabMoveTarget{Kind: "sidebar"})
	}
	return ActivateViewTab(s, id)
}

// InsertViewTabBeside opens a new resource right after the Tab that opened it,
// in the same main group or Sidebar. A background Tab leaves the current
// selection alone.
func InsertViewTabBeside(s *c.ChatView, tab c.ViewTab, openerID string, background bool) (*c.ChatView, error) {
	id := tab.TabIdentity().ID
	if tabIndex(s, id) >= 0 {
		return s, nil
	}
	i := slices.IndexFunc(s.TabGroups, func(g c.ViewTabGroup) bool { return slices.Contains(g.TabIDs, openerID) })
	at := slices.Index(s.Sidebar.TabIDs, openerID)
	if i < 0 && (at < 0 || !CanPlaceViewTabInSidebar(tab)) {
		return s, nil
	}
	n := cloneView(s)
	n.Tabs = append(n.Tabs, tab)
	if i >= 0 {
		g := &n.TabGroups[i]
		g.TabIDs = slices.Insert(g.TabIDs, slices.Index(g.TabIDs, openerID)+1, id)
		if background {
			g.ActivationHistory = append(activationHistory(*g, g.TabIDs, nil), id)
		} else {
			g.ActivationHistory = activationHistory(*g, g.TabIDs, stringRef(id))
			g.ActiveTabID, n.ActiveTabID, n.FocusedGroupID = stringRef(id), stringRef(id), g.ID
		}
		return finishView(n)
	}
	n.Sidebar.TabIDs = slices.Insert(n.Sidebar.TabIDs, at+1, id)
	order := slices.Index(n.Sidebar.ItemOrder, openerID)
	if order < 0 {
		order = len(n.Sidebar.ItemOrder) - 1
	}
	n.Sidebar.ItemOrder = slices.Insert(n.Sidebar.ItemOrder, order+1, id)
	if !background {
		n.Sidebar.Visible = true
		n.Sidebar.ActiveTabID, n.ActiveTabID = stringRef(id), stringRef(id)
	}
	return finishView(n)
}

// InsertViewPreviewTab replaces only the group's explicit preview. Dirty
// draft protection/promotion remains in the caller before requesting replacement.
func InsertViewPreviewTab(s *c.ChatView, tab c.ViewTab, groupID string) (*c.ChatView, error) {
	if groupID == "" {
		groupID = s.FocusedGroupID
	}
	i := groupIndex(s, groupID)
	id := tab.TabIdentity().ID
	if !CanPreviewViewTab(tab) || tabIndex(s, id) >= 0 || i < 0 {
		return s, nil
	}
	n := cloneView(s)
	g := &n.TabGroups[i]
	replaced := stringValue(g.PreviewTabID)
	index := slices.Index(g.TabIDs, replaced)
	if index >= 0 {
		g.TabIDs[index] = id
	} else {
		g.TabIDs = append(g.TabIDs, id)
	}
	n.Tabs = slices.DeleteFunc(n.Tabs, func(t c.ViewTab) bool { return t.TabIdentity().ID == replaced })
	n.Tabs = append(n.Tabs, tab)
	g.ActivationHistory = activationHistory(*g, g.TabIDs, stringRef(id))
	g.ActiveTabID, g.PreviewTabID = stringRef(id), stringRef(id)
	n.ActiveTabID, n.FocusedGroupID = stringRef(id), groupID
	return finishView(n)
}
func PinViewTab(s *c.ChatView, id string) (*c.ChatView, error) {
	if !slices.ContainsFunc(s.TabGroups, func(g c.ViewTabGroup) bool { return g.PreviewTabID != nil && *g.PreviewTabID == id }) {
		return s, nil
	}
	n := cloneView(s)
	for i := range n.TabGroups {
		if n.TabGroups[i].PreviewTabID != nil && *n.TabGroups[i].PreviewTabID == id {
			n.TabGroups[i].PreviewTabID = nil
		}
	}
	return finishView(n)
}

// RemoveViewTab changes placement only, after the application
// has accepted all dirty/process guards. It never disposes resources itself.
func RemoveViewTab(s *c.ChatView, id string) (*c.ChatView, error) {
	if tabIndex(s, id) < 0 {
		return nil, nil
	}
	n := cloneView(s)
	for i := range n.TabGroups {
		g := &n.TabGroups[i]
		g.TabIDs = without(g.TabIDs, id)
		g.ActivationHistory = activationHistory(*g, g.TabIDs, g.ActiveTabID)
		if stringValue(g.ActiveTabID) == id || !slices.Contains(g.TabIDs, stringValue(g.ActiveTabID)) {
			g.ActiveTabID = firstID(g.ActivationHistory)
			if g.ActiveTabID == nil {
				g.ActiveTabID = firstID(g.TabIDs)
			}
		}
		if stringValue(g.PreviewTabID) == id {
			g.PreviewTabID = nil
		}
	}
	for _, g := range slices.Clone(n.TabGroups) {
		if len(n.TabGroups) <= 1 {
			break
		}
		if len(g.TabIDs) == 0 {
			collapseViewGroup(n, g.ID)
		}
	}
	n.Sidebar.TabIDs = without(n.Sidebar.TabIDs, id)
	order := without(s.Sidebar.ItemOrder, id)
	index := slices.Index(s.Sidebar.ItemOrder, id)
	neighbor := sidebarNeighbor(order, index)
	if stringValue(s.Sidebar.ActiveTabID) == id {
		n.Sidebar.ActiveTool = nil
		n.Sidebar.ActiveTabID = nil
		if slices.Contains(s.Sidebar.OpenTools, neighbor) {
			n.Sidebar.ActiveTool = stringRef(neighbor)
		}
		if slices.Contains(n.Sidebar.TabIDs, neighbor) {
			n.Sidebar.ActiveTabID = stringRef(neighbor)
		}
	}
	if stringValue(s.ActiveTabID) == id {
		n.ActiveTabID = nil
		if i := groupIndex(n, n.FocusedGroupID); i >= 0 {
			n.ActiveTabID = n.TabGroups[i].ActiveTabID
		}
		if n.ActiveTabID == nil {
			n.ActiveTabID = firstID(n.Sidebar.TabIDs)
		}
	}
	n.Tabs = slices.DeleteFunc(n.Tabs, func(t c.ViewTab) bool { return t.TabIdentity().ID == id })
	hideEmptiedSidebar(s, n)
	return finishView(n)
}
func collapseViewGroup(s *c.ChatView, id string) {
	s.TabGroups = slices.DeleteFunc(s.TabGroups, func(g c.ViewTabGroup) bool { return g.ID == id })
	if layout := removeViewLeaf(s.MainLayout, id); layout != nil {
		s.MainLayout = *layout
	}
	if s.FocusedGroupID == id {
		s.FocusedGroupID = s.TabGroups[0].ID
	}
}
func sidebarNeighbor(ids []string, index int) string {
	if index >= 0 && index < len(ids) {
		return ids[index]
	}
	if index > 0 && index-1 < len(ids) {
		return ids[index-1]
	}
	return ""
}

type ViewTabMoveTarget struct {
	Kind, GroupID, Direction, GroupIDHint string
	Index                                 *int
}

func insertionIndex(index *int, length int) int {
	if index == nil {
		return length
	}
	return max(0, min(length, *index))
}

// MoveViewTab preserves resource identity and enforces the original four
// groups/two split levels, including moves out of a group that becomes empty.
func MoveViewTab(s *c.ChatView, id string, target ViewTabMoveTarget) (*c.ChatView, error) {
	ti := tabIndex(s, id)
	if ti < 0 {
		return s, nil
	}
	if !slices.Contains([]string{"sidebar", "group", "split"}, target.Kind) {
		return nil, fmt.Errorf("invalid worktree move target")
	}
	if target.Kind == "sidebar" && !CanPlaceViewTabInSidebar(s.Tabs[ti]) {
		return s, nil
	}
	source := slices.IndexFunc(s.TabGroups, func(g c.ViewTabGroup) bool { return slices.Contains(g.TabIDs, id) })
	if source < 0 && !slices.Contains(s.Sidebar.TabIDs, id) {
		return s, nil
	}
	n := cloneView(s)
	for i := range n.TabGroups {
		g := &n.TabGroups[i]
		g.TabIDs = without(g.TabIDs, id)
		g.ActivationHistory = activationHistory(*g, g.TabIDs, g.ActiveTabID)
		if stringValue(g.PreviewTabID) == id {
			g.PreviewTabID = nil
		}
	}
	n.Sidebar.TabIDs = without(n.Sidebar.TabIDs, id)
	switch target.Kind {
	case "sidebar":
		n.Sidebar.TabIDs = slices.Insert(n.Sidebar.TabIDs, insertionIndex(target.Index, len(n.Sidebar.TabIDs)), id)
	case "group":
		i := groupIndex(n, target.GroupID)
		if i < 0 {
			return s, nil
		}
		g := &n.TabGroups[i]
		g.TabIDs = slices.Insert(g.TabIDs, insertionIndex(target.Index, len(g.TabIDs)), id)
		g.ActivationHistory = activationHistory(*g, g.TabIDs, stringRef(id))
		g.ActiveTabID = stringRef(id)
		n.FocusedGroupID = g.ID
	case "split":
		i := groupIndex(n, target.GroupID)
		if i < 0 || groupIndex(n, target.GroupIDHint) >= 0 || len(n.TabGroups) >= 4 {
			return s, nil
		}
		if source >= 0 && s.TabGroups[source].ID == target.GroupID && len(s.TabGroups[source].TabIDs) == 1 {
			return s, nil
		}
		if target.GroupIDHint == "" || !slices.Contains([]string{"left", "right", "up", "down"}, target.Direction) {
			return nil, fmt.Errorf("invalid worktree split target")
		}
		newGroup := c.ViewTabGroup{ID: target.GroupIDHint, TabIDs: []string{id}, ActiveTabID: stringRef(id), ActivationHistory: []string{id}}
		first, second := c.ViewTabGroupLayoutNode{Kind: "leaf", GroupID: target.GroupID}, c.ViewTabGroupLayoutNode{Kind: "leaf", GroupID: newGroup.ID}
		if target.Direction == "left" || target.Direction == "up" {
			first, second = second, first
		}
		direction := "vertical"
		if target.Direction == "left" || target.Direction == "right" {
			direction = "horizontal"
		}
		layout := replaceViewLeaf(n.MainLayout, target.GroupID, c.ViewTabGroupLayoutNode{Kind: "split", Direction: direction, Ratio: .5, First: &first, Second: &second})
		if ViewLayoutDepth(layout) > 2 {
			return s, nil
		}
		n.MainLayout = layout
		n.TabGroups = append(n.TabGroups, newGroup)
		n.FocusedGroupID = newGroup.ID
	}
	for i := range n.TabGroups {
		g := &n.TabGroups[i]
		if !slices.Contains(g.TabIDs, stringValue(g.ActiveTabID)) {
			g.ActiveTabID = firstID(g.ActivationHistory)
			if g.ActiveTabID == nil {
				g.ActiveTabID = firstID(g.TabIDs)
			}
		}
	}
	if source >= 0 {
		sourceID := s.TabGroups[source].ID
		i := groupIndex(n, sourceID)
		if i >= 0 && len(n.TabGroups[i].TabIDs) == 0 && len(n.TabGroups) > 1 {
			collapseViewGroup(n, sourceID)
		}
	}
	if target.Kind == "sidebar" {
		n.ActiveTabID = stringRef(id)
		n.Sidebar.Visible = true
		n.Sidebar.ActiveTabID = stringRef(id)
	} else {
		n.ActiveTabID = n.TabGroups[groupIndex(n, n.FocusedGroupID)].ActiveTabID
		if !slices.Contains(n.Sidebar.TabIDs, stringValue(n.Sidebar.ActiveTabID)) {
			n.Sidebar.ActiveTabID = nil
		}
	}
	n.Sidebar.ItemOrder = without(n.Sidebar.ItemOrder, id)
	if target.Kind == "sidebar" {
		index := len(n.Sidebar.ItemOrder)
		at := slices.Index(n.Sidebar.TabIDs, id)
		if at+1 < len(n.Sidebar.TabIDs) {
			if next := slices.Index(n.Sidebar.ItemOrder, n.Sidebar.TabIDs[at+1]); next >= 0 {
				index = next
			}
		}
		n.Sidebar.ItemOrder = slices.Insert(n.Sidebar.ItemOrder, index, id)
	}
	hideEmptiedSidebar(s, n)
	return finishView(n)
}

// hideEmptiedSidebar hides the Sidebar when the change took away its last
// tool or Tab. A Sidebar shown while already empty keeps its launcher.
func hideEmptiedSidebar(before, after *c.ChatView) {
	if len(before.Sidebar.OpenTools)+len(before.Sidebar.TabIDs) > 0 && len(after.Sidebar.OpenTools)+len(after.Sidebar.TabIDs) == 0 {
		after.Sidebar.Visible = false
	}
}

func validOrder(current, ordered []string) bool {
	if len(current) != len(ordered) {
		return false
	}
	seen := map[string]bool{}
	for _, id := range ordered {
		if seen[id] || !slices.Contains(current, id) {
			return false
		}
		seen[id] = true
	}
	return true
}
func ReorderViewGroupTabs(s *c.ChatView, groupID string, ids []string, movedID string) (*c.ChatView, error) {
	i := groupIndex(s, groupID)
	if i < 0 || !validOrder(s.TabGroups[i].TabIDs, ids) {
		return s, nil
	}
	n := cloneView(s)
	g := &n.TabGroups[i]
	g.TabIDs = slices.Clone(ids)
	if g.PreviewTabID != nil && *g.PreviewTabID == movedID {
		g.PreviewTabID = nil
	}
	return finishView(n)
}
func ReorderViewSidebarTabs(s *c.ChatView, ids []string) (*c.ChatView, error) {
	sidebar := s.Sidebar
	normalizeViewSidebar(&sidebar)
	current := sidebar.ItemOrder
	order := slices.Clone(ids)
	contentOnly := len(ids) == len(s.Sidebar.TabIDs)
	for _, id := range ids {
		if !slices.Contains(s.Sidebar.TabIDs, id) {
			contentOnly = false
			break
		}
	}
	if contentOnly {
		order = slices.Clone(current)
		next := 0
		for i, id := range order {
			if slices.Contains(s.Sidebar.TabIDs, id) {
				order[i] = ids[next]
				next++
			}
		}
	}
	if !validOrder(current, order) || slices.Equal(current, order) {
		return s, nil
	}
	n := cloneView(s)
	n.Sidebar.ItemOrder = order
	return finishView(n)
}
func ActivateViewTab(s *c.ChatView, id string) (*c.ChatView, error) {
	i := slices.IndexFunc(s.TabGroups, func(g c.ViewTabGroup) bool { return slices.Contains(g.TabIDs, id) })
	if i < 0 && !slices.Contains(s.Sidebar.TabIDs, id) {
		return s, nil
	}
	n := cloneView(s)
	n.ActiveTabID = stringRef(id)
	if i >= 0 {
		g := &n.TabGroups[i]
		g.ActivationHistory = activationHistory(*g, g.TabIDs, stringRef(id))
		g.ActiveTabID = stringRef(id)
		n.FocusedGroupID = g.ID
	} else {
		n.Sidebar.ActiveTabID = stringRef(id)
		n.Sidebar.Visible = true
	}
	return finishView(n)
}

// RevealViewSidebarTab opens a hidden right Sidebar on one of its tabs.
// A visible Sidebar keeps what the user is looking at, and the view's focused
// tab never moves.
func RevealViewSidebarTab(s *c.ChatView, id string) (*c.ChatView, error) {
	if s.Sidebar.Visible || !slices.Contains(s.Sidebar.TabIDs, id) {
		return s, nil
	}
	n := cloneView(s)
	n.Sidebar.ActiveTabID = stringRef(id)
	n.Sidebar.Visible = true
	return finishView(n)
}

// ResizeViewSidebar keeps the width chosen for the right Sidebar's Tabs, or
// for its tools and launcher.
func ResizeViewSidebar(s *c.ChatView, content bool, width int) (*c.ChatView, error) {
	n := cloneView(s)
	if content {
		n.Sidebar.ContentWidth = &width
	} else {
		n.Sidebar.Width = width
	}
	return finishView(n)
}
func OpenViewSidebarTool(s *c.ChatView, tool string) (*c.ChatView, error) {
	if tool != "file-explorer" && tool != "source-control" {
		return nil, fmt.Errorf("invalid sidebar tool")
	}
	n := cloneView(s)
	if !slices.Contains(n.Sidebar.OpenTools, tool) {
		n.Sidebar.OpenTools = append(n.Sidebar.OpenTools, tool)
	}
	n.Sidebar.ActiveTool = stringRef(tool)
	n.Sidebar.ActiveTabID = nil
	n.Sidebar.Visible = true
	return finishView(n)
}
func CloseViewSidebarTool(s *c.ChatView, tool string) (*c.ChatView, error) {
	index := slices.Index(s.Sidebar.ItemOrder, tool)
	if index < 0 {
		return s, nil
	}
	n := cloneView(s)
	n.Sidebar.OpenTools = without(n.Sidebar.OpenTools, tool)
	if s.Sidebar.ActiveTabID == nil && stringValue(s.Sidebar.ActiveTool) == tool {
		neighbor := sidebarNeighbor(without(s.Sidebar.ItemOrder, tool), index)
		n.Sidebar.ActiveTool = nil
		n.Sidebar.ActiveTabID = nil
		if slices.Contains(n.Sidebar.OpenTools, neighbor) {
			n.Sidebar.ActiveTool = stringRef(neighbor)
		}
		if slices.Contains(n.Sidebar.TabIDs, neighbor) {
			n.Sidebar.ActiveTabID = stringRef(neighbor)
		}
	}
	hideEmptiedSidebar(s, n)
	return finishView(n)
}
