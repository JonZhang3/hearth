package core

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

const DefaultWorkspaceSidebarWidth = 320
const MaxWorkspaceTabGroups = 4
const MaxWorkspaceLayoutDepth = 2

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
func workspaceTime() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

// WorkspaceRootGroupID is stable across processes and restarts.
func WorkspaceRootGroupID(workspaceID string) string { return workspaceID + ":root" }

// CreateWorkspaceSession creates no resource entities or running processes.
func CreateWorkspaceSession(workspaceID string) (*c.WorkspaceSession, error) {
	root := WorkspaceRootGroupID(workspaceID)
	s := &c.WorkspaceSession{SchemaVersion: 1, WorkspaceID: workspaceID, Tabs: []c.WorkspaceTab{}, TabGroups: []c.WorkspaceTabGroup{{ID: root, TabIDs: []string{}}}, MainLayout: c.WorkspaceTabGroupLayoutNode{Kind: "leaf", GroupID: root}, FocusedGroupID: root,
		Browser: c.WorkspaceBrowserState{PendingReferences: []c.BrowserPendingReference{}, RecentEntries: []c.BrowserRecentEntry{}},
		Sidebar: c.WorkspaceSidebarState{Width: 320, OpenTools: []string{}, ItemOrder: []string{}, TabIDs: []string{}, SourceControl: c.WorkspaceSourceControlState{ViewMode: "tree", HistoryViewMode: "tree", CollapsedSections: []string{"commits", "branches", "remotes"}, CollapsedChangeAreas: []string{}, HistoryFollowComparison: true, HistoryRefFilter: c.SourceControlHistoryRefFilter{Mode: "auto"}, CollapsedBranchPaths: []string{}}}}
	return finishWorkspace(s)
}

func cloneWorkspace(s *c.WorkspaceSession) *c.WorkspaceSession {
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
	return &next
}

// normalizeWorkspaceSidebar is the original schema's post-parse transform. It
// keeps tools and documents in one ordering while retaining separate ownership.
func normalizeWorkspaceSidebar(s *c.WorkspaceSidebarState) {
	c.NormalizeWorkspaceSidebar(s)
}

func finishWorkspace(s *c.WorkspaceSession) (*c.WorkspaceSession, error) {
	s.UpdatedAt = workspaceTime()
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return c.ParseWorkspaceSession(raw)
}

func CollectWorkspaceTabGroupIDs(node c.WorkspaceTabGroupLayoutNode) []string {
	if node.Kind == "leaf" {
		return []string{node.GroupID}
	}
	if node.First == nil || node.Second == nil {
		return nil
	}
	return append(CollectWorkspaceTabGroupIDs(*node.First), CollectWorkspaceTabGroupIDs(*node.Second)...)
}
func WorkspaceLayoutDepth(node c.WorkspaceTabGroupLayoutNode) int {
	if node.Kind == "leaf" {
		return 0
	}
	if node.First == nil || node.Second == nil {
		return MaxWorkspaceLayoutDepth + 1
	}
	return 1 + max(WorkspaceLayoutDepth(*node.First), WorkspaceLayoutDepth(*node.Second))
}
func replaceWorkspaceLeaf(node c.WorkspaceTabGroupLayoutNode, id string, replacement c.WorkspaceTabGroupLayoutNode) c.WorkspaceTabGroupLayoutNode {
	if node.Kind == "leaf" {
		if node.GroupID == id {
			return replacement
		}
		return node
	}
	first, second := replaceWorkspaceLeaf(*node.First, id, replacement), replaceWorkspaceLeaf(*node.Second, id, replacement)
	node.First, node.Second = &first, &second
	return node
}
func removeWorkspaceLeaf(node c.WorkspaceTabGroupLayoutNode, id string) *c.WorkspaceTabGroupLayoutNode {
	if node.Kind == "leaf" {
		if node.GroupID == id {
			return nil
		}
		return &node
	}
	first, second := removeWorkspaceLeaf(*node.First, id), removeWorkspaceLeaf(*node.Second, id)
	if first == nil {
		return second
	}
	if second == nil {
		return first
	}
	node.First, node.Second = first, second
	return &node
}
func groupIndex(s *c.WorkspaceSession, id string) int {
	return slices.IndexFunc(s.TabGroups, func(g c.WorkspaceTabGroup) bool { return g.ID == id })
}
func tabIndex(s *c.WorkspaceSession, id string) int {
	return slices.IndexFunc(s.Tabs, func(t c.WorkspaceTab) bool { return t.TabIdentity().ID == id })
}
func activationHistory(group c.WorkspaceTabGroup, ids []string, active *string) []string {
	result := []string{}
	for _, id := range append([]string{stringValue(active), stringValue(group.ActiveTabID)}, group.ActivationHistory...) {
		if id != "" && slices.Contains(ids, id) && !slices.Contains(result, id) {
			result = append(result, id)
		}
	}
	return result
}
func CanPlaceWorkspaceTabInSidebar(tab c.WorkspaceTab) bool {
	return slices.Contains([]string{"terminal", "browser", "file", "git-diff", "subagent", "simulator"}, tab.TabIdentity().Kind)
}
func CanPreviewWorkspaceTab(tab c.WorkspaceTab) bool {
	b := tab.TabIdentity()
	return b.Status == "ready" && slices.Contains([]string{"file", "chat", "git-diff", "subagent"}, b.Kind)
}

