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

// SidebarSiblings supplies the movement scope. Pinned shortcuts remain in
// their independent region and cannot become hidden tree drop anchors.
func SidebarSiblings(projects []c.ProjectWithWorktrees, state c.SidebarState, region string) []c.SidebarTarget {
	result := []c.SidebarTarget{}
	if region == "pins" {
		for _, pin := range state.Pins {
			result = append(result, pin.Target)
		}
		return result
	}
	for _, entry := range OrderByIDs(projects, state.ProjectOrder, func(p c.ProjectWithWorktrees) string { return p.Project.ID }) {
		item := c.SidebarTarget{Kind: "project", ID: entry.Project.ID}
		if !slices.ContainsFunc(state.Pins, func(pin c.SidebarPin) bool { return pin.Target == item }) {
			result = append(result, item)
		}
	}
	return result
}
