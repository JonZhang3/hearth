package main

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// hearthmateMcpView is the group with the MCP servers of the role whose page is open.
// Each role gets a new one, so an answer that comes late changes nothing.
type hearthmateMcpView struct {
	id   string
	list *c.HearthmateMcp
	err  error

	menu  u.ContextMenuState
	menus map[string]*u.ContextMenuState // By name.

	picker hearthmateMcpCopy

	// chosen is the server that one of the questions is about.
	chosen                  c.HearthmateMcpServer
	removing, allowing      bool
	removeState, allowState u.DialogState
}

// hearthmateMcpReveal scrolls the page of a role to the group.
const hearthmateMcpReveal = "hearthmate-mcp"

// hearthmateMcpCopy is the dialog that offers the servers the agents have already.
type hearthmateMcpCopy struct {
	open, busy bool
	dialog     u.DialogState
	picked     map[string]bool // By the key of mcpCopySource.
	failure    i18n.UserMessage
}

// mcpCopySource is a server to copy, as one of the agents that have it lists it.
type mcpCopySource struct {
	key, provider string
	server        c.McpServer
}

// hearthmateMcpRequest asks the Runtime about the servers of the open page's role, and
// then calls done if that page is still open. The list shows the answer.
func (d *desktop) hearthmateMcpRequest(method string, request c.HearthmateMcpRequest, done func(err error)) {
	v := d.settings.providers.agentModels.mcp
	request.ID = v.id
	work := func() {
		var list c.HearthmateMcp
		err := d.client.Request(context.Background(), method, request, &list)
		mygo.RunOnMain(func() {
			if err == nil {
				v.list, v.err = &list, nil
			}
			if done != nil && d.settings.providers.agentModels.mcp == v {
				done(err)
			}
			d.window.Invalidate()
		})
	}
	if method == c.HearthmateMcpListMethod {
		go work() // Quitting need not wait for what only reads.
	} else {
		d.runCloseWork(work)
	}
}

func (d *desktop) loadHearthmateMcp() {
	v := d.settings.providers.agentModels.mcp
	if v == nil || d.client == nil {
		return
	}
	d.hearthmateMcpRequest(c.HearthmateMcpListMethod, c.HearthmateMcpRequest{}, func(err error) { v.err = err })
}

// openHearthmateMcp shows the page of a role because of one of its servers.
func (d *desktop) openHearthmateMcp(ctx *n.Context, mate string) {
	d.selectSettingsSection(agentModelsPage, "")
	d.showSettings(ctx)
	d.settings.providers.agentModels.opening, d.settings.reveal = mate, hearthmateMcpReveal
	ctx.Invalidate()
}

