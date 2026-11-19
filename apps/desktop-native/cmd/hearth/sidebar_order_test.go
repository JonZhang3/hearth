package main

import (
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Dropping at either side of the source's current slot must preserve the
// stored order, including mixed Project and Workspace pins.
func TestSidebarDropAnchorRejectsUnchangedOrder(t *testing.T) {
	a := c.SidebarTarget{Kind: "project", ID: "a"}
	b := c.SidebarTarget{Kind: "workspace", ID: "b"}
	candidate := c.SidebarTarget{Kind: "project", ID: "c"}
	siblings := []c.SidebarTarget{a, b, candidate}
	for _, scenario := range []struct {
		name           string
		source, target c.SidebarTarget
		after          bool
		move           bool
		before         *c.SidebarTarget
	}{
		{name: "after previous", source: b, target: a, after: true},
		{name: "before next", source: b, target: candidate},
		{name: "onto itself", source: b, target: b},
		{name: "raise to first", source: b, target: a, move: true, before: &a},
		{name: "move to last", source: b, target: candidate, after: true, move: true},
		{name: "move to middle", source: a, target: b, after: true, move: true, before: &candidate},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			before, move := sidebarDropAnchor(siblings, scenario.source, scenario.target, scenario.after)
			if move != scenario.move || (before == nil) != (scenario.before == nil) ||
				before != nil && *before != *scenario.before {
				t.Fatalf("got move=%t before=%v, want move=%t before=%v", move, before, scenario.move, scenario.before)
			}
		})
	}
}
