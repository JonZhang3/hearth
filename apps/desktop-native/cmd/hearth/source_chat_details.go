package main

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/platform"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) mainChatDetails() (*c.ChatTab, *chatView) {
	session := d.presentedWorkspaceSession()
	active := mainWorkspaceActiveTab(session)
	if active != nil {
		for _, item := range session.Tabs {
			if tab, ok := item.(*c.ChatTab); ok && tab.ID == *active && d.projectForWorkspace(tab.WorkspaceID) != nil {
				return tab, d.chat.views[tab.ThreadID]
			}
		}
	}
	return nil, nil
}

func (d *desktop) chatDetailsPopup(ctx *n.Context, tab *c.ChatTab, view *chatView, anchor n.Element) {
	if !view.detailsWide {
		d.theme.MorphPopover(ctx, &view.detailsPopover, anchor, &view.detailsOpen, 280, d.tr.ChatDetailsTitle(), func() { d.sourceChatDetails(ctx, tab.WorkspaceID, &view.detailsOpen) }, u.MorphPopoverOptions{Radius: u.RadiusXL, CollisionPadding: 12})
	}
}

const chatDetailsCardWidth float32 = 280
const chatDetailsInset float32 = 12

func (d *desktop) chatDetailsPresence(ctx *n.Context, frame n.Element, view *chatView, workspace string) float32 {
	if !view.detailsWide || d.projectForWorkspace(workspace) == nil {
		return 0
	}
	// Wait for the first session check so a Chat that turns out to be archived
	// or deleted never shows the card it hides by default.
	if view.sessionAccessResolving() {
		frame.Jump("chat-details", 0)
		return 0
	}
	target := float32(1)
	duration, easing := "motion-slow", "easing-emphasized"
	if view.detailsHidden {
		target, duration, easing = 0, "motion-base", "easing-exit"
	}
	if ctx.Preferences().ReduceMotion {
		frame.Jump("chat-details", target)
		return target
	}
	return frame.AnimateTo("chat-details", target, d.theme.Tokens.Animation(duration, easing))
}

func (d *desktop) chatDetailsInline(ctx *n.Context, view *chatView, workspace string, presence float32) {
	if presence <= 0 {
		return
	}
	t := d.theme
	n.Box(ctx).Key("chat-details").Absolute().Top(0).Right(0).Bottom(0).Width(chatDetailsCardWidth + chatDetailsInset).Clip().PassThrough().Children(func() {
		panel := n.Column(ctx).Width(chatDetailsCardWidth).Margin(chatDetailsInset, chatDetailsInset, 0, 0).Padding(10).Gap(4).Opacity(presence).Translate(chatDetailsInset*(1-presence), 0).Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("popover")).IgnoreInput(view.detailsHidden).AccessHidden(view.detailsHidden).Role(n.RoleGroup).Label(d.tr.ChatDetailsTitle())
		t.Tokens.Elevate(panel, "panel")
		panel.Children(func() { d.sourceChatDetails(ctx, workspace, nil) })
	})
}

