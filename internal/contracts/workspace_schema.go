package contracts

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
)

func (o *schemaObject) defaultValue(key, value string) {
	if o.fields == nil {
		return
	}
	if _, exists := o.fields[key]; !exists {
		o.fields[key] = json.RawMessage(value)
	}
}
func (o *schemaObject) isNull(key string) bool {
	return bytes.Equal(bytes.TrimSpace(o.fields[key]), []byte("null"))
}
func (o *schemaObject) nullableText(key string, min, max int) *string {
	if o.isNull(key) {
		return nil
	}
	v := o.text(key, min, max)
	return &v
}
func (o *schemaObject) boolean(key string) bool {
	var value bool
	if o.isNull(key) || json.Unmarshal(o.fields[key], &value) != nil {
		o.fail(key, "expected boolean")
	}
	return value
}
func (o *schemaObject) array(key string, min, max int) []json.RawMessage {
	var values []json.RawMessage
	if json.Unmarshal(o.fields[key], &values) != nil || values == nil {
		o.fail(key, "expected array")
		return nil
	}
	if len(values) < min || (max >= 0 && len(values) > max) {
		o.fail(key, "array length outside contract")
	}
	return values
}
func (o *schemaObject) acceptIndex(key string, i int, err error) {
	o.accept(fmt.Sprintf("%s[%d]", key, i), err)
}
func (o *schemaObject) stringArray(key string, maxItems, minText, maxText int, allowed ...string) []string {
	values := []string{}
	for i, raw := range o.array(key, 0, maxItems) {
		s := &schemaObject{fields: map[string]json.RawMessage{"value": raw}}
		v := s.text("value", minText, maxText)
		if len(allowed) > 0 && !slices.Contains(allowed, v) {
			s.fail("value", "unexpected value")
		}
		o.acceptIndex(key, i, s.err)
		values = append(values, v)
	}
	return values
}

// ParseWorkspaceSession applies the complete persisted session schema, defaults,
// browser/sidebar compatibility transforms and unique-placement refinement.
// It deliberately does not perform core resource recovery or launch resources.
func ParseWorkspaceSession(data []byte) (*WorkspaceSession, error) {
	o := readSchemaObject(data)
	s := &WorkspaceSession{SchemaVersion: int(o.number("schemaVersion", 1, 1, true)), WorkspaceID: o.text("workspaceId", 1, -1), ActiveTabID: o.nullableText("activeTabId", 1, -1), FocusedGroupID: o.text("focusedGroupId", 1, -1), UpdatedAt: o.dateTime("updatedAt"), Tabs: []WorkspaceTab{}, TabGroups: []WorkspaceTabGroup{}}
	for i, raw := range o.array("tabs", 0, -1) {
		tab, err := ParseWorkspaceTab(raw)
		o.acceptIndex("tabs", i, err)
		s.Tabs = append(s.Tabs, tab)
	}
	for i, raw := range o.array("tabGroups", 1, 4) {
		g := readSchemaObject(raw)
		g.defaultValue("previewTabId", `null`)
		group := WorkspaceTabGroup{ID: g.text("id", 1, -1), TabIDs: g.stringArray("tabIds", -1, 1, -1), ActiveTabID: g.nullableText("activeTabId", 1, -1), PreviewTabID: g.nullableText("previewTabId", 1, -1)}
		if _, exists := g.fields["activationHistory"]; exists {
			group.ActivationHistory = g.stringArray("activationHistory", -1, 1, -1)
		}
		o.acceptIndex("tabGroups", i, g.err)
		s.TabGroups = append(s.TabGroups, group)
	}
	var err error
	s.MainLayout, err = parseWorkspaceLayout(o.fields["mainLayout"])
	o.accept("mainLayout", err)
	o.defaultValue("browser", `{"pendingReferences":[],"recentEntries":[]}`)
	s.Browser, err = parseWorkspaceBrowser(o.fields["browser"])
	o.accept("browser", err)
	s.Sidebar, err = parseWorkspaceSidebar(o.fields["sidebar"])
	o.accept("sidebar", err)
	if o.err != nil {
		return nil, o.err
	}
	if err := ValidateWorkspaceLayout(s); err != nil {
		return nil, err
	}
	return s, nil
}

func parseWorkspaceLayout(data []byte) (WorkspaceTabGroupLayoutNode, error) {
	o := readSchemaObject(data)
	n := WorkspaceTabGroupLayoutNode{Kind: o.oneOf("kind", "leaf", "split")}
	if n.Kind == "leaf" {
		n.GroupID = o.text("groupId", 1, -1)
	}
	if n.Kind == "split" {
		n.Direction, n.Ratio = o.oneOf("direction", "horizontal", "vertical"), o.number("ratio", .15, .85, false)
		first, err := parseWorkspaceLayout(o.fields["first"])
		o.accept("first", err)
		second, err := parseWorkspaceLayout(o.fields["second"])
		o.accept("second", err)
		n.First, n.Second = &first, &second
	}
	return n, o.err
}

