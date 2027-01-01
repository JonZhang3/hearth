package main

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	intl "github.com/egoist/mygo/i18n"
	n "github.com/egoist/mygo/ui"
)

type archivedSettings struct {
	items                    []c.ArchivedChat
	failures                 []c.ArchivedChatHostFailure
	active, loading          bool
	pending                  map[string]bool
	generation               uint64
	query, project, provider string
	err                      error
	menus                    map[[2]string]*u.ContextMenuState
	dialog                   u.DialogState
	deleteOpen               bool
	deleteLabel              string
	deleteRows               []c.ArchivedChat
}

func archiveProviderKey(item c.ArchivedChat) string {
	if item.Thread.ProviderInstanceID == nil {
		return "unknown"
	}
	return "id:" + *item.Thread.ProviderInstanceID
}

func archiveRows(items []c.ArchivedChat, include func(c.ArchivedChat) bool) []c.ArchivedChat {
	var rows []c.ArchivedChat
	for _, item := range items {
		if include(item) {
			rows = append(rows, item)
		}
	}
	return rows
}

func archiveGroups(items []c.ArchivedChat, key func(c.ArchivedChat) string) [][]c.ArchivedChat {
	var groups [][]c.ArchivedChat
	index := map[string]int{}
	for _, item := range items {
		id := key(item)
		if i, ok := index[id]; ok {
			groups[i] = append(groups[i], item)
		} else {
			index[id] = len(groups)
			groups = append(groups, []c.ArchivedChat{item})
		}
	}
	return groups
}

func (d *desktop) archivedSettingsPage(ctx *n.Context, windowWidth float32) {
	s, t, tr := &d.archived, d.theme, d.tr
	if !s.active {
		s.active = true
		s.items, s.failures, s.err = nil, nil, nil
		if s.menus == nil {
			s.menus = map[[2]string]*u.ContextMenuState{}
		}
		d.loadArchivedChats(false)
	}
	n.Column(ctx).FillWidth().MinWidth(0).Gap(32).Children(func() {
		n.Row(ctx).FillWidth().Wrap().Gap(16).AlignItems(n.Center).Justify(n.SpaceBetween).Children(func() {
			title := n.Text(ctx, tr.SettingsArchiveTitle()).FontSize(t.UIFontSize * 2).FixedLineHeight(t.UIFontSize * 2.4).
				LetterSpacing(-.05 * t.UIFontSize).FontWeight(600).Role(n.RoleHeading).Level(1)
			if d.settings.reveal == "archived-chats" {
				title.TabStop(false).Focus().ScrollIntoView()
				d.settings.reveal = ""
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.SettingsArchiveDeleteAll(), Variant: u.ButtonDestructive,
				Disabled: s.anyPending(s.items) || s.loading || s.err != nil || len(s.failures) > 0 || len(s.items) == 0, Children: func() {
					n.Icon(ctx, icons.Get("Delete02Icon", false)).Size(14, 14)
					n.Text(ctx, tr.SettingsArchiveDeleteAll())
				}}).Clicked() {
				s.requestDelete(tr.SettingsArchiveAllChats(), s.items)
			}
		})
		label := tr.SettingsArchiveSearch()
		t.InputGroup(ctx, u.InputGroupOptions{Label: label}, func(g *u.InputGroupContent) {
			g.Addon(u.InlineStart, func() { n.Icon(ctx, icons.Get("Search01Icon", false)).Size(16, 16).AccessHidden(true) })
			g.Input(&s.query, u.FieldOptions{Label: label, Placeholder: label})
		}).FillWidth()
		d.archiveFilters(ctx, windowWidth)
		d.archiveLoadStatus(ctx)
		query := strings.TrimSpace(s.query)
		visible := archiveRows(s.items, func(item c.ArchivedChat) bool {
			return (s.project == "all" || "id:"+item.ProjectID == s.project) && (s.provider == "all" || s.provider == archiveProviderKey(item)) &&
				strings.Contains(strings.ToLower(item.Thread.Title), strings.ToLower(query))
		})
		if !s.loading && s.err == nil && len(s.failures) == 0 && len(visible) == 0 {
			label, icon := tr.SettingsArchiveEmpty(), "EmptyInboxIcon"
			if len(s.items) > 0 {
				label, icon = tr.SettingsArchiveNoResults(), "Search01Icon"
			}
			t.Empty(ctx).Padding(48, 24).Role(n.RoleStatus).Children(func() {
				t.EmptyHeader(ctx).Children(func() {
					t.EmptyMedia(ctx, true).Size(40, 40).Children(func() {
						n.Icon(ctx, icons.Get(icon, false)).Size(20, 20).AccessHidden(true)
					})
					t.EmptyDescription(ctx, label)
				})
			})
		}
		for _, group := range archiveGroups(visible, func(row c.ArchivedChat) string { return row.ProjectID }) {
			d.archiveProject(ctx, group)
		}
		d.archiveDeleteDialog(ctx)
	})
}