// hearthmateMcp shows the MCP servers that only this role has, below its Skills.
func (d *desktop) hearthmateMcp(ctx *n.Context, row *agentModelSetting) {
	s, t, tr := &d.settings.providers.agentModels, d.theme, d.tr
	settings := d.settings.providers.settings
	if row.ID == "" || settings == nil || !slices.ContainsFunc(settings.AgentModels, func(model c.AgentModel) bool { return model.ID == row.ID }) {
		return
	}
	if s.mcp == nil || s.mcp.id != row.ID {
		s.mcp = &hearthmateMcpView{id: row.ID, menus: map[string]*u.ContextMenuState{}, menu: u.ContextMenuState{FitContent: true, AlignEnd: true}}
		d.subscribeMcp()
		d.loadHearthmateMcp()
	}
	v := s.mcp
	n.Column(ctx.Key("mcp")).FillWidth().Gap(8).Children(func() {
		n.Row(ctx).FillWidth().AlignItems(n.Center).Children(func() {
			title := n.Text(ctx, "MCP").Grow(1).FontWeight(500).Role(n.RoleHeading).Level(2)
			if d.settings.reveal == hearthmateMcpReveal && v.list != nil {
				title.Focus().ScrollIntoView(n.ScrollIntoViewOptions{Block: n.ScrollStart})
				d.settings.reveal = ""
			}
			add := t.Button(ctx.Key("add"), u.ButtonOptions{Label: tr.SettingsProvidersAgentModelsMcpAdd(), Variant: u.ButtonGhost, Disabled: v.list == nil || v.list.Unreadable, Children: func() {
				n.Icon(ctx, icons.Get("Add01Icon", false)).Size(16, 16).AccessHidden(true)
				n.Text(ctx, tr.CommonAdd())
			}}).TextColor(t.Tokens.Color("muted-foreground"))
			switch t.ContextMenu(ctx, &v.menu, add, []u.ContextMenuAction{
				{ID: "copy", Label: tr.SettingsProvidersAgentModelsMcpCopy(), Icon: "McpServerIcon"},
				{ID: "new", Label: tr.SettingsProvidersAgentModelsSkillsNew(), Icon: "PencilEdit02Icon"},
			}) {
			case "copy":
				v.picker = hearthmateMcpCopy{open: true, picked: map[string]bool{}}
				d.loadSettingsMcp(true)
			case "new":
				d.openHearthmateMcpEditor(ctx, c.HearthmateMcpServer{})
			}
		})
		if v.err != nil {
			d.errorNotice(ctx, v.err, "userErrors.settings")
		}
		n.Column(ctx).FillWidth().Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).Clip().Children(func() {
			if v.list != nil && v.list.Unreadable {
				n.Row(ctx.Key("unreadable")).FillWidth().Padding(10, 8, 10, 16).Gap(12).AlignItems(n.Center).Children(func() {
					n.Text(ctx, tr.SettingsProvidersAgentModelsMcpUnreadable()).Wrap().Grow(1).MinWidth(0).TextColor(t.Tokens.Color("destructive"))
					if t.Button(ctx, u.ButtonOptions{Label: tr.SettingsSkillsReveal(), Variant: u.ButtonOutline, Size: "sm"}).Shrink(0).Clicked() {
						d.revealHearthmateMcp()
					}
				})
				return
			}
			if v.list == nil || len(v.list.Servers) == 0 {
				n.Text(ctx, tr.SettingsProvidersAgentModelsMcpEmpty()).Wrap().Padding(12, 16).TextColor(t.Tokens.Color("muted-foreground"))
				return
			}
			for i, server := range v.list.Servers {
				if i > 0 {
					d.providerSettingsDivider(ctx.Key("edge:" + server.Name))
				}
				d.hearthmateMcpRow(ctx.Key("server:"+server.Name), server)
			}
		})
	})
	d.hearthmateMcpCopyDialog(ctx)
	d.hearthmateMcpQuestions(ctx)
	d.mcpEditorDialog(ctx)
	d.mcpOAuthDialog(ctx)
}

