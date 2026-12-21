package main

import (
	"slices"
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

// overlaySidebarTerminals shows the live state of the agent Terminal
// sessions a Project lists: whether its agent still runs, and its current
// title. A session this desktop started is listed before its history reload,
// and while its Project is collapsed.
func (d *desktop) overlaySidebarTerminals(owned map[string]bool, items map[string]c.ChatSummary) {
	for _, view := range d.terminals {
		tab := view.tab
		if !owned[view.worktreeID] || tab == nil || view.failure != nil {
			continue
		}
		key := c.TerminalChatKey(tab.ID)
		row, listed := items[key]
		if !listed && !view.ownView {
			continue
		}
		kind := d.terminalProviderKind(tab, view)
		instance := liveTerminalProviderInstance(tab, view)
		activity := view.agentActivity
		if listed && row.StatusSequence != nil {
			// The Runtime's report is what a Chat row shows too, and it
			// carries the completion the user has yet to see.
			activity = row.Activity
		}
		if view.exited {
			// A finished session no longer runs its Provider.
			kind, instance, activity = "", nil, "idle"
		} else if view.term == nil {
			activity = "connecting"
		} else if activity == "" || activity == "unknown" {
			activity = "idle"
		}
		if !listed {
			row = c.ChatSummary{Kind: "terminal", ChatID: tab.ID, WorktreeID: view.worktreeID, TabID: &tab.ID,
				CreatedAt: tab.CreatedAt, UpdatedAt: tab.CreatedAt, SortAt: c.ChatSortAt(tab.CreatedAt)}
		}
		row.PaneID, row.Title, row.ProviderInstanceID, row.Activity = tab.ActivePaneID, d.terminalDisplayTitle(tab), instance, activity
		row.ProviderKind = nil
		if kind != "" {
			row.ProviderKind = &kind
		}
		items[key] = row
	}
}

// forgetSidebarTerminalChat stops listing an agent Terminal session whose
// Tab closed: it ended with its Terminal.
func (d *desktop) forgetSidebarTerminalChat(worktree, tab string) {
	key := c.TerminalChatKey(tab)
	for _, history := range d.sidebarChats.projects {
		history.items = slices.DeleteFunc(history.items, func(item c.ChatSummary) bool { return item.Key() == key })
	}
	d.invalidateSidebarHistory(worktree)
}

func (d *desktop) activateSidebarTerminal(id string) {
	if view := d.terminals[id]; view != nil && view.window != nil {
		view.window.Focus()
	}
	d.activateChatTab(id)
}

func (d *desktop) renameSidebarTerminal(item c.ChatSummary, title string) {
	title = strings.TrimSpace(title)
	if item.TabID == nil || title == "" {
		return
	}
	id := *item.TabID
	d.reconcileChatView(item.WorktreeID, func(session *c.ChatView) *c.ChatView {
		for i, resource := range session.Tabs {
			tab, ok := resource.(*c.TerminalTab)
			if !ok || tab.ID != id {
				continue
			}
			next, updated := *session, *tab
			updated.CustomTitle = &title
			next.Tabs = append([]c.ViewTab(nil), session.Tabs...)
			next.Tabs[i] = &updated
			return &next
		}
		return session
	}, func() { d.invalidateSidebarHistory(item.WorktreeID) })
}

func (d *desktop) updateTerminalTabMetadata(session *c.ChatView) {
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
