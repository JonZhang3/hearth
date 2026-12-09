package main

import (
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func terminalProviderInstance(tab *c.TerminalTab) *string {
	for _, pane := range tab.Panes {
		if pane.ID == tab.ActivePaneID {
			return pane.ProviderInstanceID
		}
	}
	return nil
}

func (d *desktop) terminalProviderKind(tab *c.TerminalTab, view *desktopTerminal) string {
	if view != nil && view.agentKind != "" {
		return view.agentKind
	}
	if instance := liveTerminalProviderInstance(tab, view); instance != nil {
		for _, provider := range d.sidebarProviders.entries {
			if provider.Config.InstanceID == *instance {
				return provider.Config.Kind
			}
		}
	}
	return ""
}

// A saved Provider identifies the initial launch even after its pane returns
// to the login shell. Only use that identity while the initial launch is live.
func liveTerminalProviderInstance(tab *c.TerminalTab, view *desktopTerminal) *string {
	if view != nil && view.returnedToShell {
		return nil
	}
	return terminalProviderInstance(tab)
}

// Project only retained Terminal views. A saved tab alone does not represent
// a running session in another Worktree. An agent session stays listed after
// its agent or shell exits, so its view keeps a way back and a way to close.
// This only reads state, so navigation can use it without a build.
func (d *desktop) sidebarTerminalRows(worktree string) []c.WorktreeAgentSummary {
	var rows []c.WorktreeAgentSummary
	for _, view := range d.terminals {
		tab := view.tab
		if view.worktreeID != worktree || tab == nil || view.failure != nil {
			continue
		}
		kind := d.terminalProviderKind(tab, view)
		instance := liveTerminalProviderInstance(tab, view)
		if !view.agentSession && kind == "" && instance == nil {
			continue
		}
		activity := view.agentActivity
		if view.exited {
			// A finished session no longer runs its Provider.
			kind, instance, activity = "", nil, "idle"
		} else if view.term == nil {
			activity = "connecting"
		} else if activity == "" || activity == "unknown" {
			activity = "idle"
		}
		row := c.WorktreeAgentSummary{
			Kind: "terminal", WorktreeID: worktree, TabID: &tab.ID, PaneID: tab.ActivePaneID,
			Title: d.terminalDisplayTitle(tab), ProviderInstanceID: instance, Activity: activity,
			CreatedAt: tab.CreatedAt, UpdatedAt: tab.CreatedAt, SortAt: tab.CreatedAt,
		}
		if kind != "" {
			row.ProviderKind = &kind
		}
		rows = append(rows, row)
	}
	return rows
}

func (d *desktop) activateSidebarTerminal(id string) {
	if view := d.terminals[id]; view != nil && view.window != nil {
		view.window.Focus()
	}
	d.activateChatTab(id)
}

func (d *desktop) renameSidebarTerminal(item c.WorktreeAgentSummary, title string) {
	title = strings.TrimSpace(title)
	if item.TabID == nil || title == "" {
		return
	}
	id := *item.TabID
	d.reconcileWorktreeSession(item.WorktreeID, func(session *c.WorktreeSession) *c.WorktreeSession {
		for i, resource := range session.Tabs {
			tab, ok := resource.(*c.TerminalTab)
			if !ok || tab.ID != id {
				continue
			}
			next, updated := *session, *tab
			updated.CustomTitle = &title
			next.Tabs = append([]c.WorktreeTab(nil), session.Tabs...)
			next.Tabs[i] = &updated
			return &next
		}
		return session
	}, nil)
}

func (d *desktop) updateTerminalTabMetadata(session *c.WorktreeSession) {
	for _, resource := range session.Tabs {
		tab, ok := resource.(*c.TerminalTab)
		if !ok {
			continue
		}
		if view := d.terminals[tab.ID]; view != nil && view.worktreeID == session.WorktreeID {
			view.tab = tab
			if view.window != nil {
				view.window.SetTitle(d.terminalDisplayTitle(tab))
			}
		}
	}
}