func (d *desktop) archiveFilters(ctx *n.Context, windowWidth float32) {
	s, t, tr := &d.archived, d.theme, d.tr
	if s.project == "" {
		s.project = "all"
	}
	if s.provider == "" {
		s.provider = "all"
	}
	projectOptions := []u.SelectOption{{Value: "all", Label: tr.SettingsArchiveAllProjects()}}
	providerOptions := []u.SelectOption{{Value: "all", Label: tr.SettingsArchiveAllProviders()}}
	providerIcons := map[string]*string{}
	for _, group := range archiveGroups(s.items, func(row c.ArchivedChat) string { return row.ProjectID }) {
		id := group[0].ProjectID
		projectOptions = append(projectOptions, u.SelectOption{Value: "id:" + id, Label: d.archiveProjectName(group[len(group)-1])})
	}
	for _, group := range archiveGroups(s.items, archiveProviderKey) {
		item := group[len(group)-1]
		key, label := archiveProviderKey(item), d.archiveProviderName(item)
		providerIcons[key] = item.ProviderKind
		providerOptions = append(providerOptions, u.SelectOption{Value: key, Label: label, Render: func(c *n.Context, _ n.Element) {
			d.archiveProviderIcon(c, item.ProviderKind)
			n.Text(c, label).SingleLine().MinWidth(0).Grow(1)
		}})
	}
	container := n.Row(ctx).FillWidth().Gap(8).Justify(n.Start)
	if windowWidth < 640 {
		container.Column()
	} else {
		container.Wrap()
	}
	container.Children(func() {
		// The Select API returns its trigger, so size a wrapper to control the
		// outer layout, including when the window is too narrow for both fields.
		field := func(key string, render func()) {
			box := n.Column(ctx.Key(key)).MinWidth(0)
			if windowWidth < 640 {
				box.FillWidth()
			} else {
				box.Width(192).MaxWidthPercent(100).Shrink(0)
			}
			box.Children(render)
		}
		field("archive-project", func() {
			t.SelectChoiceWithOptions(ctx, &s.project, projectOptions, u.SelectChoiceOptions{Label: tr.SettingsArchiveAllProjects(), MatchTriggerWidth: true})
		})
		field("archive-provider", func() {
			t.SelectChoiceWithOptions(ctx, &s.provider, providerOptions, u.SelectChoiceOptions{Label: tr.SettingsArchiveAllProviders(), MatchTriggerWidth: true, RenderValue: func(c *n.Context, label string) {
				d.archiveProviderIcon(c, providerIcons[s.provider])
				n.Text(c, label).SingleLine().MinWidth(0).Grow(1)
			}})
		})
	})
}

func (d *desktop) archiveProjectName(row c.ArchivedChat) string {
	if row.ProjectID == c.StandaloneProjectID {
		return d.tr.NavigationChats()
	}
	if row.ProjectName == "" {
		return d.tr.SettingsArchiveUnknownProject()
	}
	return row.ProjectName
}

