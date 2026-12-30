package main

import (
	"context"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// The categories of Quick Open's results.
const (
	quickOpenAll      = "all"
	quickOpenChats    = "chats"
	quickOpenProjects = "projects"
)

type quickOpenState struct {
	open, toggleSidebar bool
	// category is one of the constants above. focusInput returns the focus to
	// the search field in the next frame, after a category was chosen.
	category                   string
	focusInput                 bool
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
	row     c.ChatSummary
	project string
}

type quickOpenItem struct {
	id, label, detail, keywords, icon string
	run                               func()
	drawIcon                          func()
	// trailingDetail puts detail at the row's end, up to this percentage of its
	// width, instead of under the label.
	trailingDetail float32
}

func (d *desktop) openQuickOpen() {
	s := &d.quickOpen
	if s.open || d.projectAddOpen || d.runtimeRecovering {
		return
	}
	s.open, s.query, s.category, s.focusInput = true, "", quickOpenAll, false
	s.command = u.CommandState{}
	owners := map[string]string{}
	if d.data == nil {
		return
	}
	for _, project := range d.namedProjects() {
		for _, w := range project.Worktrees {
			owners[w.ID] = project.Project.Name
		}
	}
	s.chats = s.chats[:0]
	for _, row := range d.sidebarNavigationRows(true) {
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
		Width: 672, HideCloseButton: true, Unpadded: true, AnimateHeight: true, HeightMotion: "motion-emphasis",
	}, func(panel n.Element) {
		// The top edge stays in place while the height follows the results.
		panel.Absolute().LeftPercent(50).TopPercent(20).TranslatePercent(-50, 0).Clip()
		priorQuery := s.query
		items, actions := d.quickOpenItems(ctx, worktree, project)
		_, height := ctx.Size()
		status := ""
		searching := s.loading && s.category == quickOpenAll
		switch {
		case s.category != quickOpenAll:
		case s.loading:
			status = tr.QuickSearchSearchingFiles()
		case s.failed:
			status = tr.QuickSearchFileSearchFailed()
		case s.files.Incomplete:
			status = tr.QuickSearchResultsLimited()
		}
		focusInput := s.focusInput
		s.focusInput = false
		chosen := t.Command(ctx, &s.command, &s.query, items, u.CommandOptions{
			Label: tr.QuickSearchPlaceholder(), Placeholder: tr.QuickSearchPlaceholder(), Empty: tr.QuickSearchNoResults(),
			Inline: true, NoFilter: true, HideEmpty: searching, Disabled: !s.open, PreferFirstResult: true, FadeEdges: true, Virtualize: true,
			Focus: focusInput, ListKey: s.category, InputFooter: func() { d.quickOpenCategories(ctx) },
			Step: func(delta int) {
				order := []string{quickOpenAll, quickOpenChats, quickOpenProjects}
				i := slices.Index(order, s.category)
				s.category = order[(i+delta+len(order))%len(order)]
			},
			// Below the panel's top and its search field, a short window keeps a margin.
			MaxHeight: min(height*.6, 512, height*.8-106),
			AfterList: func() {
				if status != "" {
					n.Row(ctx).Role(n.RoleStatus).Label(status).FillWidth().Gap(8).Padding(8, 12).AlignItems(n.Center).
						FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
						if searching {
							t.Spinner(ctx, status).Size(14, 14).AccessHidden(true)
						}
						n.Text(ctx, status)
					})
				}
			},
		})
		if s.open {
			// Only the category that shows files searches for them. The others
			// keep what was found, so going back with the same query shows it at once.
			if s.category == quickOpenAll {
				worktreeID := ""
				if worktree != nil && d.worktreeBrowsable(worktree.ID) {
					worktreeID = worktree.ID
				}
				d.requestQuickOpenFiles(worktreeID, strings.TrimSpace(s.query))
			}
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

// quickOpenCategories draws the choice of what Quick Open lists. Choosing a
// category keeps the query and gives the search field the focus back.
func (d *desktop) quickOpenCategories(ctx *n.Context) {
	s, t, tr := &d.quickOpen, d.theme, d.tr
	item := func(value, label string) u.ToggleGroupItem {
		return u.ToggleGroupItem{Value: value, Label: label, Render: func(c *n.Context) {
			n.Text(c, label).FontWeight(400).SingleLine()
		}}
	}
	spacing, segmented := float32(1), false
	n.Row(ctx).FillWidth().Padding(2, 12, 8, 12).Children(func() {
		t.ToggleGroupSingle(ctx, &s.category, []u.ToggleGroupItem{
			item(quickOpenAll, tr.QuickSearchCategoriesAll()),
			item(quickOpenChats, tr.QuickSearchGroupsChats()),
			item(quickOpenProjects, tr.QuickSearchGroupsProjects()),
		}, u.ToggleGroupOptions{
			Label: tr.QuickSearchCategoriesLabel(), Size: "sm", Controlled: true, Disabled: !s.open, Spacing: &spacing, Segmented: &segmented, SelectedFill: "state-active",
			OnValueChange: func(next []string) {
				// Pressing the chosen category again leaves it chosen.
				if len(next) > 0 {
					s.category = next[0]
				}
				s.focusInput = true
				ctx.Invalidate()
			},
		})
	})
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

// quickOpenItems lists the chosen category's results and what each one does.
func (d *desktop) quickOpenItems(ctx *n.Context, worktree *c.Worktree, project *c.ProjectWithWorktrees) ([]u.CommandItem, map[string]func()) {
	s, t, tr := &d.quickOpen, d.theme, d.tr
	query := strings.TrimSpace(s.query)
	items := []u.CommandItem{}
	actions := map[string]func(){}
	appendGroup := func(group string, candidates []quickOpenItem, limit int, rank bool) {
		if query != "" && rank {
			candidates = core.RankQuickSearch(candidates, query, limit, func(item quickOpenItem) (string, string) {
				return item.label, item.detail + " " + item.keywords
			})
		}
		for _, candidate := range candidates[:min(limit, len(candidates))] {
			items = append(items, u.CommandItem{ID: candidate.id, Group: group, Label: candidate.label, Disabled: candidate.run == nil, Content: func() {
				if candidate.drawIcon != nil {
					candidate.drawIcon()
				} else {
					n.Icon(ctx, icons.Get(candidate.icon, false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("icon"))
				}
				detail := func() n.Element {
					return n.Text(ctx, candidate.detail).SingleLine().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
				}
				n.Column(ctx).Grow(1).MinWidth(0).Children(func() {
					n.Text(ctx, candidate.label).SingleLine()
					if candidate.trailingDetail == 0 && candidate.detail != "" && candidate.detail != candidate.label {
						detail()
					}
				})
				if candidate.trailingDetail > 0 && candidate.detail != "" {
					detail().Shrink(0).MaxWidthPercent(candidate.trailingDetail)
				}
			}})
			actions[candidate.id] = candidate.run
		}
	}
	session := d.data.Session
	if s.category == quickOpenAll && worktree != nil && session != nil && session.WorktreeID == worktree.ID {
		var files []quickOpenItem
		if query != "" && query == s.requested && worktree.ID == s.worktree {
			for _, relative := range s.files.Matches {
				files = append(files, quickOpenItem{id: "file:" + relative, label: path.Base(relative), detail: relative,
					drawIcon: func() { d.fileTabIcon(ctx, &c.FileTab{RelativePath: relative}) },
					run:      func() { d.closeQuickOpenSettings(ctx); d.openExplorerFile(d.explorerView(), relative) },
				})
			}
		}
		appendGroup(tr.QuickSearchGroupsFiles(), files, 40, false)
	}
	var commands []quickOpenItem
	if worktree != nil && project != nil && worktree.Availability == "available" && session != nil && session.WorktreeID == worktree.ID {
		// Commands act on the presented Chat's view, so its Project and
		// Worktree need no label.
		for _, resource := range []struct {
			id, label, icon string
			create          func()
			available       bool
		}{
			{"chat", tr.QuickSearchCommandsNewChat(), "Chat01Icon", d.createChat, true},
			{"terminal", tr.QuickSearchCommandsNewTerminal(), "ComputerTerminal01Icon", d.createTerminal, d.canCreateTerminal()},
			{"browser", tr.QuickSearchCommandsNewBrowser(), "Globe02Icon", d.createBrowser, d.browser.available},
		} {
			item := quickOpenItem{id: "command:new-" + resource.id, label: resource.label, icon: resource.icon, keywords: "new create " + resource.id}
			if resource.available {
				item.run = func() { d.closeQuickOpenSettings(ctx); resource.create() }
			}
			commands = append(commands, item)
		}
		if d.worktreeBrowsable(worktree.ID) {
			commands = append(commands, quickOpenItem{id: "command:files", label: tr.ViewFiles(), icon: "FoldersIcon", keywords: "files explorer sidebar", run: func() { d.quickOpenTool(ctx, "file-explorer") }})
		}
		if project.Project.VCS == "git" {
			commands = append(commands, quickOpenItem{id: "command:git", label: tr.ViewSourceControl(), icon: "GitMergeIcon", keywords: "git source control sidebar", run: func() { d.quickOpenTool(ctx, "source-control") }})
		}
	}
	commands = append(commands,
		quickOpenItem{id: "command:settings", label: tr.QuickSearchCommandsSettings(), icon: "Settings02Icon", keywords: "preferences settings", run: func() { d.showSettings(ctx) }},
		quickOpenItem{id: "command:sidebar", label: tr.QuickSearchCommandsToggleSidebar(), icon: "PanelLeftCloseIcon", keywords: "navigation left sidebar show hide", run: func() { d.closeQuickOpenSettings(ctx); s.toggleSidebar = true }},
	)
	if s.category == quickOpenAll {
		appendGroup(tr.QuickSearchGroupsCommands(), commands, len(commands), true)
	}
	var chats, projects []quickOpenItem
	for _, chat := range d.quickOpen.chats {
		row := chat.row
		title := row.Title
		if title == "" {
			title = tr.TabsNewChat()
		}
		item := quickOpenItem{id: "chat:" + row.Key(), label: title, detail: chat.project, trailingDetail: 40, keywords: row.Kind,
			drawIcon: func() {
				// The Sidebar's mark is smaller than the other rows' icons, so it
				// is centered in their width to keep the labels aligned.
				n.Row(ctx).Size(16, 16).Shrink(0).AlignItems(n.Center).Justify(n.Center).TextColor(t.Tokens.Color("icon")).Children(func() {
					d.sidebarChatMark(ctx, row, true)
				})
			},
			run: func() { d.closeQuickOpenSettings(ctx); d.openSidebarChat(row) }}
		chats = append(chats, item)
	}
	for _, entry := range d.namedProjects() {
		item := quickOpenItem{id: "project:" + entry.Project.ID, label: entry.Project.Name, detail: tr.QuickSearchNoMainWorktree(), trailingDetail: 70, keywords: entry.Project.RootPath,
			drawIcon: func() {
				n.Box(ctx).Size(16, 16).Shrink(0).Center().TextColor(t.Tokens.Color("icon")).Children(func() {
					d.projectMark(ctx, entry.Project.ID, entry.Project.IconPreference, false)
				})
			}}
		// A Project opens its main checkout, where a new Chat starts by default.
		for _, candidate := range entry.Worktrees {
			if item.run == nil && candidate.IsMainWorktree && candidate.Availability == "available" {
				item.detail, item.run = projectDisplayPath(entry), func() { d.closeQuickOpenSettings(ctx); d.selectWorktree(candidate.ID) }
			}
		}
		if project != nil && entry.Project.ID == project.Project.ID {
			projects = append([]quickOpenItem{item}, projects...)
		} else {
			projects = append(projects, item)
		}
	}
	// A category of its own lists every match and needs no heading.
	switch s.category {
	case quickOpenChats:
		appendGroup("", chats, len(chats), true)
	case quickOpenProjects:
		appendGroup("", projects, len(projects), true)
	default:
		appendGroup(tr.QuickSearchGroupsChats(), chats, 12, true)
		appendGroup(tr.QuickSearchGroupsProjects(), projects, 8, true)
	}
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
		d.openViewTool(d.data.Session.WorktreeID, tool)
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