// hearthmateMcpRow is one server. Activating it opens its settings.
func (d *desktop) hearthmateMcpRow(ctx *n.Context, server c.HearthmateMcpServer) {
	v, t, tr := d.settings.providers.agentModels.mcp, d.theme, d.tr
	muted := t.Tokens.Color("muted-foreground")
	row := n.Row(ctx).FillWidth().PaddingEnd(8).Gap(8).AlignItems(n.Center)
	row.Children(func() {
		open := t.ButtonBase(ctx.Key("open"), server.Config == nil).Label(server.Name).Row().Grow(1).MinWidth(0).Padding(10, 0, 10, 16).Gap(12).AlignItems(n.Center).FontWeight(400)
		if server.Config != nil && (row.Hovered() || open.FocusVisible()) {
			row.Background(t.Tokens.Color("state-hover"))
		}
		open.Children(func() {
			n.Icon(ctx, icons.Get("McpServerIcon", false)).Size(16, 16).Shrink(0).AccessHidden(true)
			n.Text(ctx, server.Name).SingleLine().FontWeight(500).MaxWidthPercent(50).Shrink(0)
			n.Text(ctx, mcpTargetText(server.Config)).SingleLine().Grow(1).MinWidth(0).TextColor(muted)
		})
		if open.Clicked() {
			d.openHearthmateMcpEditor(ctx, server)
		}
		problem := ""
		switch server.State {
		case c.HearthmateMcpReady:
			if server.Config.Type == "http" {
				d.mcpAuthorization(ctx.Key("auth"), server.ManagedID, server.Name, server.AuthState, false)
			}
		case c.HearthmateMcpApproval:
			n.Text(ctx, tr.SettingsProvidersAgentModelsMcpReview()).SingleLine().Shrink(0).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("warning-foreground"))
			if t.Button(ctx.Key("review"), u.ButtonOptions{Label: tr.SettingsProvidersAgentModelsMcpCheck(), Variant: u.ButtonOutline, Size: "sm"}).Shrink(0).Description(server.Name).Clicked() {
				v.chosen, v.allowing = server, true
			}
		case c.HearthmateMcpOff:
			n.Text(ctx, tr.SettingsMcpDisabled()).SingleLine().Shrink(0).FontSize(t.CaptionFontSize()).TextColor(muted)
		case c.HearthmateMcpSecretMissing:
			problem = tr.SettingsProvidersAgentModelsMcpMissingSecret(server.Detail)
		case c.HearthmateMcpVariableMissing:
			problem = tr.SettingsProvidersAgentModelsMcpMissingVariable(server.Detail)
		case c.HearthmateMcpCommandMissing:
			problem = tr.SettingsProvidersAgentModelsMcpMissingCommand(server.Detail)
		default:
			problem = tr.SettingsProvidersAgentModelsMcpInvalid()
		}
		if problem != "" {
			n.Text(ctx.Key("problem"), problem).SingleLine().MaxWidthPercent(50).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("warning-foreground"))
		}
		menu := v.menus[server.Name]
		if menu == nil {
			menu = &u.ContextMenuState{FitContent: true, AlignEnd: true}
			v.menus[server.Name] = menu
		}
		more := t.Button(ctx.Key("more"), u.ButtonOptions{Label: tr.CommonMoreActions(), Variant: u.ButtonGhost, Size: "icon", Children: func() {
			n.Icon(ctx, icons.Get("MoreHorizontalIcon", false)).Size(16, 16).AccessHidden(true)
		}}).Description(server.Name).TextColor(muted)
		switch t.ContextMenu(ctx, menu, more, []u.ContextMenuAction{
			{ID: "edit", Label: tr.SettingsProvidersAgentModelsSkillsEdit(), Icon: "PencilEdit02Icon", Disabled: server.Config == nil},
			{ID: "reveal", Label: tr.SettingsSkillsReveal(), Icon: "FolderOpenIcon"},
			{},
			{ID: "remove", Label: tr.SettingsProvidersAgentModelsMcpRemove(), Icon: "Delete02Icon", Destructive: true},
		}) {
		case "edit":
			d.openHearthmateMcpEditor(ctx, server)
		case "reveal":
			d.revealHearthmateMcp()
		case "remove":
			v.chosen, v.removing = server, true
		}
	})
}

// mcpTargetText is the address of a server, or the command that starts it.
func mcpTargetText(config *c.McpConfig) string {
	switch {
	case config == nil:
		return ""
	case config.Type == "http":
		return config.URL
	}
	return mcpCommandLine(*config)
}

// mcpCommandLine is the whole command of a server. What could hide a part of it from
// the reader, such as spaces at an end or characters without a shape, is written out.
func mcpCommandLine(config c.McpConfig) string {
	words := []string{mcpPlainWord(config.Command)}
	for _, argument := range config.Args {
		words = append(words, mcpPlainWord(argument))
	}
	return strings.Join(words, " ")
}

func mcpPlainWord(word string) string {
	if word == "" || strings.ContainsFunc(word, func(r rune) bool { return r == '"' || unicode.IsSpace(r) || !unicode.IsPrint(r) }) {
		return strconv.Quote(word)
	}
	return word
}

// revealHearthmateMcp shows mcp.json in the system's file manager, or the folder of the
// role as long as it has no such file.
func (d *desktop) revealHearthmateMcp() {
	path := d.settings.providers.agentModels.mcp.list.File
	go func() {
		if openNativePath(path, true) != nil && openNativePath(filepath.Dir(path), false) != nil {
			mygo.RunOnMain(func() {
				d.toasts.Show(u.ToastError, d.tr.SettingsProvidersAgentModelsMcpRevealFailed(), u.ToastOptions{})
				d.window.Invalidate()
			})
		}
	}()
}

// openHearthmateMcpEditor opens the form for a new server, or for one of the role.
func (d *desktop) openHearthmateMcpEditor(ctx *n.Context, server c.HearthmateMcpServer) {
	e := d.beginMcpEditor(ctx)
	e.mate, e.management = d.settings.providers.agentModels.mcp, "hearth"
	if server.Config != nil {
		e.editing, e.name, e.previous = true, server.Name, server
		e.setConfig(*server.Config)
	}
}

