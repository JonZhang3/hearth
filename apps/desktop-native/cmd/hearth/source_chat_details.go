package main

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/platform"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) mainChatDetails() (*c.ChatTab, *chatView) {
	session := d.data.Session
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

func (d *desktop) chatDetailsToggle(ctx *n.Context, tab *c.ChatTab, view *chatView) {
	t, tr := d.theme, d.tr
	selected := view.detailsOpen
	if view.detailsWide {
		selected = !view.detailsHidden
	}
	button := t.Button(ctx, u.ButtonOptions{Label: tr.ChatDetailsTitle(), Variant: u.ButtonToggle, Selected: selected, Size: "icon-sm", Children: func() { n.Icon(ctx, icons.Get("InformationCircleIcon", false)).Size(16, 16) }})
	if t.Tooltip(ctx, button, tr.ChatDetailsTitle()).Clicked() {
		if view.detailsWide {
			view.detailsHidden = !view.detailsHidden
		} else {
			view.detailsOpen = !view.detailsOpen
		}
	}
	if !view.detailsWide {
		t.MorphPopover(ctx, &view.detailsPopover, button, &view.detailsOpen, 280, tr.ChatDetailsTitle(), func() { d.sourceChatDetails(ctx, tab.WorkspaceID, &view.detailsOpen) }, u.MorphPopoverOptions{Radius: 12, CollisionPadding: 12})
	}
}

const chatDetailsCardWidth float32 = 280
const chatDetailsInset float32 = 12

func (d *desktop) chatDetailsInlineWidth(frame n.Element, view *chatView, workspace string) float32 {
	if !view.detailsWide || d.projectForWorkspace(workspace) == nil {
		return 0
	}
	target := chatDetailsCardWidth + chatDetailsInset
	if view.detailsHidden {
		target = 0
	}
	return frame.AnimateTo("chat-details-width", target, n.Animation{Duration: 200 * time.Millisecond, Ease: n.CubicBezier(.16, 1, .3, 1)})
}

func (d *desktop) chatDetailsInline(ctx *n.Context, view *chatView, workspace string, width float32) {
	if width <= 0 {
		return
	}
	t := d.theme
	n.Box(ctx).Key("chat-details").Absolute().Top(0).Right(0).Bottom(0).Width(width).Clip().PassThrough().Children(func() {
		panel := n.Column(ctx).Width(chatDetailsCardWidth).Margin(chatDetailsInset, chatDetailsInset, 0, 0).Padding(8).Gap(4).Radius(12).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("popover")).IgnoreInput(view.detailsHidden).AccessHidden(view.detailsHidden).Role(n.RoleGroup).Label(d.tr.ChatDetailsTitle())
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
	var s *sourceWorkspace
	if selected.Availability == "available" && d.explorerGitEnabled(workspace) {
		s = d.sourceWorkspaceFor(workspace)
	}
	d.chatDetailsProjectMenu(ctx, *project, selected, s)
	if s == nil {
		return
	}
	if s.status == nil {
		n.Text(ctx, tr.ChatLoading()).Padding(8)
		return
	}
	open := func() {
		if d.data.Session == nil || d.data.Session.WorkspaceID != workspace {
			return
		}
		if next, err := core.OpenWorkspaceSidebarTool(d.data.Session, "source-control"); err == nil {
			d.saveChatWorkspace(next)
		}
	}
	branch := tr.SourceControlDetachedHead()
	if s.status.Branch != nil {
		branch = *s.status.Branch
	} else if s.status.Head != nil {
		branch = (*s.status.Head)[:min(8, len(*s.status.Head))]
	}
	row := func(label, icon string, disabled bool, children func(), action func()) {
		if t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Disabled: disabled, Children: func() {
			n.Icon(ctx, icons.Get(icon, false)).Size(16, 16)
			n.Text(ctx, label).SingleLine().Grow(1).MinWidth(0)
			if children != nil {
				children()
			}
		}}).FillWidth().Justify(n.Start).FontWeight(400).Clicked() {
			action()
		}
	}
	row(branch, "GitBranchIcon", false, func() {
		if s.status.Ahead > 0 || s.status.Behind > 0 {
			n.Text(ctx, fmt.Sprintf("↑%d ↓%d", s.status.Ahead, s.status.Behind)).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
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
	row(label, icon, disabled, nil, button)
	label = tr.ChatDetailsChanges()
	if count > 0 {
		label += fmt.Sprintf(" %d", count)
	}
	row(label, "PlusMinusSquare01Icon", false, func() {
		if count > 0 {
			n.Text(ctx, fmt.Sprintf("+%d", added)).FontFeatures("tnum").TextColor(t.Tokens.Color("git-added"))
			n.Text(ctx, fmt.Sprintf("−%d", deleted)).FontFeatures("tnum").TextColor(t.Tokens.Color("git-deleted"))
		}
	}, open)
}

func (d *desktop) chatDetailsProjectMenu(ctx *n.Context, project c.ProjectWithWorkspaces, w c.Workspace, source *sourceWorkspace) {
	t, tr := d.theme, d.tr
	host := tr.ChatDetailsLocal()
	remote := false
	if binding := workspaceBinding(project, w); binding != nil && binding.Host.ConnectionProfileID != nil {
		remote = true
		host = tr.SshStatusDisconnected()
		switch d.sshAuth.connections[*binding.Host.ConnectionProfileID].Status {
		case "connected":
			host = tr.SshStatusConnected()
		case "connecting":
			host = tr.SshStatusConnecting()
		case "error":
			host = tr.SshStatusError()
		}
		if binding.Label != nil {
			host = *binding.Label + " · " + host
		}
	}
	n.Text(ctx, host).FillWidth().SingleLine().PaddingX(8).TextColor(t.Tokens.Color("muted-foreground"))
	if w.Availability != "available" {
		n.Text(ctx, tr.ChatDetailsUnavailable()).Wrap().PaddingX(8).Role(n.RoleStatus)
	}
	var repository string
	if source != nil {
		d.loadSourceRemotes(source)
		repository = sourceGitHubRepositoryURL(source.refs.remotes)
	}
	trigger := t.Button(ctx, u.ButtonOptions{Label: project.Project.Name, Variant: u.ButtonGhost, Children: func() {
		n.Icon(ctx, icons.Get("FolderOpenIcon", false)).Size(16, 16).Shrink(0)
		n.Text(ctx, project.Project.Name).MaxWidthPercent(40).Shrink(0).SingleLine()
		n.Text(ctx, w.Path).Grow(1).MinWidth(0).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
	}}).FillWidth().Justify(n.Start)
	state := n.Local(trigger, "chat-project-menu", func() u.ContextMenuState { return u.ContextMenuState{FitContent: true} })
	actions := []u.ContextMenuAction{}
	if !remote && w.Availability == "available" {
		actions = d.explorerOpenInActions()
	}
	actions = append(actions,
		u.ContextMenuAction{ID: "repo", Label: tr.ChatDetailsOpenRepository(), Icon: "GithubIcon", Disabled: repository == ""},
		u.ContextMenuAction{},
		u.ContextMenuAction{ID: "copy", Label: tr.FileExplorerCopyPath(), Icon: "CopyLinkIcon"},
		u.ContextMenuAction{ID: "terminal", Label: tr.ChatDetailsOpenTerminal(), Icon: "ComputerTerminal01Icon", Disabled: remote || w.Availability != "available" || !d.canCreateTerminal()},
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