func (d *desktop) archiveProviderName(row c.ArchivedChat) string {
	if row.ProviderName == "" {
		return d.tr.NavigationAgentProviderUnknown()
	}
	return row.ProviderName
}

func (d *desktop) archiveProviderIcon(ctx *n.Context, kind *string) {
	if kind != nil && *kind != "" {
		assets.ProviderLogo(ctx, *kind, d.theme.Tokens.Dark).Size(14, 14).Shrink(0).AccessHidden(true)
	}
}

func (d *desktop) archiveProject(ctx *n.Context, group []c.ArchivedChat) {
	s, t := &d.archived, d.theme
	item := group[0]
	projectRows := archiveRows(s.items, func(row c.ArchivedChat) bool { return row.ProjectID == item.ProjectID })
	n.Column(ctx.Key(item.ProjectID)).FillWidth().Gap(12).Children(func() {
		n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
			n.Icon(ctx, icons.Get("Folder01Icon", false)).Size(14, 14).Shrink(0)
			n.Text(ctx, d.archiveProjectName(item)).Grow(1).MinWidth(0).SingleLine().FontWeight(500).Role(n.RoleHeading).Level(2)
			n.Text(ctx, strconv.Itoa(len(group))).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
			d.archiveGroupMenu(ctx, [2]string{item.ProjectID, ""}, item.ProjectName, projectRows)
		})
		for _, rows := range archiveGroups(group, archiveProviderKey) {
			identity := rows[0]
			key := archiveProviderKey(identity)
			n.Column(ctx.Key(key)).FillWidth().PaddingX(16).Radius(u.RadiusLG).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("card")).Children(func() {
				n.Row(ctx).FillWidth().PaddingY(8).Gap(8).AlignItems(n.Center).Children(func() {
					d.archiveProviderIcon(ctx, identity.ProviderKind)
					n.Text(ctx, d.archiveProviderName(identity)).Grow(1).MinWidth(0).SingleLine().Role(n.RoleHeading).Level(3).TextColor(t.Tokens.Color("muted-foreground"))
					d.archiveGroupMenu(ctx, [2]string{item.ProjectID, key}, item.ProjectName+" / "+identity.ProviderName, archiveRows(projectRows, func(row c.ArchivedChat) bool { return archiveProviderKey(row) == key }))
				})
				for i, row := range rows {
					if i > 0 {
						n.Box(ctx.Key("divider:" + row.Thread.ID)).FillWidth().Height(1).Background(t.Tokens.Color("edge"))
					}
					d.archiveChatRow(ctx, row)
				}
			})
		}
	})
}

func (d *desktop) archiveGroupMenu(ctx *n.Context, key [2]string, label string, rows []c.ArchivedChat) {
	s, t, tr := &d.archived, d.theme, d.tr
	menu := s.menus[key]
	if menu == nil {
		menu = &u.ContextMenuState{AlignEnd: true}
		s.menus[key] = menu
	}
	disabled := s.anyPending(rows) || s.err != nil || d.archiveProjectIncomplete(key[0]) || s.loading
	button := t.Button(ctx.Key(key), u.ButtonOptions{Label: tr.SettingsArchiveActions(), Variant: u.ButtonGhost, Size: "icon", Disabled: disabled, Expanded: menu.Open, Children: func() {
		n.Icon(ctx, icons.Get("MoreHorizontalIcon", false)).Size(14, 14)
	}})
	if disabled {
		menu.Open = false
	}
	if t.ContextMenu(ctx, menu, button, []u.ContextMenuAction{{ID: "delete", Label: tr.SettingsArchiveDeleteGroup(), Icon: "Delete02Icon", Destructive: true, Disabled: disabled}}) == "delete" && !disabled {
		s.requestDelete(label, rows)
	}
}