// InsertWorkspaceTab is called after resource creation succeeds. Empty groupID
// uses the focused main group; an existing identity is never duplicated.
func InsertWorkspaceTab(s *c.WorkspaceSession, tab c.WorkspaceTab, groupID string) (*c.WorkspaceSession, error) {
	if groupID == "" {
		groupID = s.FocusedGroupID
	}
	id := tab.TabIdentity().ID
	i := groupIndex(s, groupID)
	if tabIndex(s, id) >= 0 || i < 0 {
		return s, nil
	}
	n := cloneWorkspace(s)
	g := &n.TabGroups[i]
	g.TabIDs = append(g.TabIDs, id)
	g.ActivationHistory = activationHistory(*g, g.TabIDs, stringRef(id))
	g.ActiveTabID = stringRef(id)
	n.Tabs = append(n.Tabs, tab)
	n.ActiveTabID = stringRef(id)
	n.FocusedGroupID = groupID
	return finishWorkspace(n)
}

// InsertWorkspaceSidebarTab opens a new resource without changing the main group.
func InsertWorkspaceSidebarTab(s *c.WorkspaceSession, tab c.WorkspaceTab) (*c.WorkspaceSession, error) {
	id := tab.TabIdentity().ID
	if !CanPlaceWorkspaceTabInSidebar(tab) || tabIndex(s, id) >= 0 {
		return s, nil
	}
	n := cloneWorkspace(s)
	n.Tabs = append(n.Tabs, tab)
	n.Sidebar.TabIDs = append(n.Sidebar.TabIDs, id)
	n.Sidebar.ItemOrder = append(n.Sidebar.ItemOrder, id)
	n.Sidebar.Visible = true
	n.Sidebar.ActiveTabID = stringRef(id)
	n.ActiveTabID = stringRef(id)
	return finishWorkspace(n)
}