func (d *desktop) sourceChatDetails(ctx *n.Context, workspace string, popover *bool) {
	t, tr := d.theme, d.tr
	project := d.projectForWorkspace(workspace)
	if project == nil {
		return
	}
	var selected c.Workspace
	for _, w := range project.Workspaces {
		if w.ID == workspace {
			selected = w
			break
		}
	}
	host, icon := tr.ProjectAddLocalHost(), "ComputerIcon"
	binding := workspaceBinding(*project, selected)
	remote := binding != nil && binding.Host.ConnectionProfileID != nil
	var connection c.SSHConnectionState
	if remote {
		host, icon = *binding.Host.ConnectionProfileID, "ServerStack01Icon"
		if binding.Label != nil {
			host = *binding.Label
		}
		connection = d.sshAuth.connections[*binding.Host.ConnectionProfileID]
	}
	// Match the ghost-button rows below (14 padding, 6 gap) so icons share one column.
	n.Row(ctx).FillWidth().Height(32).PaddingX(14).Gap(6).AlignItems(n.Center).Children(func() {
		n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("muted-foreground")).AccessHidden(true)
		n.Text(ctx, host).Grow(1).MinWidth(0).SingleLine()
		if remote {
			n.Text(ctx, d.workspaceSSHStatusLabel(connection.Status)).Shrink(0).Role(n.RoleStatus).TextColor(t.Tokens.Color("muted-foreground"))
		}
	})
	if connection.Error != nil {
		t.FieldError(ctx, connection.Error.Message)
	}
	if selected.Availability != "available" || remote && connection.Status != "connected" {
		n.Text(ctx, project.Project.Name).FontWeight(500).Wrap()
		n.Text(ctx, selected.Path).Wrap().TextColor(t.Tokens.Color("muted-foreground"))
		n.Text(ctx, tr.ChatDetailsUnavailable()).Wrap().Role(n.RoleStatus)
		if t.Button(ctx, u.ButtonOptions{Label: tr.FileExplorerCopyPath(), Variant: u.ButtonGhost}).Clicked() {
			mygo.Clipboard.WriteText(selected.Path)
		}
		return
	}
	var s *sourceWorkspace
	if d.explorerGitEnabled(workspace) {
		s = d.sourceWorkspaceFor(workspace)
	}
	d.chatDetailsProjectMenu(ctx, *project, selected, s, remote)
	if tab, view := d.mainChatDetails(); !remote && tab != nil && view != nil && view.snapshot != nil {
		if thread := view.snapshot.Thread; thread.CreatedBy == "agent" && thread.ParentThreadID != nil {
			if t.Button(ctx, u.ButtonOptions{Label: tr.ChatAgentsBackToParent(), Variant: u.ButtonGhost}).Clicked() {
				d.openExistingChat(*thread.ParentThreadID, "", "pinned")
			}
		}
		agents := view.snapshot.Agents
		if len(agents) > 0 {
			n.Text(ctx, tr.ChatAgentsTitle()).PaddingX(14).TextColor(t.Tokens.Color("muted-foreground"))
			row := func(ctx *n.Context, a c.ChatAgent) {
				if t.Button(ctx.Key(a.ID), u.ButtonOptions{Label: a.Title, Variant: u.ButtonGhost}).FillWidth().Justify(n.Start).Clicked() {
					d.openChatAgent(tab.WorkspaceID, a)
				}
			}
			if len(agents) > 4 {
				n.List(ctx, &view.agentsList, len(agents)).Height(144).ItemKey(func(i int) any { return agents[i].ID }).Rows(func(r n.ListRow) { row(r.Context, agents[r.Index]) })
			} else {
				for _, a := range agents {
					row(ctx, a)
				}
			}
		}
	}
	if s == nil {
		return
	}
	if s.status == nil {
		message := tr.ChatLoading()
		if s.statusFailure != "" {
			message = s.statusFailure
		}
		n.Text(ctx, message).Padding(8).Role(n.RoleStatus)
		return
	}
	open := func() {
		if d.data.Session == nil || d.data.Session.WorkspaceID != workspace {
			return
		}
		d.openWorkspaceTool(workspace, "source-control")
	}
	branch := tr.SourceControlDetachedHead()
	if s.status.Branch != nil {
		branch = *s.status.Branch
	} else if s.status.Head != nil {
		branch = (*s.status.Head)[:min(8, len(*s.status.Head))]
	}
	row := func(label, accessible, icon, help string, disabled, busy bool, children func(), action func()) {
		button := t.Button(ctx, u.ButtonOptions{Label: accessible, Variant: u.ButtonGhost, Disabled: disabled, Children: func() {
			if busy {
				t.Spinner(ctx, label).Size(16, 16)
			} else {
				n.Icon(ctx, icons.Get(icon, false)).Size(16, 16)
			}
			n.Text(ctx, label).SingleLine().Grow(1).MinWidth(0)
			if children != nil {
				children()
			}
		}}).FillWidth().Justify(n.Start).FontWeight(400)
		if help != "" {
			t.Tooltip(ctx, button, help)
		}
		if button.Clicked() {
			action()
		}
	}
	var divergence []string
	if s.status.Ahead > 0 {
		divergence = append(divergence, "↑"+d.formatCount(s.status.Ahead))
	}
	if s.status.Behind > 0 {
		divergence = append(divergence, "↓"+d.formatCount(s.status.Behind))
	}
	counts := strings.Join(divergence, " ")
	row(branch, strings.TrimSpace(branch+" "+counts), "GitBranchIcon", "", false, false, func() {
		if counts != "" {
			n.Text(ctx, counts).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
		}
	}, open)
	count, added, deleted := sourceChangeTotals(s.status)
	push, disabled := s.statusPrimary(count)
	label, icon := tr.SourceControlCommit(), "GitCommitHorizontalIcon"
	if push {
		label, icon = tr.SourceControlPush(), "CloudUploadIcon"
	}
	button := func() {
		if popover != nil {
			*popover = false
		}
		if push {
			d.sourceAction(s, "git.remote", c.SourceControlRequest{Action: "push"})
		} else {
			s.openCommitDialog()
		}
	}
	help := ""
	if s.status.Operation != "none" {
		help = tr.SourceControlOperationActive(s.status.Operation)
	}
	row(label, label, icon, help, disabled, s.busy || s.generating, nil, button)
	label = tr.ChatDetailsChanges()
	if count > 0 {
		label += fmt.Sprintf(" %d", count)
	}
	accessible := label
	if count > 0 {
		accessible += fmt.Sprintf(" +%d −%d", added, deleted)
	}
	row(label, accessible, "PlusMinusSquare01Icon", "", false, false, func() {
		if count > 0 {
			n.Text(ctx, "+"+d.formatCount(added)).FontFeatures("tnum").TextColor(t.Tokens.Color("git-added"))
			n.Text(ctx, "−"+d.formatCount(deleted)).FontFeatures("tnum").TextColor(t.Tokens.Color("git-deleted"))
		}
	}, open)
}