func (d *desktop) archiveChatRow(ctx *n.Context, row c.ArchivedChat) {
	s, t, tr := &d.archived, d.theme, d.tr
	n.Row(ctx.Key(row.Thread.ID)).FillWidth().PaddingY(12).Gap(12).AlignItems(n.Center).Children(func() {
		n.Column(ctx).Grow(1).MinWidth(0).Children(func() {
			n.Text(ctx, row.Thread.Title).FillWidth().SingleLine()
			date := ""
			if row.Thread.ArchivedAt != nil {
				if stamp, err := time.Parse(time.RFC3339Nano, *row.Thread.ArchivedAt); err == nil {
					date = intl.FormatDate(tr.Locale, stamp.Local(), intl.DateOptions{Skeleton: "yMd"}) + " " +
						intl.FormatDate(tr.Locale, stamp.Local(), intl.DateOptions{Skeleton: "jms"})
				}
			}
			n.Text(ctx, row.WorktreeName+" · "+date).FillWidth().FontSize(t.CaptionFontSize()).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
		})
		if t.Button(ctx, u.ButtonOptions{Label: tr.SettingsArchiveDeleteOne(), Variant: u.ButtonGhost, Size: "icon", Disabled: s.pending[row.Thread.ID], Children: func() {
			n.Icon(ctx, icons.Get("Delete02Icon", false)).Size(14, 14)
		}}).Clicked() {
			s.requestDelete(row.Thread.Title, []c.ArchivedChat{row})
		}
		if t.Button(ctx, u.ButtonOptions{Label: tr.SettingsArchiveRestore(), Variant: u.ButtonSecondary, Disabled: s.pending[row.Thread.ID]}).Clicked() {
			d.restoreArchivedChat(row)
		}
	})
}

func (s *archivedSettings) anyPending(rows []c.ArchivedChat) bool {
	return slices.ContainsFunc(rows, func(row c.ArchivedChat) bool { return s.pending[row.Thread.ID] })
}

func (s *archivedSettings) beginMutation(rows []c.ArchivedChat) bool {
	if len(rows) == 0 || s.anyPending(rows) {
		return false
	}
	if s.pending == nil {
		s.pending = make(map[string]bool)
	}
	for _, row := range rows {
		s.pending[row.Thread.ID] = true
	}
	return true
}

func (s *archivedSettings) requestDelete(label string, rows []c.ArchivedChat) {
	s.deleteLabel, s.deleteRows, s.deleteOpen = label, slices.Clone(rows), true
}

func (s *archivedSettings) beginDelete() []c.ArchivedChat {
	rows := s.deleteRows
	if !s.deleteOpen || !s.beginMutation(rows) {
		return nil
	}
	s.deleteOpen = false
	return rows
}

func (d *desktop) archiveDeleteDialog(ctx *n.Context) {
	s, t, tr := &d.archived, d.theme, d.tr
	opts := u.AlertDialogOptions{Title: tr.SettingsArchiveDeleteTitle(), Description: tr.SettingsArchiveDeleteDescription(len(s.deleteRows), s.deleteLabel)}
	t.AlertDialogContent(ctx, &s.dialog, &s.deleteOpen, opts, func(_ n.Element) {
		t.AlertDialogHeader(ctx, opts, nil, func() {
			t.AlertDialogTitle(ctx, opts.Title)
			t.AlertDialogDescription(ctx, opts.Description)
		})
		t.AlertDialogFooter(ctx, opts).Children(func() {
			t.AlertDialogCancel(ctx, &s.deleteOpen, opts, u.ButtonOptions{Label: tr.CommonCancel()})
			if t.AlertDialogAction(ctx, &s.deleteOpen, opts, u.ButtonOptions{Label: tr.SettingsArchiveDeleteOne(), Disabled: !s.deleteOpen || s.anyPending(s.deleteRows)}, true).Clicked() {
				d.deleteArchivedChats()
			}
		})
	})
}