// saveHearthmateMcp saves what the form holds, and closes it.
func (d *desktop) saveHearthmateMcp() {
	e := &d.settings.mcp.editor
	name, config, code := e.configuration()
	if code != "" {
		e.err = d.hearthmateMcpFailure(&c.RuntimeError{Code: code}).Text
		return
	}
	version, focus := e.version, e.focus
	e.saving, e.err = true, ""
	d.hearthmateMcpRequest(c.HearthmateMcpSaveMethod, c.HearthmateMcpRequest{Name: name, Previous: e.previous.Name, Revision: e.previous.Revision, Config: &config}, func(err error) {
		if e.version != version {
			return
		}
		if e.saving = false; err != nil {
			e.err = d.hearthmateMcpFailure(err).Text
			return
		}
		e.open = false
		e.returnFocus, e.restoreFocus = focus, true
	})
}

// hearthmateMcpFailure says why a server could not be saved.
func (d *desktop) hearthmateMcpFailure(err error) i18n.UserMessage {
	var failure *c.RuntimeError
	if errors.As(err, &failure) && strings.HasPrefix(failure.Code, "MCP_") {
		return i18n.UserMessage{Text: d.mcpErrorLabel(err)}
	}
	return d.tr.ExplainError(err, "userErrors.settings")
}

// mcpCopySources lists the servers of all agents, each once.
func (d *desktop) mcpCopySources() []mcpCopySource {
	s := &d.settings.mcp
	var sources []mcpCopySource
	seen := map[string]bool{}
	for _, provider := range s.providers {
		id := provider.Config.InstanceID
		for _, server := range s.inventory[id].Servers {
			key := cmp.Or(server.GroupID, server.Name+"\x00"+server.Transport+"\x00"+server.Endpoint)
			if seen[key] || server.Name == c.HearthBrowserMCPServer {
				continue
			}
			seen[key] = true
			sources = append(sources, mcpCopySource{key, id, server})
		}
	}
	slices.SortStableFunc(sources, func(a, b mcpCopySource) int {
		return strings.Compare(strings.ToLower(a.server.Name), strings.ToLower(b.server.Name))
	})
	return sources
}

func (d *desktop) hearthmateMcpCopyDialog(ctx *n.Context) {
	v, t, tr := d.settings.providers.agentModels.mcp, d.theme, d.tr
	s := &v.picker
	title := tr.SettingsProvidersAgentModelsMcpCopy()
	options := u.DialogOptions{Title: title, CloseLabel: tr.CommonClose(), Width: 520, AllowDismiss: func(u.DialogDismissReason) bool { return !s.busy }}
	t.DialogContent(ctx.Key("mcp-copy"), &s.dialog, &s.open, options, func(n.Element) {
		t.DialogHeader(ctx).Children(func() {
			t.DialogTitle(ctx, title)
			t.DialogDescription(ctx, tr.SettingsProvidersAgentModelsMcpCopyHint())
		})
		if s.failure.Text != "" {
			d.failureNotice(ctx, "", s.failure)
		}
		sources := d.mcpCopySources()
		switch {
		case len(sources) > 0:
			d.hearthmateMcpCopyList(ctx, sources)
		case d.settings.mcp.loading:
			n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Center).Role(n.RoleStatus).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
				t.Spinner(ctx, tr.SettingsMcpLoading()).Size(14, 14).AccessHidden(true)
				n.Text(ctx, tr.SettingsMcpLoading())
			})
		case d.settings.mcp.err != nil:
			d.failureNotice(ctx, "", d.hearthmateMcpFailure(d.settings.mcp.err))
		default:
			n.Text(ctx, tr.SettingsProvidersAgentModelsMcpCopyNone()).TextColor(t.Tokens.Color("muted-foreground"))
		}
		picked := slices.DeleteFunc(sources, func(source mcpCopySource) bool { return !s.picked[source.key] })
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx.Key("cancel"), u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: s.busy}).Clicked() {
				s.open = false
			}
			label := tr.CommonAdd()
			if len(picked) > 0 {
				label = tr.SettingsProvidersAgentModelsSkillsAddCount(len(picked))
			}
			if t.Button(ctx.Key("add"), u.ButtonOptions{Label: label, Disabled: len(picked) == 0 || s.busy}).Busy(s.busy).Clicked() {
				d.copyHearthmateMcp(picked)
			}
		})
	})
}

