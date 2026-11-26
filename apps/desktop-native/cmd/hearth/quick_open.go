package main

import (
	"context"
	"path"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type quickOpenState struct {
	open, toggleSidebar        bool
	dialog                     u.DialogState
	command                    u.CommandState
	query, worktree, requested string
	cancel                     context.CancelFunc
	files                      c.FileSearchResult
	loading, failed            bool
	// chats are the Sidebar's conversations with their Projects, read once
	// when Quick Open opens rather than on every frame it draws.
	chats []quickOpenChat
	// search and deliver default to the Runtime client and the main thread;
	// tests replace them to control response order.
	search  func(ctx context.Context, worktree, query string) (c.FileSearchResult, error)
	deliver func(func())
}

type quickOpenChat struct {
	row     c.WorktreeAgentSummary
	project string
}

type quickOpenItem struct {
	id, label, detail, keywords, icon, context string
	run                                        func()
	drawIcon                                   func()
}

func (d *desktop) openQuickOpen() {
	s := &d.quickOpen
	if s.open || d.palette || d.runtimeRecovering {
		return
	}
	s.open, s.query = true, ""
	s.command = u.CommandState{}
	owners := map[string]string{}
	if d.data == nil {
		return
	}
	for _, project := range d.data.Projects {
		for _, w := range project.Worktrees {
			owners[w.ID] = project.Project.Name
		}
	}
	s.chats = s.chats[:0]
	for _, row := range d.sidebarNavigationRows() {
		s.chats = append(s.chats, quickOpenChat{row: row, project: owners[row.WorktreeID]})
	}
}

func (d *desktop) quickOpenDialog(ctx *n.Context) {
	s, t, tr := &d.quickOpen, d.theme, d.tr
	if !s.open {
		d.cancelQuickOpenFiles()
	}
	worktree, project := d.quickOpenWorktree()
	var choice func()
	t.DialogContent(ctx, &s.dialog, &s.open, u.DialogOptions{
		Title: tr.QuickSearchTitle(), Description: tr.QuickSearchDescription(),
		Width: 672, HideCloseButton: true,
	}, func(panel n.Element) {
		panel.Absolute().LeftPercent(50).TopPercent(20).TranslatePercent(-50, 0).Padding(0).Gap(0).Clip()
		worktreeID := ""
		if worktree != nil && worktree.Availability == "available" {
			worktreeID = worktree.ID
		}
		priorQuery := s.query
		items, actions := d.quickOpenItems(ctx, worktree, project)
		_, height := ctx.Size()
		status := ""
		switch {
		case s.loading:
			status = tr.QuickSearchSearchingFiles()
		case s.failed:
			status = tr.QuickSearchFileSearchFailed()
		case s.files.Incomplete:
			status = tr.QuickSearchResultsLimited()
		}
		chosen := t.Command(ctx, &s.command, &s.query, items, u.CommandOptions{
			Label: tr.QuickSearchPlaceholder(), Placeholder: tr.QuickSearchPlaceholder(), Empty: tr.QuickSearchNoResults(),
			Inline: true, NoFilter: true, HideEmpty: s.loading, Disabled: !s.open, PreferFirstResult: true,
			MaxHeight: min(height*.6, 512),
			AfterList: func() {
				if status != "" {
					n.Row(ctx).Role(n.RoleStatus).Label(status).FillWidth().Gap(8).Padding(8, 12).AlignItems(n.Center).
						FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
						if s.loading {
							t.Spinner(ctx, status).Size(14, 14).AccessHidden(true)
						}
						n.Text(ctx, status)
					})
				}
			},
		})
		if s.open {
			d.requestQuickOpenFiles(worktreeID, strings.TrimSpace(s.query))
			if s.query == priorQuery {
				choice = actions[chosen]
			} else {
				ctx.Invalidate()
			}
		}
	})
	if choice != nil {
		s.open = false
		d.cancelQuickOpenFiles()
		choice()
		ctx.Invalidate()
	}
}

func (d *desktop) quickOpenWorktree() (*c.Worktree, *c.ProjectWithWorktrees) {
	if d.data.Application.CurrentWorktreeID != nil {
		for i := range d.data.Projects {
			project := &d.data.Projects[i]
			for j := range project.Worktrees {
				worktree := &project.Worktrees[j]
				if worktree.ID == *d.data.Application.CurrentWorktreeID {
					return worktree, project
				}
			}
		}
	}
	return nil, nil
}