// InsertWorkspacePreviewTab replaces only the group's explicit preview. Dirty
// draft protection/promotion remains in the caller before requesting replacement.
func InsertWorkspacePreviewTab(s *c.WorkspaceSession, tab c.WorkspaceTab, groupID string) (*c.WorkspaceSession, error) {
	if groupID == "" {
		groupID = s.FocusedGroupID
	}
	i := groupIndex(s, groupID)
	id := tab.TabIdentity().ID
	if !CanPreviewWorkspaceTab(tab) || tabIndex(s, id) >= 0 || i < 0 {
		return s, nil
	}
	n := cloneWorkspace(s)
	g := &n.TabGroups[i]
	replaced := stringValue(g.PreviewTabID)
	index := slices.Index(g.TabIDs, replaced)
	if index >= 0 {
		g.TabIDs[index] = id
	} else {
		g.TabIDs = append(g.TabIDs, id)
	}
	n.Tabs = slices.DeleteFunc(n.Tabs, func(t c.WorkspaceTab) bool { return t.TabIdentity().ID == replaced })
	n.Tabs = append(n.Tabs, tab)
	g.ActivationHistory = activationHistory(*g, g.TabIDs, stringRef(id))
	g.ActiveTabID, g.PreviewTabID = stringRef(id), stringRef(id)
	n.ActiveTabID, n.FocusedGroupID = stringRef(id), groupID
	return finishWorkspace(n)
}
func PinWorkspaceTab(s *c.WorkspaceSession, id string) (*c.WorkspaceSession, error) {
	if !slices.ContainsFunc(s.TabGroups, func(g c.WorkspaceTabGroup) bool { return g.PreviewTabID != nil && *g.PreviewTabID == id }) {
		return s, nil
	}
	n := cloneWorkspace(s)
	for i := range n.TabGroups {
		if n.TabGroups[i].PreviewTabID != nil && *n.TabGroups[i].PreviewTabID == id {
			n.TabGroups[i].PreviewTabID = nil
		}
	}
	return finishWorkspace(n)
}

