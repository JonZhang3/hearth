package core

import (
	"encoding/json"
	"fmt"
	"slices"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// NormalizeWorktreeSession parses the session, recovers it, then validates the result.
// It preserves timestamps and every surviving resource identity; no process, IO
// or persistence is triggered until the caller accepts the complete result.
func NormalizeWorktreeSession(data []byte) (*c.WorktreeSession, error) {
	s, err := c.ParseWorktreeSession(data)
	if err != nil {
		return nil, err
	}
	if s.Browser.ProfileScopeID == "" {
		s.Browser.ProfileScopeID = uuid.NewString()
	}
	for i, tab := range s.Tabs {
		switch t := tab.(type) {
		case *c.TerminalTab:
			s.Tabs[i], err = NormalizeTerminalTab(t)
			if err != nil {
				return nil, err
			}
		case c.PlaceholderTab:
			if t.Kind == "terminal" {
				s.Tabs[i], err = normalizePlaceholderTerminal(t)
				if err != nil {
					return nil, err
				}
			}
		}
	}
	// Older layouts kept a separate Tab for every child. Prefer the one
	// the user was viewing, including when focus was in the main pane.
	keep := map[string]string{}
	for _, item := range s.Tabs {
		if owner := childTabOwner(item); owner != "" {
			id, tab := keep[owner], item.TabIdentity().ID
			if id == "" || tab == stringValue(s.ActiveTabID) || (id != stringValue(s.ActiveTabID) && tab == stringValue(s.Sidebar.ActiveTabID)) {
				keep[owner] = tab
			}
		}
	}
	for _, item := range s.Tabs {
		if owner := childTabOwner(item); owner != "" && keep[owner] != item.TabIdentity().ID {
			s, err = RemoveWorktreeTabFromSession(s, item.TabIdentity().ID)
			if err != nil {
				return nil, err
			}
		}
	}
	// Legacy simulator tabs move to the Sidebar without taking focus from
	// the resource the user was viewing when the session was saved.
	for _, item := range s.Tabs {
		tab, ok := item.(*c.SimulatorTab)
		if !ok || slices.Contains(s.Sidebar.TabIDs, tab.ID) {
			continue
		}
		previous := s
		s, err = MoveWorktreeTab(s, tab.ID, WorktreeTabMoveTarget{Kind: "sidebar"})
		if err != nil {
			return nil, err
		}
		if stringValue(previous.ActiveTabID) != tab.ID {
			s.ActiveTabID = previous.ActiveTabID
			s.Sidebar.Visible = previous.Sidebar.Visible
			s.Sidebar.ActiveTabID = previous.Sidebar.ActiveTabID
		}
	}
	normalized, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return c.ParseWorktreeSession(normalized)
}

// childTabOwner names the one Tab a Chat keeps for its side chats or its Agents.
func childTabOwner(item c.WorktreeTab) string {
	switch tab := item.(type) {
	case *c.SideChatTab:
		return "side-chat:" + tab.ParentThreadID
	case *c.SubagentTab:
		return "subagent:" + tab.ParentThreadID
	}
	return ""
}

// The source recognizes Terminal resources by kind + a panes array even when
// union parsing fell back to PlaceholderTab. Preserve that structural check and
// opaque payload; coercing it into a typed Terminal would lose recovery fields.
func normalizePlaceholderTerminal(tab c.PlaceholderTab) (c.WorktreeTab, error) {
	data, err := json.Marshal(tab)
	if err != nil {
		return nil, err
	}
	var object map[string]any
	if err := json.Unmarshal(data, &object); err != nil {
		return nil, err
	}
	panes, isArray := object["panes"].([]any)
	if !isArray {
		return tab, nil
	}
	// Missing properties are distinct from null in the original JavaScript.
	type missingProperty struct{}
	missing := missingProperty{}
	property := func(value any, key string) (any, error) {
		if value == nil || value == missing {
			return nil, fmt.Errorf("terminal placeholder %s has an invalid %s owner", tab.ID, key)
		}
		if fields, ok := value.(map[string]any); ok {
			if v, exists := fields[key]; exists {
				return v, nil
			}
		}
		return missing, nil
	}
	equal := func(a, b any) bool {
		switch a.(type) {
		case nil, missingProperty, string, float64, bool:
			switch b.(type) {
			case nil, missingProperty, string, float64, bool:
				return a == b
			}
		}
		// Distinct JSON objects/arrays do not have JavaScript reference equality.
		return false
	}
	ids := []any{}
	for _, pane := range panes {
		id, err := property(pane, "id")
		if err != nil {
			return nil, err
		}
		for _, previous := range ids {
			if equal(id, previous) {
				return nil, fmt.Errorf("terminal tab %s contains duplicate pane ids", tab.ID)
			}
		}
		ids = append(ids, id)
	}
	leaves := []any{}
	var visit func(any) error
	visit = func(node any) error {
		kind, err := property(node, "kind")
		if err != nil {
			return err
		}
		if equal(kind, "leaf") {
			id, err := property(node, "paneId")
			leaves = append(leaves, id)
			return err
		}
		first, err := property(node, "first")
		if err != nil {
			return err
		}
		second, err := property(node, "second")
		if err != nil {
			return err
		}
		if err := visit(first); err != nil {
			return err
		}
		return visit(second)
	}
	if err := visit(object["layout"]); err != nil {
		return nil, err
	}
	if len(leaves) != len(ids) {
		return nil, fmt.Errorf("terminal tab %s layout does not match its panes", tab.ID)
	}
	for i, id := range leaves {
		found := false
		for _, pane := range ids {
			found = found || equal(id, pane)
		}
		for _, previous := range leaves[:i] {
			if equal(id, previous) {
				found = false
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("terminal tab %s layout does not match its panes", tab.ID)
		}
	}
	active, _ := property(object, "activePaneId")
	for _, id := range ids {
		if equal(id, active) {
			return tab, nil
		}
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("terminal tab %s has no pane owner", tab.ID)
	}
	if _, absent := ids[0].(missingProperty); absent {
		delete(tab.Extra, "activePaneId")
	} else {
		tab.Extra["activePaneId"], err = json.Marshal(ids[0])
		if err != nil {
			return nil, err
		}
	}
	return tab, nil
}

// NormalizeTerminalTab validates the source normalization invariant: each pane
// appears in exactly one layout leaf. Only an invalid active reference is repaired;
// duplicate or orphaned panes are rejected before any process can be launched.
// Input must have passed ParseTerminalTab; no resources are started here.
func NormalizeTerminalTab(tab *c.TerminalTab) (*c.TerminalTab, error) {
	panes := make([]string, 0, len(tab.Panes))
	for _, pane := range tab.Panes {
		if slices.Contains(panes, pane.ID) {
			return nil, fmt.Errorf("terminal tab %s contains duplicate pane ids", tab.ID)
		}
		panes = append(panes, pane.ID)
	}
	leaves := []string{}
	var visit func(*c.TerminalLayoutNode) bool
	visit = func(node *c.TerminalLayoutNode) bool {
		if node == nil {
			return false
		}
		if node.Kind == "leaf" {
			if !slices.Contains(panes, node.PaneID) || slices.Contains(leaves, node.PaneID) {
				return false
			}
			leaves = append(leaves, node.PaneID)
			return true
		}
		return node.Kind == "split" && visit(node.First) && visit(node.Second)
	}
	if !visit(&tab.Layout) || len(leaves) != len(panes) || len(panes) == 0 {
		return nil, fmt.Errorf("terminal tab %s layout does not match its panes", tab.ID)
	}
	if slices.Contains(panes, tab.ActivePaneID) {
		return tab, nil
	}
	next := *tab
	next.ActivePaneID = panes[0]
	return &next, nil
}