func (d *desktop) chatDetailsProjectMenu(ctx *n.Context, project c.ProjectWithWorkspaces, w c.Workspace, source *sourceWorkspace, remote bool) {
	t, tr := d.theme, d.tr
	var repository string
	if source != nil {
		d.loadSourceRemotes(source)
		repository = sourceGitHubRepositoryURL(source.refs.remotes)
	}
	displayPath := strings.TrimRight(w.Path, `/\`)
	if displayPath == "" {
		displayPath = w.Path
	}
	// A remote path belongs to another machine's home, so only local paths shorten.
	if !remote {
		if home, err := os.UserHomeDir(); err == nil && (displayPath == home || strings.HasPrefix(displayPath, home+string(os.PathSeparator))) {
			displayPath = "~" + displayPath[len(home):]
		}
	}
	// Keep the separator with the leaf, so truncating the parent reads
	// "~/.codex/wor…/hearth" rather than "…cod… hearth".
	split := max(0, strings.LastIndexAny(displayPath, `/\`))
	trigger := t.Button(ctx, u.ButtonOptions{Label: project.Project.Name + " · " + w.Path, Variant: u.ButtonGhost, Children: func() {
		n.Icon(ctx, icons.Get("FolderOpenIcon", false)).Size(16, 16).Shrink(0)
		n.Text(ctx, project.Project.Name).MaxWidthPercent(40).Shrink(0).SingleLine()
		n.Row(ctx).Grow(1).MinWidth(0).Justify(n.End).AlignItems(n.Center).Children(func() {
			tone := t.Tokens.Color("faint-foreground")
			n.Text(ctx, displayPath[:split]).MinWidth(0).SingleLine().TextColor(tone)
			n.Text(ctx, displayPath[split:]).MaxWidthPercent(100).Shrink(0).SingleLine().TextColor(tone)
		})
	}}).FillWidth().Justify(n.Start)
	state := n.Local(trigger, "chat-project-menu", func() u.ContextMenuState { return u.ContextMenuState{FitContent: true} })
	actions := []u.ContextMenuAction{}
	if !remote {
		actions = d.explorerOpenInActions()
	}
	actions = append(actions,
		u.ContextMenuAction{ID: "repo", Label: tr.ChatDetailsOpenRepository(), Icon: "GithubIcon", Disabled: repository == ""},
		u.ContextMenuAction{},
		u.ContextMenuAction{ID: "copy", Label: tr.FileExplorerCopyPath(), Icon: "CopyLinkIcon"},
		u.ContextMenuAction{ID: "terminal", Label: tr.ChatDetailsOpenTerminal(), Icon: "ComputerTerminal01Icon", Disabled: w.Availability != "available" || !d.canCreateTerminal()},
	)
	action := t.ContextMenu(ctx, state, trigger, actions)
	switch {
	case action == "copy":
		mygo.Clipboard.WriteText(w.Path)
	case action == "repo":
		d.openChatDetailURL(repository)
	case action == "terminal":
		d.createTerminal()
	case strings.HasPrefix(action, "open:"):
		application := strings.TrimPrefix(action, "open:")
		go func() {
			target, err := d.client.FileTarget(context.Background(), w.ID, "", "open")
			if err == nil {
				err = platform.OpenFileWith(context.Background(), target.AbsolutePath, application)
			}
			mygo.RunOnMain(func() {
				if err != nil {
					d.toasts.Show(u.ToastError, tr.UserError(err, "userErrors.project"), u.ToastOptions{})
				} else if d.preferences != nil {
					d.preferences.Update(func(p *app.Preferences) { p.DefaultExternalApplicationID = &application })
				}
			})
		}()
	}
	if repository != "" && source.status != nil && source.status.Branch != nil {
		if t.Button(ctx, u.ButtonOptions{Label: tr.GithubCreatePR(), Variant: u.ButtonGhost, Children: func() {
			n.Icon(ctx, icons.Get("GithubIcon", false)).Size(16, 16)
			n.Text(ctx, tr.GithubCreatePR())
		}}).FillWidth().Justify(n.Start).Clicked() {
			d.openChatDetailURL(repository + "/compare/" + url.PathEscape(*source.status.Branch) + "?expand=1")
		}
	}
}

func (d *desktop) openChatDetailURL(address string) {
	if err := mygo.Shell.OpenExternal(address); err != nil {
		d.toasts.Show(u.ToastError, d.tr.UserError(err, "userErrors.project"), u.ToastOptions{})
	}
}

func sourceChangeTotals(status *c.SourceControlStatus) (int, int, int) {
	paths := map[string]bool{}
	added, deleted := 0, 0
	for _, e := range status.Entries {
		paths[e.Path] = true
		if e.Additions != nil {
			added += *e.Additions
		}
		if e.Deletions != nil {
			deleted += *e.Deletions
		}
	}
	return len(paths), added, deleted
}
