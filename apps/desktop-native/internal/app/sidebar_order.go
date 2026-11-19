package app

import (
	"cmp"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"slices"
)

// OrderByIDs preserves input order for unlisted entries, matching the original
// stable sort. A repeated persisted ID uses its last position, as JavaScript Map.
func OrderByIDs[T any](items []T, order []string, key func(T) string) []T {
	positions := map[string]int{}
	for index, id := range order {
		positions[id] = index
	}
	rank := func(id string) int {
		if position, exists := positions[id]; exists {
			return position
		}
		return len(order)
	}
	result := slices.Clone(items)
	slices.SortStableFunc(result, func(a, b T) int { return cmp.Compare(rank(key(a)), rank(key(b))) })
	return result
}

// SidebarSiblings supplies the original movement scope. Pinned shortcuts remain
// in their independent region and cannot become hidden tree drop anchors.
func SidebarSiblings(projects []c.ProjectWithWorkspaces, state c.SidebarState, target c.SidebarTarget, region string) []c.SidebarTarget {
	result := []c.SidebarTarget{}
	if region == "pins" {
		for _, pin := range state.Pins {
			result = append(result, pin.Target)
		}
		return result
	}
	pinned := func(target c.SidebarTarget) bool {
		return slices.ContainsFunc(state.Pins, func(pin c.SidebarPin) bool { return pin.Target == target })
	}
	if target.Kind == "project" {
		for _, entry := range OrderByIDs(projects, state.ProjectOrder, func(p c.ProjectWithWorkspaces) string { return p.Project.ID }) {
			item := c.SidebarTarget{Kind: "project", ID: entry.Project.ID}
			if !pinned(item) {
				result = append(result, item)
			}
		}
		return result
	}
	for _, entry := range projects {
		if !slices.ContainsFunc(entry.Workspaces, func(w c.Workspace) bool { return w.ID == target.ID }) {
			continue
		}
		for _, workspace := range OrderByIDs(entry.Workspaces, state.WorkspaceOrders[entry.Project.ID], func(w c.Workspace) string { return w.ID }) {
			item := c.SidebarTarget{Kind: "workspace", ID: workspace.ID}
			if !pinned(item) {
				result = append(result, item)
			}
		}
		return result
	}
	return result
}
func SidebarScope(projects []c.ProjectWithWorkspaces, target c.SidebarTarget, region string) string {
	if region == "pins" {
		return "pins"
	}
	if target.Kind == "project" {
		return "projects"
	}
	for _, entry := range projects {
		if slices.ContainsFunc(entry.Workspaces, func(w c.Workspace) bool { return w.ID == target.ID }) {
			return "workspaces:" + entry.Project.ID
		}
	}
	return "workspaces:undefined"
}
