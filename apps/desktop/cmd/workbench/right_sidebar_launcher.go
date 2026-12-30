package main

import (
	"runtime"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

// sidebarShortcut is something the right Sidebar opens in place.
type sidebarShortcut struct {
	u.ContextMenuAction
	run func()
}

// sidebarShortcuts lists what the right Sidebar opens, in the order people
// reach for it: reviewing the Agent's changes first, then browsing the
// checkout, running commands, and previewing the result.
func (d *desktop) sidebarShortcuts(session *c.ChatView) []sidebarShortcut {
	tr, worktree := d.tr, session.WorktreeID
	hint := func(id shortcuts.CommandID) string {
		return shortcuts.FormatCommand(id, shortcuts.Current(), d.keymap.overrides)
	}
	tool := func(id string) func() { return func() { d.openViewTool(worktree, id) } }
	// Tools that read the checkout are unavailable while its directory is
	// missing, and nothing opens while the Worktree is busy.
	busy := d.worktreeBusy(worktree)
	missing := busy || !d.worktreeAvailable(worktree)
	items := []sidebarShortcut{
		{u.ContextMenuAction{ID: "source-control", Label: tr.ViewSourceControl(), Icon: "GitMergeIcon", Hint: hint(shortcuts.ViewSourceControl), Disabled: missing || !d.sourceControlEnabled(worktree)}, tool("source-control")},
		{u.ContextMenuAction{ID: "file-explorer", Label: tr.ViewFiles(), Icon: "FoldersIcon", Hint: hint(shortcuts.ViewFiles), Disabled: missing || !d.worktreeBrowsable(worktree)}, tool("file-explorer")},
		{u.ContextMenuAction{ID: "new-terminal", Label: tr.TabsNewTerminal(), Icon: "ComputerTerminal01Icon", Hint: hint(shortcuts.NewTerminal), Disabled: busy || !d.canCreateTerminal()}, d.createTerminal},
		{u.ContextMenuAction{ID: "new-browser", Label: tr.TabsNewBrowser(), Icon: "Globe02Icon", Hint: hint(shortcuts.NewBrowser), Disabled: busy || !d.browser.available}, d.createBrowser},
	}
	if runtime.GOOS == "darwin" {
		items = append(items, sidebarShortcut{u.ContextMenuAction{ID: "ios-simulator", Label: tr.SimulatorTitle(), Icon: "AppleIcon", Hint: hint(shortcuts.ViewSimulator), Disabled: busy}, d.openSimulatorTab})
	}
	return items
}

func runSidebarShortcut(items []sidebarShortcut, id string) {
	for _, item := range items {
		if item.ID == id && !item.Disabled {
			item.run()
			return
		}
	}
}

// sidebarLauncher fills a shown Sidebar that holds no tool or Tab.
func (d *desktop) sidebarLauncher(ctx *n.Context, session *c.ChatView) {
	t := d.theme
	items := d.sidebarShortcuts(session)
	// Separate filled rows centered in the panel, no wider than a menu needs.
	area := n.Box(ctx.Key("sidebar-launcher-area")).Fill().MinWidth(0).Padding(16).Center()
	servers := d.webServersFor(session.WorktreeID)
	// The hover tint goes over the rows' fill. Alone it would show the panel
	// through, which can end up the color of the resting row.
	fill := t.Tokens.Color("well")
	hoverFill := t.Tokens.Color("state-hover").Over(fill)
	area.Children(func() {
		n.Column(ctx.Key("sidebar-launcher-cards")).FillWidth().MaxWidth(320).MinWidth(0).Gap(12).Children(func() {
			list := n.Column(ctx.Key("sidebar-launcher")).FillWidth().MinWidth(0).Gap(6).Label(d.tr.ViewOpenInSidebar())
			list.Children(func() {
				for _, item := range items {
					key := ctx.Key(item.ID)
					row := t.ButtonBase(key, item.Disabled).Label(item.Label).FillWidth().MinWidth(0).Height(40).PaddingX(12).Gap(10).
						Radius(u.RadiusLG).Row().AlignItems(n.Center).Justify(n.Start).DimDisabled(false).
						Background(fill).
						FocusRing(true).FocusRingColor(t.Tokens.Color("ring"))
					if item.Disabled {
						row.Opacity(.4)
					} else if row.Hovered() || row.Pressed() {
						row.Background(hoverFill)
					}
					row.Children(func() {
						n.Icon(key, icons.Get(item.Icon, false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("icon")).AccessHidden(true)
						n.Text(key, item.Label).SingleLine().Grow(1).MinWidth(0).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("foreground"))
						if item.ID == "source-control" && !item.Disabled {
							d.sidebarLauncherChanges(key, session.WorktreeID)
						}
						if item.Hint != "" {
							n.Row(key).Height(22).Shrink(0).Center().PaddingX(6).Radius(u.RadiusMD).Background(t.Tokens.Color("state-hover")).AccessHidden(true).Children(func() {
								n.Text(key, item.Hint).SingleLine().FontSize(t.SmallFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
							})
						}
					})
					if row.Clicked() && !item.Disabled {
						item.run()
					}
				}
			})
			if len(servers) > 0 {
				d.sidebarLauncherServers(ctx, servers)
			}
		})
	})
}

// sidebarLauncherChanges shows the checkout's uncommitted line counts, so
// whether there is anything to review reads before opening Source Control.
func (d *desktop) sidebarLauncherChanges(ctx *n.Context, worktree string) {
	s := d.sourceWorktreeFor(worktree)
	if s.status == nil {
		return
	}
	stats := s.status.WorktreeLineStats
	if stats == nil || stats.Additions == 0 && stats.Deletions == 0 {
		return
	}
	t := d.theme
	n.Row(ctx.Key("changes")).Shrink(0).Gap(6).AlignItems(n.Center).Children(func() {
		if stats.Additions > 0 {
			n.Text(ctx, "+"+d.formatCount(stats.Additions)).FontSize(t.SmallFontSize()).FontFeatures("tnum").TextColor(t.Tokens.Color("git-added"))
		}
		if stats.Deletions > 0 {
			n.Text(ctx, "−"+d.formatCount(stats.Deletions)).FontSize(t.SmallFontSize()).FontFeatures("tnum").TextColor(t.Tokens.Color("git-deleted"))
		}
	})
}
