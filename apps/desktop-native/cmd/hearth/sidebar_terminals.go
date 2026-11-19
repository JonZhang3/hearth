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
// a running session in another Workspace.
func (d *desktop) sidebarTerminalRows(workspace string) []c.WorkspaceAgentSummary {
	var rows []c.WorkspaceAgentSummary
	for _, view := range d.terminals {
		tab := view.tab
		if view.workspaceID != workspace || tab == nil || view.exited || view.failure != nil {
			continue
		}
		kind := d.terminalProviderKind(tab, view)
		instance := liveTerminalProviderInstance(tab, view)
		if kind == "" && instance == nil {
			continue
		}
		activity := view.agentActivity
		if view.term == nil {
			activity = "connecting"
		} else if activity == "" || activity == "unknown" {
			activity = "idle"
		}
		row := c.WorkspaceAgentSummary{
			Kind: "terminal", WorkspaceID: workspace, TabID: &tab.ID, PaneID: tab.ActivePaneID,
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

func (d *desktop) renameSidebarTerminal(item c.WorkspaceAgentSummary, title string) {
	title = strings.TrimSpace(title)
	if item.TabID == nil || title == "" {
		return
	}
	id := *item.TabID
	d.reconcileWorkspaceSession(item.WorkspaceID, func(session *c.WorkspaceSession) *c.WorkspaceSession {
		for i, resource := range session.Tabs {
			tab, ok := resource.(*c.TerminalTab)
			if !ok || tab.ID != id {
				continue
			}
			next, updated := *session, *tab
			updated.CustomTitle = &title
			next.Tabs = append([]c.WorkspaceTab(nil), session.Tabs...)
			next.Tabs[i] = &updated
			return &next
		}
		return session
	}, nil)
}

func (d *desktop) updateTerminalTabMetadata(session *c.WorkspaceSession) {
	for _, resource := range session.Tabs {
		tab, ok := resource.(*c.TerminalTab)
		if !ok {
			continue
		}
		if view := d.terminals[tab.ID]; view != nil && view.workspaceID == session.WorkspaceID {
			view.tab = tab
			if view.window != nil {
				view.window.SetTitle(d.terminalDisplayTitle(tab))
			}
		}
	}
}
