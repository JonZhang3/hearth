package contracts

import (
	"fmt"
	"math"
	"slices"
)

// ValidateWorkspaceLayout ports the session schema's placement refinement and
// bounded tree. It is not a replacement for resource payload schema validation;
// callers must supply a canonical session before applying layout operations.
func ValidateWorkspaceLayout(s *WorkspaceSession) error {
	if s == nil || s.SchemaVersion != 1 || s.WorkspaceID == "" {
		return fmt.Errorf("invalid workspace session identity")
	}
	if len(s.TabGroups) < 1 || len(s.TabGroups) > 4 {
		return fmt.Errorf("workspace must have one to four tab groups")
	}
	groups := map[string]bool{}
	for _, g := range s.TabGroups {
		if g.ID == "" || groups[g.ID] {
			return fmt.Errorf("duplicate or empty group identity")
		}
		groups[g.ID] = true
	}
	leaves := map[string]bool{}
	var visit func(*WorkspaceTabGroupLayoutNode, int) error
	visit = func(n *WorkspaceTabGroupLayoutNode, depth int) error {
		if n == nil || depth > 2 {
			return fmt.Errorf("workspace layout exceeds two split levels or has a missing child")
		}
		if n.Kind == "leaf" {
			if !groups[n.GroupID] || leaves[n.GroupID] {
				return fmt.Errorf("invalid or duplicate layout group reference")
			}
			leaves[n.GroupID] = true
			return nil
		}
		if n.Kind != "split" || (n.Direction != "horizontal" && n.Direction != "vertical") || math.IsNaN(n.Ratio) || n.Ratio < .15 || n.Ratio > .85 {
			return fmt.Errorf("invalid workspace split")
		}
		if err := visit(n.First, depth+1); err != nil {
			return err
		}
		return visit(n.Second, depth+1)
	}
	if err := visit(&s.MainLayout, 0); err != nil {
		return err
	}
	if len(leaves) != len(groups) {
		return fmt.Errorf("tab groups must match layout leaves")
	}
	if !groups[s.FocusedGroupID] {
		return fmt.Errorf("focused group does not exist")
	}
	tabs := map[string]WorkspaceTab{}
	for _, tab := range s.Tabs {
		if tab == nil {
			return fmt.Errorf("missing tab")
		}
		id := tab.TabIdentity().ID
		if id == "" || tabs[id] != nil {
			return fmt.Errorf("duplicate or empty tab identity")
		}
		tabs[id] = tab
	}
	placed := map[string]bool{}
	place := func(ids []string) error {
		for _, id := range ids {
			if tabs[id] == nil || placed[id] {
				return fmt.Errorf("tab must have exactly one valid placement: %s", id)
			}
			placed[id] = true
		}
		return nil
	}
	for _, g := range s.TabGroups {
		if err := place(g.TabIDs); err != nil {
			return err
		}
		if (len(g.TabIDs) == 0) != (g.ActiveTabID == nil) || (g.ActiveTabID != nil && !slices.Contains(g.TabIDs, *g.ActiveTabID)) {
			return fmt.Errorf("active group tab does not belong to its group")
		}
		if g.PreviewTabID != nil {
			tab := tabs[*g.PreviewTabID]
			if tab == nil || !slices.Contains(g.TabIDs, *g.PreviewTabID) || (tab.TabIdentity().Status != "ready" || !slices.Contains([]string{"file", "chat", "git-diff", "subagent"}, tab.TabIdentity().Kind)) {
				return fmt.Errorf("invalid group preview tab")
			}
		}
		if len(s.TabGroups) > 1 && len(g.TabIDs) == 0 {
			return fmt.Errorf("only a sole root group may be empty")
		}
	}
	if err := place(s.Sidebar.TabIDs); err != nil {
		return err
	}
	if len(placed) != len(tabs) {
		return fmt.Errorf("every tab must have a placement")
	}
	if (len(tabs) == 0) != (s.ActiveTabID == nil) || (s.ActiveTabID != nil && tabs[*s.ActiveTabID] == nil) {
		return fmt.Errorf("active workspace tab must exist")
	}
	if s.Sidebar.ActiveTabID != nil && !slices.Contains(s.Sidebar.TabIDs, *s.Sidebar.ActiveTabID) {
		return fmt.Errorf("active sidebar tab must belong to the sidebar")
	}
	for _, id := range s.Sidebar.TabIDs {
		if !SupportsWorkspaceSidebar(tabs[id]) {
			return fmt.Errorf("unsupported sidebar tab kind")
		}
	}
	return nil
}

// SupportsWorkspaceSidebar identifies resources the right pane can render and restore.
func SupportsWorkspaceSidebar(tab WorkspaceTab) bool {
	return slices.Contains([]string{"terminal", "browser", "file", "pasted-text", "git-diff", "subagent", "simulator"}, tab.TabIdentity().Kind)
}