// RemoveWorkspaceTabFromSession changes placement only, after the application
// has accepted all dirty/process guards. It never disposes resources itself.
func RemoveWorkspaceTabFromSession(s *c.WorkspaceSession, id string) (*c.WorkspaceSession, error) {
	if tabIndex(s, id) < 0 {
		return nil, nil
	}
	n := cloneWorkspace(s)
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
			collapseWorkspaceGroup(n, g.ID)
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
	n.Tabs = slices.DeleteFunc(n.Tabs, func(t c.WorkspaceTab) bool { return t.TabIdentity().ID == id })
	return finishWorkspace(n)
}
func collapseWorkspaceGroup(s *c.WorkspaceSession, id string) {
	s.TabGroups = slices.DeleteFunc(s.TabGroups, func(g c.WorkspaceTabGroup) bool { return g.ID == id })
	if layout := removeWorkspaceLeaf(s.MainLayout, id); layout != nil {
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

type WorkspaceTabMoveTarget struct {
	Kind, GroupID, Direction, GroupIDHint string
	Index                                 *int
}

func insertionIndex(index *int, length int) int {
	if index == nil {
		return length
	}
	return max(0, min(length, *index))
}

// MoveWorkspaceTab preserves resource identity and enforces the original four
// groups/two split levels, including moves out of a group that becomes empty.
func MoveWorkspaceTab(s *c.WorkspaceSession, id string, target WorkspaceTabMoveTarget) (*c.WorkspaceSession, error) {
	ti := tabIndex(s, id)
	if ti < 0 {
		return s, nil
	}
	if !slices.Contains([]string{"sidebar", "group", "split"}, target.Kind) {
		return nil, fmt.Errorf("invalid workspace move target")
	}
	if target.Kind == "sidebar" && !CanPlaceWorkspaceTabInSidebar(s.Tabs[ti]) {
		return s, nil
	}
	source := slices.IndexFunc(s.TabGroups, func(g c.WorkspaceTabGroup) bool { return slices.Contains(g.TabIDs, id) })
	if source < 0 && !slices.Contains(s.Sidebar.TabIDs, id) {
		return s, nil
	}
	n := cloneWorkspace(s)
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
			return nil, fmt.Errorf("invalid workspace split target")
		}
		newGroup := c.WorkspaceTabGroup{ID: target.GroupIDHint, TabIDs: []string{id}, ActiveTabID: stringRef(id), ActivationHistory: []string{id}}
		first, second := c.WorkspaceTabGroupLayoutNode{Kind: "leaf", GroupID: target.GroupID}, c.WorkspaceTabGroupLayoutNode{Kind: "leaf", GroupID: newGroup.ID}
		if target.Direction == "left" || target.Direction == "up" {
			first, second = second, first
		}
		direction := "vertical"
		if target.Direction == "left" || target.Direction == "right" {
			direction = "horizontal"
		}
		layout := replaceWorkspaceLeaf(n.MainLayout, target.GroupID, c.WorkspaceTabGroupLayoutNode{Kind: "split", Direction: direction, Ratio: .5, First: &first, Second: &second})
		if WorkspaceLayoutDepth(layout) > 2 {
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
			collapseWorkspaceGroup(n, sourceID)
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
	return finishWorkspace(n)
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
func ReorderWorkspaceGroupTabs(s *c.WorkspaceSession, groupID string, ids []string, movedID string) (*c.WorkspaceSession, error) {
	i := groupIndex(s, groupID)
	if i < 0 || !validOrder(s.TabGroups[i].TabIDs, ids) {
		return s, nil
	}
	n := cloneWorkspace(s)
	g := &n.TabGroups[i]
	g.TabIDs = slices.Clone(ids)
	if g.PreviewTabID != nil && *g.PreviewTabID == movedID {
		g.PreviewTabID = nil
	}
	return finishWorkspace(n)
}
func ReorderWorkspaceSidebarTabs(s *c.WorkspaceSession, ids []string) (*c.WorkspaceSession, error) {
	sidebar := s.Sidebar
	normalizeWorkspaceSidebar(&sidebar)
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
	n := cloneWorkspace(s)
	n.Sidebar.ItemOrder = order
	return finishWorkspace(n)
}
func ActivateWorkspaceTab(s *c.WorkspaceSession, id string) (*c.WorkspaceSession, error) {
	i := slices.IndexFunc(s.TabGroups, func(g c.WorkspaceTabGroup) bool { return slices.Contains(g.TabIDs, id) })
	if i < 0 && !slices.Contains(s.Sidebar.TabIDs, id) {
		return s, nil
	}
	n := cloneWorkspace(s)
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
	return finishWorkspace(n)
}
func OpenWorkspaceSidebarTool(s *c.WorkspaceSession, tool string) (*c.WorkspaceSession, error) {
	if tool != "file-explorer" && tool != "source-control" {
		return nil, fmt.Errorf("invalid sidebar tool")
	}
	n := cloneWorkspace(s)
	if !slices.Contains(n.Sidebar.OpenTools, tool) {
		n.Sidebar.OpenTools = append(n.Sidebar.OpenTools, tool)
	}
	n.Sidebar.ActiveTool = stringRef(tool)
	n.Sidebar.ActiveTabID = nil
	n.Sidebar.Visible = true
	return finishWorkspace(n)
}
func CloseWorkspaceSidebarTool(s *c.WorkspaceSession, tool string) (*c.WorkspaceSession, error) {
	index := slices.Index(s.Sidebar.ItemOrder, tool)
	if index < 0 {
		return s, nil
	}
	n := cloneWorkspace(s)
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
	return finishWorkspace(n)
}
func SetWorkspaceSplitRatio(s *c.WorkspaceSession, path []string, ratio float64) (*c.WorkspaceSession, error) {
	if math.IsNaN(ratio) {
		return nil, fmt.Errorf("invalid split ratio")
	}
	for _, part := range path {
		if part != "first" && part != "second" {
			return nil, fmt.Errorf("invalid split path")
		}
	}
	var update func(c.WorkspaceTabGroupLayoutNode, int) (c.WorkspaceTabGroupLayoutNode, bool)
	update = func(node c.WorkspaceTabGroupLayoutNode, depth int) (c.WorkspaceTabGroupLayoutNode, bool) {
		if node.Kind == "leaf" {
			return node, false
		}
		if depth == len(path) {
			node.Ratio = max(.15, min(.85, ratio))
			return node, true
		}
		if path[depth] == "first" {
			child, _ := update(*node.First, depth+1)
			node.First = &child
		} else {
			child, _ := update(*node.Second, depth+1)
			node.Second = &child
		}
		return node, true
	}
	layout, changed := update(s.MainLayout, 0)
	if !changed {
		return s, nil
	}
	n := cloneWorkspace(s)
	n.MainLayout = layout
	return finishWorkspace(n)
}