func (d *desktop) archiveLoadStatus(ctx *n.Context) {
	s, t, tr := &d.archived, d.theme, d.tr
	if len(s.failures) > 0 {
		t.Alert(ctx, u.AlertOptions{Variant: u.AlertWarning, Content: func() {
			t.AlertTitle(ctx, tr.SettingsArchiveUnavailableHosts())
			t.AlertDescription(ctx, u.AlertWarning, tr.SettingsArchiveIncompleteList())
			n.Column(ctx).FillWidth().Padding(12, 0, 0).Gap(4).Role(n.RoleList).Children(func() {
				for _, failure := range s.failures {
					n.Text(ctx.Key(failure.ConnectionProfileID), d.archiveHostLabel(failure.ConnectionProfileID)+": "+tr.UserError(&c.RuntimeError{Code: failure.Code, Message: failure.Message}, "userErrors.ssh")).FillWidth().Role(n.RoleListItem)
				}
			})
		}, Action: func() {
			label := tr.CommonRefresh()
			if slices.ContainsFunc(s.failures, func(failure c.ArchivedChatHostFailure) bool { return failure.Code == "SSH_CONNECTION_REQUIRED" }) {
				label = tr.SshConnect()
			}
			if t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Disabled: s.loading}).Clicked() {
				d.loadArchivedChats(true)
			}
		}})
	}
	if s.err != nil {
		n.Row(ctx).FillWidth().AlignItems(n.Center).Gap(8).Children(func() {
			n.Box(ctx).Grow(1).MinWidth(0).Children(func() { d.errorNotice(ctx, s.err, "userErrors.chat") })
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonRefresh(), Variant: u.ButtonGhost}).Clicked() {
				d.loadArchivedChats(true)
			}
		})
	}
	if s.loading && len(s.items) == 0 && len(s.failures) == 0 {
		n.Text(ctx, tr.SettingsArchiveLoading()).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
	}
}

func (d *desktop) archiveHostLabel(id string) string {
	if d.data != nil {
		for _, p := range d.data.Projects {
			if p.HostBindings == nil {
				continue
			}
			for _, b := range *p.HostBindings {
				if b.Host.Kind == "ssh" && b.Host.ConnectionProfileID != nil && *b.Host.ConnectionProfileID == id && b.Label != nil {
					return *b.Label
				}
			}
		}
	}
	return id
}

func (d *desktop) archiveProjectIncomplete(project string) bool {
	if d.data == nil {
		return false
	}
	for _, p := range d.data.Projects {
		if p.Project.ID != project {
			continue
		}
		for _, host := range projectSSHHosts(p) {
			if slices.ContainsFunc(d.archived.failures, func(f c.ArchivedChatHostFailure) bool { return f.ConnectionProfileID == host }) {
				return true
			}
		}
	}
	return false
}

// A nil selection authenticates the complete list. Mutations authorize only
// the hosts owning the Worktrees included in the confirmed operation.
func (d *desktop) authorizeArchive(rows []c.ArchivedChat) func() {
	hosts := []string{}
	if d.data != nil {
		worktrees := map[string]bool{}
		for _, row := range rows {
			worktrees[row.Thread.WorktreeID] = true
		}
		for _, p := range d.data.Projects {
			if p.HostBindings == nil {
				continue
			}
			for _, b := range *p.HostBindings {
				if b.Host.Kind != "ssh" || b.Host.ConnectionProfileID == nil {
					continue
				}
				id := *b.Host.ConnectionProfileID
				if !slices.Contains(hosts, id) && (rows == nil || slices.ContainsFunc(p.Worktrees, func(w c.Worktree) bool { return worktrees[w.ID] && w.BindingID != nil && *w.BindingID == b.ID })) {
					hosts = append(hosts, id)
				}
			}
		}
	}
	return d.authorizeSSH(hosts)
}

func (d *desktop) leaveArchivedSettings() {
	s := &d.archived
	s.active, s.loading, s.deleteOpen = false, false, false
	s.dialog = u.DialogState{}
	s.generation++
	for _, menu := range s.menus {
		menu.Open = false
	}
}