func (d *desktop) quickOpenItems(ctx *n.Context, worktree *c.Worktree, project *c.ProjectWithWorktrees) ([]u.CommandItem, map[string]func()) {
	s, t, tr := &d.quickOpen, d.theme, d.tr
	query := strings.TrimSpace(s.query)
	items := []u.CommandItem{}
	actions := map[string]func(){}
	appendGroup := func(group string, candidates []quickOpenItem, limit int, rank bool) {
		if query != "" && rank {
			candidates = core.RankQuickSearch(candidates, query, limit, func(item quickOpenItem) (string, string) {
				return item.label, strings.Join([]string{item.detail, item.keywords, item.context}, " ")
			})
		}
		for _, candidate := range candidates[:min(limit, len(candidates))] {
			items = append(items, u.CommandItem{ID: candidate.id, Group: group, Label: candidate.label, Disabled: candidate.run == nil, Content: func() {
				if candidate.drawIcon != nil {
					candidate.drawIcon()
				} else {
					n.Icon(ctx, icons.Get(candidate.icon, false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("muted-foreground"))
				}
				n.Column(ctx).Grow(1).MinWidth(0).Children(func() {
					n.Text(ctx, candidate.label).SingleLine()
					if candidate.detail != "" && candidate.detail != candidate.label {
						n.Text(ctx, candidate.detail).SingleLine().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
					}
				})
				width, _ := ctx.Size()
				if candidate.context != "" && width >= 640 {
					n.Text(ctx, candidate.context).SingleLine().MaxWidth(224).Shrink(0).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
				}
			}})
			actions[candidate.id] = candidate.run
		}
	}
	session := d.data.Session
	if worktree != nil && session != nil && session.WorktreeID == worktree.ID {
		var tabs, files []quickOpenItem
		openFiles := map[string]bool{}
		for _, tab := range session.Tabs {
			identity := tab.TabIdentity()
			if d.fileClose.pending && d.fileClose.tabID == identity.ID {
				continue
			}
			label, icon, detail := d.tabPresentation(tab)
			item := quickOpenItem{id: "tab:" + identity.ID, label: label, icon: icon, detail: detail,
				run: func() { d.closeQuickOpenSettings(ctx); d.activateChatTab(identity.ID) }}
			switch tab := tab.(type) {
			case *c.FileTab:
				if tab.ExternalPath == nil && identity.Status == "ready" {
					openFiles[tab.RelativePath] = true
				}
				item.drawIcon = func() { d.fileTabIcon(ctx, tab) }
			case *c.TerminalTab, *c.ChatTab:
				// Their kind stays searchable but is not shown: the icon already
				// names it, and an untranslated subtitle reads as debug output.
				item.keywords = identity.Kind
			}
			if session.ActiveTabID != nil && identity.ID == *session.ActiveTabID {
				tabs = append([]quickOpenItem{item}, tabs...)
			} else {
				tabs = append(tabs, item)
			}
		}
		if query != "" && query == s.requested && worktree.ID == s.worktree {
			for _, relative := range s.files.Matches {
				if !openFiles[relative] {
					files = append(files, quickOpenItem{id: "file:" + relative, label: path.Base(relative), detail: relative,
						drawIcon: func() { d.fileTabIcon(ctx, &c.FileTab{RelativePath: relative}) },
						run:      func() { d.closeQuickOpenSettings(ctx); d.openExplorerFile(d.explorerView(), relative) },
					})
				}
			}
		}
		appendGroup(tr.QuickSearchGroupsTabs(), tabs, 12, true)
		appendGroup(tr.QuickSearchGroupsFiles(), files, 40, false)
	}
	var commands []quickOpenItem
	if worktree != nil && project != nil && worktree.Availability == "available" && session != nil && session.WorktreeID == worktree.ID {
		where := project.Project.Name + " / " + worktreeName(*worktree)
		for _, resource := range []struct {
			id, label, icon string
			create          func()
			available       bool
		}{
			{"chat", tr.QuickSearchCommandsNewChat(), "Chat01Icon", d.createChat, true},
			{"terminal", tr.QuickSearchCommandsNewTerminal(), "ComputerTerminal01Icon", d.createTerminal, d.canCreateTerminal()},
			{"browser", tr.QuickSearchCommandsNewBrowser(), "Globe02Icon", d.createBrowser, d.browser.available},
		} {
			item := quickOpenItem{id: "command:new-" + resource.id, label: resource.label, context: where, icon: resource.icon, keywords: "new create " + resource.id}
			if resource.available {
				item.run = func() { d.closeQuickOpenSettings(ctx); resource.create() }
			}
			commands = append(commands, item)
		}
		commands = append(commands, quickOpenItem{id: "command:files", label: tr.QuickSearchCommandsFileExplorer(), icon: "Files01Icon", context: where, keywords: "files explorer sidebar", run: func() { d.quickOpenTool(ctx, "file-explorer") }})
		if project.Project.VCS == "git" {
			commands = append(commands, quickOpenItem{id: "command:git", label: tr.QuickSearchCommandsSourceControl(), icon: "GitMergeIcon", context: where, keywords: "git source control sidebar", run: func() { d.quickOpenTool(ctx, "source-control") }})
		}
	}
	commands = append(commands,
		quickOpenItem{id: "command:settings", label: tr.QuickSearchCommandsSettings(), icon: "Settings02Icon", keywords: "preferences settings", run: func() { d.showSettings(ctx) }},
		quickOpenItem{id: "command:sidebar", label: tr.QuickSearchCommandsToggleSidebar(), icon: "PanelLeftCloseIcon", keywords: "navigation left sidebar show hide", run: func() { d.closeQuickOpenSettings(ctx); s.toggleSidebar = true }},
	)
	appendGroup(tr.QuickSearchGroupsCommands(), commands, len(commands), true)
	var chats, projects []quickOpenItem
	for _, chat := range d.quickOpen.chats {
		row := chat.row
		title := row.Title
		if title == "" {
			title = tr.TabsNewChat()
		}
		item := quickOpenItem{id: "chat:" + row.Key(), label: title, icon: "AiBrain03Icon", keywords: row.Kind,
			run: func() { d.closeQuickOpenSettings(ctx); d.openSidebarChat(row) }}
		if row.Kind == "terminal" {
			item.icon = "ComputerTerminal01Icon"
		}
		item.detail = chat.project
		chats = append(chats, item)
	}
	for _, entry := range d.data.Projects {
		item := quickOpenItem{id: "project:" + entry.Project.ID, label: entry.Project.Name, detail: tr.QuickSearchNoMainWorktree(), keywords: entry.Project.RootPath, icon: "Folder01Icon"}
		if entry.Project.VCS == "git" {
			item.icon = "FolderGitTwoIcon"
		}
		// A Project opens its main checkout, where a new Chat starts by default.
		for _, candidate := range entry.Worktrees {
			if candidate.IsMainWorktree && candidate.Availability == "available" {
				item.detail, item.run = projectDisplayPath(entry), func() { d.closeQuickOpenSettings(ctx); d.selectWorktree(candidate.ID) }
			}
		}
		if project != nil && entry.Project.ID == project.Project.ID {
			projects = append([]quickOpenItem{item}, projects...)
		} else {
			projects = append(projects, item)
		}
	}
	appendGroup(tr.QuickSearchGroupsChats(), chats, 12, true)
	appendGroup(tr.QuickSearchGroupsProjects(), projects, 8, true)
	return items, actions
}

func (d *desktop) closeQuickOpenSettings(ctx *n.Context) {
	if d.settings.open {
		d.closeSettings(ctx)
	}
}

func (d *desktop) quickOpenTool(ctx *n.Context, tool string) {
	d.closeQuickOpenSettings(ctx)
	if d.data.Session != nil {
		d.openWorktreeTool(d.data.Session.WorktreeID, tool)
	}
}

func (d *desktop) cancelQuickOpenFiles() {
	s := &d.quickOpen
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.worktree, s.requested = "", ""
	s.loading, s.failed = false, false
	s.files = c.FileSearchResult{}
}

func (d *desktop) requestQuickOpenFiles(worktree, query string) {
	s := &d.quickOpen
	if worktree == s.worktree && query == s.requested {
		return
	}
	d.cancelQuickOpenFiles()
	if worktree == "" || query == "" {
		return
	}
	s.worktree, s.requested = worktree, query
	if len(utf16.Encode([]rune(query))) > 256 {
		s.failed = true
		return
	}
	s.loading = true
	if d.window != nil {
		d.window.Invalidate()
	}
	searchCtx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	go func() {
		debounce := time.NewTimer(100 * time.Millisecond)
		defer debounce.Stop()
		select {
		case <-searchCtx.Done():
			return
		case <-debounce.C:
		}
		search := s.search
		if search == nil {
			search = func(ctx context.Context, worktree, query string) (c.FileSearchResult, error) {
				return d.client.SearchFiles(ctx, worktree, query, 50)
			}
		}
		deliver := s.deliver
		if deliver == nil {
			deliver = mygo.RunOnMain
		}
		result, err := search(searchCtx, worktree, query)
		deliver(func() {
			// A response for a superseded query or a closed panel is dropped,
			// so Enter never opens a file from an older search.
			if searchCtx.Err() != nil || !s.open {
				return
			}
			s.loading, s.failed, s.files = false, err != nil, result
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}

// tabPresentation is a tab's display title, icon and secondary detail, shared
// by global search and the recent-tab switcher.
func (d *desktop) tabPresentation(tab c.WorktreeTab) (label, icon, detail string) {
	tr := d.tr
	label, icon = tab.TabIdentity().Title, "Files01Icon"
	switch tab := tab.(type) {
	case *c.FileTab:
		detail = tab.RelativePath
		if tab.ExternalPath != nil {
			detail = *tab.ExternalPath
		}
	case *c.GitDiffTab:
		icon, detail = "GitBranchIcon", tab.Source.Path
	case *c.BrowserTab:
		icon, detail = "Globe02Icon", tab.URL
		if page := d.browser.pages[browserKey{tab.WorktreeID, tab.ID}]; page != nil {
			label, detail = page.tab.Title, page.tab.URL
		}
		if label == "New Browser" {
			label = tr.TabsNewBrowser()
		}
	case *c.TerminalTab:
		icon, label = "ComputerTerminal01Icon", d.terminalDisplayTitle(tab)
		if label == "Terminal" {
			label = tr.TabsNewTerminal()
		}
	case *c.ChatTab:
		icon = "Chat01Icon"
		if view := d.chat.views[tab.ThreadID]; view != nil && view.snapshot != nil {
			label = view.snapshot.Thread.Title
		}
		if label == c.DefaultChatTitle {
			label = tr.TabsNewChat()
		}
	}
	return label, icon, detail
}