// hearthmateMcpCopyList lists the servers, each with a box to pick it.
func (d *desktop) hearthmateMcpCopyList(ctx *n.Context, sources []mcpCopySource) {
	v, t, tr := d.settings.providers.agentModels.mcp, d.theme, d.tr
	s := &v.picker
	n.Column(ctx).FillWidth().Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).Clip().Children(func() {
		n.Scroll(ctx).FillWidth().MaxHeight(360).Children(func() {
			n.Column(ctx).FillWidth().Children(func() {
				for i, source := range sources {
					if i > 0 {
						d.providerSettingsDivider(ctx.Key("edge:" + source.key))
					}
					exists := v.list != nil && slices.ContainsFunc(v.list.Servers, func(server c.HearthmateMcpServer) bool { return server.Name == source.server.Name })
					disabled := s.busy || exists
					n.Row(ctx.Key("item:"+source.key)).FillWidth().Padding(10, 12).Gap(12).AlignItems(n.Start).Children(func() {
						state := checked(s.picked[source.key] && !exists)
						box := t.Checkbox(ctx, &state, u.CheckboxOptions{Label: source.server.Name, Disabled: disabled}).Margin(2, 0)
						s.picked[source.key] = state == n.CheckOn
						label := n.Column(ctx).Grow(1).MinWidth(0).Gap(1).Cursor(t.ActionCursor(disabled))
						label.Children(func() {
							n.Text(ctx, source.server.Name).SingleLine().FontWeight(500).Unselectable()
							detail := source.server.Endpoint
							if exists {
								detail = tr.SettingsProvidersAgentModelsMcpExists()
							}
							if detail != "" {
								n.Text(ctx, detail).SingleLine().TextColor(t.Tokens.Color("muted-foreground")).Unselectable()
							}
						})
						box.LabelledBy(label)
					})
				}
			})
		})
	})
}

// copyHearthmateMcp gives the role a copy of each server. Those that could not be
// copied stay picked.
func (d *desktop) copyHearthmateMcp(sources []mcpCopySource) {
	v := d.settings.providers.agentModels.mcp
	s := &v.picker
	s.busy, s.failure = true, i18n.UserMessage{}
	root := d.dataRoot
	if root == "" {
		root, _, _ = defaultDesktopPaths()
	}
	d.runCloseWork(func() {
		var list *c.HearthmateMcp
		copied, problems := map[string]bool{}, []string{}
		for _, source := range sources {
			var snapshot c.McpEditSnapshot
			err := d.mcpRequest("editRead", map[string]string{"providerInstanceId": source.provider, "name": source.server.Name, "managedId": source.server.ManagedID}, &snapshot)
			if snapshot.EditID != "" {
				d.releaseMcpSnapshot(snapshot.EditID)
			}
			if err == nil && snapshot.Config == nil {
				err = &c.RuntimeError{Code: "MCP_FIELDS_UNSUPPORTED"}
			}
			if err == nil {
				if snapshot.Config.Cwd == filepath.Join(root, "mcps") {
					snapshot.Config.Cwd = "" // Hearth's own, which the copy gets as well.
				}
				var result c.HearthmateMcp
				if err = d.client.Request(context.Background(), c.HearthmateMcpSaveMethod, c.HearthmateMcpRequest{ID: v.id, Name: source.server.Name, Config: snapshot.Config}, &result); err == nil {
					list, copied[source.key] = &result, true
					continue
				}
			}
			problems = append(problems, source.server.Name+": "+d.hearthmateMcpFailure(err).Text)
		}
		mygo.RunOnMain(func() {
			if list != nil {
				v.list, v.err = list, nil
			}
			maps.DeleteFunc(s.picked, func(key string, _ bool) bool { return copied[key] })
			s.busy, s.open, s.failure = false, len(problems) > 0, i18n.UserMessage{Text: strings.Join(problems, "\n")}
			d.window.Invalidate()
		})
	})
}