// loadArchivedChats lists the archived Chats of every host. Only connect, which
// is the person's own request, may connect an SSH host and ask for a sign-in;
// otherwise a host that is not connected is listed as unavailable.
func (d *desktop) loadArchivedChats(connect bool) {
	s := &d.archived
	s.generation++
	generation := s.generation
	s.loading, s.err = true, nil
	release := func() {}
	if connect {
		release = d.authorizeArchive(nil)
	}
	go func() {
		var result c.ArchivedChatListResult
		err := d.client.Request(context.Background(), "chat.archived.list", c.ArchivedChatListInput{ConnectedOnly: !connect}, &result)
		mygo.RunOnMain(func() {
			release()
			if s.generation != generation {
				return
			}
			s.loading, s.err = false, err
			if err == nil {
				s.items, s.failures = result.Items, result.Failures
				if !slices.ContainsFunc(s.items, func(row c.ArchivedChat) bool { return "id:"+row.ProjectID == s.project }) {
					s.project = "all"
				}
				if !slices.ContainsFunc(s.items, func(row c.ArchivedChat) bool { return archiveProviderKey(row) == s.provider }) {
					s.provider = "all"
				}
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) restoreArchivedChat(item c.ArchivedChat) {
	s := &d.archived
	rows := []c.ArchivedChat{item}
	if d.worktreeBusy(item.Thread.WorktreeID) || !s.beginMutation(rows) {
		return
	}
	release := d.authorizeArchive(rows)
	d.enqueueWorktreeOperation(item.Thread.WorktreeID, func(ctx context.Context) (*c.ChatView, error) {
		result, err := d.client.ManageChat(ctx, c.ChatManageInput{Action: "restore", ThreadID: item.Thread.ID})
		if err != nil {
			return nil, err
		}
		return result.ChatView, nil
	}, func(err error) {
		release()
		delete(s.pending, item.Thread.ID)
		if err != nil {
			d.toastError(d.tr.ErrorTitlesRestoreChat(), err, "userErrors.chat")
		} else {
			s.items = slices.DeleteFunc(s.items, func(row c.ArchivedChat) bool { return row.Thread.ID == item.Thread.ID })
			d.invalidateSidebarHistory(item.Thread.WorktreeID)
		}
		if s.active && (err == nil || len(s.items) == 0) {
			d.loadArchivedChats(false)
		}
	})
}

func (d *desktop) deleteArchivedChats() {
	s := &d.archived
	rows := s.beginDelete()
	if rows == nil {
		return
	}
	release := d.authorizeArchive(rows)
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.Thread.ID)
	}
	d.runCloseWork(func() {
		var result c.ArchivedChatDeleteResult
		err := d.client.Request(context.Background(), "chat.archived.delete", c.ArchivedChatDeleteInput{ThreadIDs: ids}, &result)
		mygo.RunOnMain(func() {
			release()
			for _, row := range rows {
				delete(s.pending, row.Thread.ID)
			}
			if err != nil {
				d.toastError(d.tr.ErrorTitlesDeleteChats(), err, "userErrors.chat")
			} else {
				s.items = slices.DeleteFunc(s.items, func(row c.ArchivedChat) bool { return slices.Contains(result.Deleted, row.Thread.ID) })
				if len(result.Failures) > 0 {
					var messages []string
					for _, f := range result.Failures {
						messages = append(messages, d.tr.UserError(errors.New(f.Message), "userErrors.chat"))
					}
					d.toasts.Show(u.ToastError, d.tr.SettingsArchivePartialFailure(len(messages)), u.ToastOptions{Description: strings.Join(messages, "; ")})
				}
				for _, row := range rows {
					if slices.Contains(result.Deleted, row.Thread.ID) {
						d.invalidateSidebarHistory(row.Thread.WorktreeID)
					}
				}
				// A Worktree whose checkout is gone leaves the list with its last Chat.
				d.rereadProjects()
			}
			if s.active && (err == nil || len(s.items) == 0) {
				d.loadArchivedChats(false)
			}
			d.window.Invalidate()
		})
	})
}