func parseWorkspaceSidebar(data []byte) (WorkspaceSidebarState, error) {
	o := readSchemaObject(data)
	for _, key := range []string{"openTools", "itemOrder", "tabIds"} {
		o.defaultValue(key, `[]`)
	}
	for _, key := range []string{"activeTool", "activeTabId"} {
		o.defaultValue(key, `null`)
	}
	s := WorkspaceSidebarState{Visible: o.boolean("visible"), Width: int(o.number("width", 240, 9007199254740991, true)), OpenTools: o.stringArray("openTools", 2, 1, -1, "simulator", "file-explorer", "source-control"), ItemOrder: o.stringArray("itemOrder", -1, 1, -1), TabIDs: o.stringArray("tabIds", -1, 1, -1), ActiveTabID: o.nullableText("activeTabId", 1, -1)}
	for i, tool := range s.OpenTools {
		if tool == "simulator" {
			s.OpenTools[i] = "file-explorer"
		}
	}
	if !o.isNull("activeTool") {
		tool := o.oneOf("activeTool", "simulator", "file-explorer", "source-control")
		if tool == "simulator" {
			tool = "file-explorer"
		}
		s.ActiveTool = &tool
	}
	o.defaultValue("sourceControl", `{"viewMode":"tree","historyViewMode":"tree","collapsedSections":["commits","branches","remotes"],"collapsedChangeAreas":[],"sectionHeights":{"commits":null,"branches":null,"remotes":null},"targetBranch":null,"historyFollowComparison":true,"historyRefFilter":{"mode":"auto"},"collapsedBranchPaths":[]}`)
	var err error
	s.SourceControl, err = parseSourceControl(o.fields["sourceControl"])
	o.accept("sourceControl", err)
	if o.err != nil {
		return s, o.err
	}
	NormalizeWorkspaceSidebar(&s)
	return s, nil
}

func parseSourceControl(data []byte) (WorkspaceSourceControlState, error) {
	o := readSchemaObject(data)
	o.defaultValue("historyViewMode", `"tree"`)
	o.defaultValue("collapsedChangeAreas", `[]`)
	o.defaultValue("collapsedBranchPaths", `[]`)
	o.defaultValue("sectionHeights", `{"commits":null,"branches":null,"remotes":null}`)
	o.defaultValue("historyFollowComparison", `true`)
	o.defaultValue("historyRefFilter", `{"mode":"auto"}`)
	s := WorkspaceSourceControlState{ViewMode: o.oneOf("viewMode", "tree", "list"), HistoryViewMode: o.oneOf("historyViewMode", "tree", "list"), CollapsedSections: o.stringArray("collapsedSections", 4, 1, -1, "changes", "commits", "branches", "remotes"), CollapsedChangeAreas: o.stringArray("collapsedChangeAreas", 5, 1, -1, "conflict", "committed", "staged", "unstaged", "untracked"), CollapsedBranchPaths: o.stringArray("collapsedBranchPaths", 200, 1, 1024), TargetBranch: o.nullableText("targetBranch", 1, 1024), HistoryFollowComparison: o.boolean("historyFollowComparison")}
	h := o.child("sectionHeights")
	for _, field := range []struct {
		key  string
		min  float64
		dest **int
	}{{"commits", 160, &s.SectionHeights.Commits}, {"branches", 160, &s.SectionHeights.Branches}, {"remotes", 144, &s.SectionHeights.Remotes}} {
		if !h.isNull(field.key) {
			value := int(h.number(field.key, field.min, 4096, true))
			*field.dest = &value
		}
	}
	o.accept("sectionHeights", h.err)
	f := o.child("historyRefFilter")
	s.HistoryRefFilter.Mode = f.oneOf("mode", "auto", "all", "custom")
	if s.HistoryRefFilter.Mode == "custom" {
		s.HistoryRefFilter.Refs = f.stringArray("refs", 100, 1, 1100)
		if len(s.HistoryRefFilter.Refs) == 0 {
			f.fail("refs", "custom filter requires at least one ref")
		}
	}
	o.accept("historyRefFilter", f.err)
	return s, o.err
}

// NormalizeWorkspaceSidebar applies the original post-schema interleaving
// transform. Its input must already satisfy the sidebar field contracts.
func NormalizeWorkspaceSidebar(s *WorkspaceSidebarState) {
	members := append(slices.Clone(s.OpenTools), s.TabIDs...)
	order := []string{}
	for _, id := range append(slices.Clone(s.ItemOrder), members...) {
		if slices.Contains(members, id) && !slices.Contains(order, id) {
			order = append(order, id)
		}
	}
	tools, tabs := []string{}, []string{}
	for _, id := range order {
		if slices.Contains(s.OpenTools, id) {
			tools = append(tools, id)
		}
		if slices.Contains(s.TabIDs, id) {
			tabs = append(tabs, id)
		}
	}
	activeTool := s.ActiveTool
	if activeTool == nil || !slices.Contains(tools, *activeTool) {
		activeTool = nil
		if len(tools) > 0 {
			activeTool = &tools[0]
		}
	}
	activeTab := s.ActiveTabID
	if activeTab == nil && activeTool == nil && len(s.TabIDs) > 0 {
		activeTab = &s.TabIDs[0]
	}
	s.ItemOrder, s.OpenTools, s.TabIDs, s.ActiveTool, s.ActiveTabID = order, tools, tabs, activeTool, activeTab
	s.Visible = s.Visible && (len(tools) > 0 || len(tabs) > 0)
}