// hearthmateMcpQuestions asks before a server is removed, and before one runs that was
// not added in Hearth.
func (d *desktop) hearthmateMcpQuestions(ctx *n.Context) {
	v, t, tr := d.settings.providers.agentModels.mcp, d.theme, d.tr
	server := v.chosen
	ask := func(key string, state *u.DialogState, open *bool, title, description, details string, action u.ButtonOptions, method string) {
		options := u.AlertDialogOptions{Title: title, Description: description}
		t.AlertDialogContent(ctx.Key(key), state, open, options, func(n.Element) {
			t.AlertDialogHeader(ctx, options, nil, func() {
				t.AlertDialogTitle(ctx, title)
				t.AlertDialogDescription(ctx, description)
			})
			if details != "" {
				n.Scroll(ctx).FillWidth().MaxHeight(240).Radius(u.RadiusMD).Background(t.Tokens.Color("well")).Children(func() {
					n.Text(ctx, details).FillWidth().Wrap().Padding(10, 12).Font(t.CodeFont).FontSize(t.CodeFontSize).Selectable()
				})
			}
			t.AlertDialogFooter(ctx, options).Children(func() {
				t.AlertDialogCancel(ctx, open, options, u.ButtonOptions{Label: tr.CommonCancel()})
				if t.AlertDialogAction(ctx, open, options, action, false).Clicked() {
					d.hearthmateMcpRequest(method, c.HearthmateMcpRequest{Name: server.Name, Revision: server.Revision}, func(err error) {
						if err != nil {
							d.toasts.Show(u.ToastError, d.hearthmateMcpFailure(err).Text, u.ToastOptions{})
							d.loadHearthmateMcp()
						}
					})
				}
			})
		})
	}
	ask("mcp-removal", &v.removeState, &v.removing, tr.SettingsProvidersAgentModelsMcpRemoveTitle(server.Name), tr.SettingsProvidersAgentModelsMcpRemoveDescription(), "",
		u.ButtonOptions{Label: tr.SettingsProvidersAgentModelsMcpRemove(), Variant: u.ButtonDestructive}, c.HearthmateMcpRemoveMethod)
	description := tr.SettingsProvidersAgentModelsMcpAllowCommand()
	if server.Config != nil && server.Config.Type == "http" {
		description = tr.SettingsProvidersAgentModelsMcpAllowSend()
	}
	ask("mcp-approval", &v.allowState, &v.allowing, tr.SettingsProvidersAgentModelsMcpAllowTitle(server.Name), description, mcpApprovalText(server.Config),
		u.ButtonOptions{Label: tr.SettingsProvidersAgentModelsMcpAllow()}, c.HearthmateMcpAllowMethod)
}

// mcpApprovalText shows all that the user agrees to: the command or the address, and a
// line for each value that goes along.
func mcpApprovalText(config *c.McpConfig) string {
	if config == nil {
		return ""
	}
	lines := []string{mcpTargetText(config)}
	values := func(items map[string]string, sign string) {
		for _, key := range slices.Sorted(maps.Keys(items)) {
			value := items[key]
			if value == c.HearthmateMcpSecret {
				value = "••••••"
			}
			lines = append(lines, mcpPlainWord(key)+sign+mcpPlainWord(value))
		}
	}
	values(config.Env, "=")
	values(config.Headers, ": ")
	if config.EnvVars != nil {
		for _, name := range *config.EnvVars {
			lines = append(lines, "${"+name+"}")
		}
	}
	for _, key := range slices.Sorted(maps.Keys(config.EnvHeads)) {
		lines = append(lines, mcpPlainWord(key)+": ${"+config.EnvHeads[key]+"}")
	}
	if config.Bearer != "" {
		lines = append(lines, "Authorization: Bearer ${"+config.Bearer+"}")
	}
	if config.Cwd != "" {
		lines = append(lines, "cd "+mcpPlainWord(config.Cwd))
	}
	return strings.Join(lines, "\n")
}

// connectHearthmateMcp signs in to a server of a role, whose page is open.
func (d *desktop) connectHearthmateMcp(id, name string) {
	d.subscribeMcp()
	state := d.mcpAuthState(id, "required")
	if state != "authorizing" && !d.settings.mcp.authPending[id] {
		d.startMcpLogin(id, name, state)
	}
}
