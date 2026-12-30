package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/platform"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) mainChatDetails() (*c.ChatTab, *chatView) {
	session := d.presentedChatView()
	// The new-chat page is an unsent Chat with no Tab in the view; it has
	// details like any Chat.
	if d.chatLandingVisible(session) {
		if l := d.chat.landing[session.WorktreeID]; l != nil && l.ready() && d.projectForWorktree(session.WorktreeID) != nil {
			if view := d.chat.views[l.tab.ThreadID]; view != nil {
				return &l.tab, view
			}
		}
		return nil, nil
	}
	active := mainViewActiveTab(session)
	if active != nil {
		for _, item := range session.Tabs {
			if tab, ok := item.(*c.ChatTab); ok && tab.ID == *active && d.projectForWorktree(tab.WorktreeID) != nil {
				return tab, d.chat.views[tab.ThreadID]
			}
		}
	}
	return nil, nil
}

const chatDetailsCardWidth float32 = 280
const chatDetailsInset float32 = 12
const chatDetailsRowHeight = 32

// chatDetailsRowGap is the space between the card's rows.
const chatDetailsRowGap float32 = 2

// chatDetailsSeparatorHeight is what chatDetailsSeparator takes: its rule and
// the space around it.
const chatDetailsSeparatorHeight float32 = 1 + 2*chatDetailsSeparatorPadding
const chatDetailsSeparatorPadding float32 = 4

func (view *chatView) detailsVisible() bool {
	if view.detailsWide {
		return !view.detailsHidden
	}
	return view.detailsCompactOpen
}

// chatDetailsPanel is one presentation of the details card: a Chat's, or
// an agent Terminal session's, which has no Chat and always floats.
type chatDetailsPanel struct {
	open, floating bool
	trigger        *time.Time
	close          func()
	chat           *chatView
	terminal       *desktopTerminal
}

func (view *chatView) detailsPanel() chatDetailsPanel {
	return chatDetailsPanel{
		open: view.detailsVisible(), floating: !view.detailsWide, trigger: &view.detailsTriggerFrame,
		close: func() { view.detailsCompactOpen = false }, chat: view,
	}
}

func (view *desktopTerminal) detailsPanel() chatDetailsPanel {
	return chatDetailsPanel{
		open: view.detailsOpen, floating: true, trigger: &view.detailsTriggerFrame,
		close: func() { view.detailsOpen = false }, terminal: view,
	}
}

// detailsTransition eases the card's presence on frame; the first frame
// that mounts it, and reduced motion, jump to the target.
func (d *desktop) detailsTransition(ctx *n.Context, frame n.Element) func(key string, visible bool) float32 {
	mounted := n.Local(frame, "chat-details-mounted", func() bool { return false })
	immediate := !*mounted || ctx.Preferences().ReduceMotion
	*mounted = true
	return func(key string, visible bool) float32 {
		target, duration := float32(0), "motion-base"
		if visible {
			target, duration = 1, "motion-slow"
		}
		if immediate {
			return frame.Jump(key, target)
		}
		return frame.AnimateTo(key, target, n.Animation{Duration: d.theme.Tokens.Duration(duration), Ease: n.Linear})
	}
}

// The compact card overlays the Chat. Its visibility and the inline space
// it reserves must transition independently when the viewport changes width.
func (d *desktop) chatDetailsLayout(ctx *n.Context, frame n.Element, view *chatView, worktree string) (presence, inset float32) {
	transition := d.detailsTransition(ctx, frame)
	visible := view.detailsLayoutReady && view.detailsVisible() && d.projectForWorktree(worktree) != nil
	return transition("chat-details", visible), (chatDetailsCardWidth + chatDetailsInset) * transition("chat-details-inset", visible && view.detailsWide)
}

func (d *desktop) chatDetailsInline(ctx *n.Context, worktree string, presence float32, p chatDetailsPanel) {
	if presence <= 0 {
		return
	}
	t := d.theme
	// Clip at the Chat's own right edge even when a Terminal is beside it.
	n.Column(ctx).Key("chat-details").Absolute().Top(0).Right(0).Left(0).Bottom(0).
		Padding(chatDetailsInset).AlignItems(n.End).Clip().PassThrough().Children(func() {
		exiting := !p.open
		panel := n.Column(ctx).Width(chatDetailsCardWidth).MaxWidthPercent(100).
			Padding(4).Gap(chatDetailsRowGap).Translate((1-presence)*(chatDetailsCardWidth+chatDetailsInset), 0).Radius(u.RadiusXL).
			Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("popover")).IgnoreInput(exiting).AccessHidden(exiting).
			Role(n.RoleGroup).Label(d.tr.ChatDetailsTitle())
		if p.floating && !exiting && !p.trigger.Equal(ctx.Now()) && panel.PressedOutside() {
			p.close()
			ctx.Invalidate()
		}
		panel.Children(func() { d.sourceChatDetails(ctx, worktree, p) })
	})
}

func (d *desktop) sourceChatDetails(ctx *n.Context, worktree string, p chatDetailsPanel) {
	t, tr := d.theme, d.tr
	project := d.projectForWorktree(worktree)
	if project == nil {
		return
	}
	var selected c.Worktree
	for _, w := range project.Worktrees {
		if w.ID == worktree {
			selected = w
			break
		}
	}
	host, icon := tr.ProjectAddLocalHost(), "ComputerIcon"
	binding := worktreeBinding(*project, selected)
	remote := binding != nil && binding.Host.ConnectionProfileID != nil
	var connection c.SSHConnectionState
	if remote {
		host, icon = *binding.Host.ConnectionProfileID, "ServerStack01Icon"
		if binding.Label != nil {
			host = *binding.Label
		}
		connection = d.sshAuth.connections[*binding.Host.ConnectionProfileID]
	}
	// Who the agent runs as heads the card, apart from where it runs.
	shown := false
	switch {
	case p.chat != nil:
		shown = d.chatDetailsAccount(ctx.Key("account"), p.chat)
	case p.terminal != nil:
		shown = d.terminalDetailsAccount(ctx.Key("account"), p.terminal)
	}
	if shown {
		d.chatDetailsSeparator(ctx.Key("account-separator"))
	}
	// Match the ghost-button rows below (14 padding, 6 gap) so icons share one column.
	n.Row(ctx).FillWidth().Height(32).PaddingX(14).Gap(6).AlignItems(n.Center).Children(func() {
		hostIcon := n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).Shrink(0).AccessHidden(true)
		if remote {
			hostIcon.TextColor(t.Tokens.Color("muted-foreground"))
		}
		n.Text(ctx, host).Grow(1).MinWidth(0).SingleLine()
		if remote {
			color := t.Tokens.Color("muted-foreground")
			if connection.Status == "error" {
				color = t.Tokens.Color("destructive")
			}
			n.Text(ctx, d.worktreeSSHStatusLabel(connection.Status)).Shrink(0).Role(n.RoleStatus).TextColor(color)
		}
	})
	var note i18n.UserMessage
	renews, updating := false, false
	switch source := d.sourceControl.worktrees[worktree]; {
	case connection.Status == "error":
		note, renews = d.sshHostOwnFailure(*binding.Host.ConnectionProfileID)
	case connection.Status == "connected" && source != nil && source.hostUpdating:
		note.Text, updating = tr.SshRelayMessagesREMOTERELAYUPGRADEPENDING(), true
	}
	if note.Text != "" {
		// Lined up with the host's name and closed off from the rows below, so it
		// reads as the host's and not the Project's. A failed status is already
		// red, so the reason stays quiet.
		n.Column(ctx.Key("host-note")).FillWidth().Padding(0, 14, 10, 36).Gap(8).AlignItems(n.Start).Children(func() {
			role := n.RoleStatus
			if connection.Status == "error" {
				role = n.RoleAlert
			}
			n.Text(ctx, note.Text).FillWidth().Wrap().Role(role).
				FontSize(t.CaptionFontSize()).LineHeight(1.5).TextColor(t.Tokens.Color("muted-foreground"))
			// A compact button, not a row: the rows below are the Project's.
			if renews && t.Button(ctx, u.ButtonOptions{Label: tr.SshTrustAgain(), Variant: u.ButtonSecondary, Size: "sm"}).
				FontSize(t.CaptionFontSize()).Clicked() {
				d.connectSSHHost(*binding.Host.ConnectionProfileID, true)
			}
			if updating && t.Button(ctx, u.ButtonOptions{Label: tr.SshServiceManage(), Variant: u.ButtonSecondary, Size: "sm"}).
				FontSize(t.CaptionFontSize()).Clicked() {
				id := *binding.Host.ConnectionProfileID
				d.selectSettingsSection("ssh", "")
				d.showSettings(ctx)
				d.openSSHService(id, d.sshAuth.targets[id].Label)
			}
		})
		d.chatDetailsSeparator(ctx.Key("host-separator"))
	}
	if selected.Availability != "available" || remote && connection.Status != "connected" {
		// Keep the rows of a live Worktree so the card reads the same; only the
		// path stays actionable, and the last row says why nothing else is.
		d.chatDetailsPlace(ctx, d.projectName(*project), "Folder01Icon", selected, "", remote)
		muted := t.Tokens.Color("muted-foreground")
		if selected.Branch != nil && *selected.Branch != "" {
			n.Row(ctx).FillWidth().Height(32).PaddingX(14).Gap(6).AlignItems(n.Center).TextColor(muted).Children(func() {
				n.Icon(ctx, icons.Get("GitBranchIcon", false)).Size(16, 16).Shrink(0).AccessHidden(true)
				n.Text(ctx, *selected.Branch).Grow(1).MinWidth(0).SingleLine()
			})
		}
		if remote && connection.Status != "connected" && selected.Availability != "removed" {
			return // The host's own row says why.
		}
		status := d.worktreeUnavailableReason(selected)
		n.Row(ctx).FillWidth().Height(32).PaddingX(14).Gap(6).AlignItems(n.Center).TextColor(muted).Role(n.RoleStatus).Children(func() {
			n.Icon(ctx, icons.Get("AlertCircleIcon", false)).Size(16, 16).Shrink(0).AccessHidden(true)
			n.Text(ctx, status).Grow(1).MinWidth(0).SingleLine()
		})
		return
	}
	folders := d.foldersFrom(worktree)
	var s *sourceWorktree
	var repository string
	if folders == nil && d.explorerGitEnabled(worktree) {
		s, repository = d.chatDetailsRepository(worktree)
	}
	if folders == nil {
		d.chatDetailsPlace(ctx, d.projectName(*project), "Folder01Icon", selected, repository, remote)
	} else {
		d.chatDetailsFolders(ctx.Key("folders"), worktree, p, folders)
	}
	tab, main := d.mainChatDetails()
	local := !remote && tab != nil && main != nil && main.snapshot != nil
	if local {
		if thread := main.snapshot.Thread; thread.CreatedBy == "agent" && thread.ParentThreadID != nil {
			if t.Button(ctx, u.ButtonOptions{Label: tr.ChatAgentsBackToParent(), Variant: u.ButtonGhost}).Radius(u.RadiusLG).FontWeight(400).Clicked() {
				d.openExistingChat(*thread.ParentThreadID, "", "pinned")
			}
		}
	}
	if s != nil {
		d.chatDetailsGitRows(ctx, p, s, repository)
	}
	if !remote && p.chat != nil {
		d.sideChatDetails(ctx.Key("side-chats"), worktree, p.chat)
	}
	if local && len(main.snapshot.Agents) > 0 {
		d.chatDetailsSeparator(ctx)
		// Matches the side-chat group's header so both groups read alike.
		n.Row(ctx).FillWidth().Height(chatDetailsRowHeight).PaddingX(14).AlignItems(n.Center).Children(func() {
			n.Text(ctx, tr.ChatAgentsTitle()).SingleLine().Grow(1).MinWidth(0).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleHeading)
		})
		d.chatAgentGroups(ctx.Key("agents"), tab.WorktreeID, main)
	}
	if !remote {
		d.followChatServices()
		d.chatPluginDetails(ctx.Key("plugins"))
		d.chatServiceDetails(ctx.Key("services"))
	}
}

// chatDetailsRepository returns what the details card shows of a Worktree's repository, and
// its address on GitHub, if it has one.
func (d *desktop) chatDetailsRepository(worktree string) (*sourceWorktree, string) {
	s := d.sourceWorktreeFor(worktree)
	d.loadSourceRemotes(s)
	return s, sourceGitHubRepositoryURL(s.refs.remotes)
}

// chatDetailsGitLoading tells whether the Git rows still wait. They appear together, once the
// branch's next step is known. Refreshes keep showing the last results.
func chatDetailsGitLoading(s *sourceWorktree) bool {
	if s.status == nil {
		return s.statusFailure.Text == ""
	}
	return s.status.Branch != nil && !s.refs.remotesReady
}

// chatDetailsGitRows shows the branch and the changes, each with the one Git
// action that is its next step.
func (d *desktop) chatDetailsGitRows(ctx *n.Context, p chatDetailsPanel, s *sourceWorktree, repository string) {
	t, tr := d.theme, d.tr
	if chatDetailsGitLoading(s) {
		d.chatDetailsSkeletonRow(ctx.Key("branch-loading"), 70, tr.DiffViewerLoading())
		d.chatDetailsSkeletonRow(ctx.Key("changes-loading"), 82, "")
		return
	}
	if s.status == nil {
		if !s.hostUpdating { // The host's own row says why.
			n.Text(ctx, s.statusFailure.Text).FillWidth().Padding(6, 14, 8, 14).Wrap().Role(n.RoleStatus).
				FontSize(t.CaptionFontSize()).LineHeight(1.5).TextColor(t.Tokens.Color("muted-foreground"))
		}
		return
	}
	d.chatDetailsBranchRow(ctx, p, s, repository)
	d.chatDetailsChangesRow(ctx, p, s)
}

// chatDetailsChangesRow counts the changes and opens them in the Source Control panel.
func (d *desktop) chatDetailsChangesRow(ctx *n.Context, p chatDetailsPanel, s *sourceWorktree) {
	t := d.theme
	count, added, deleted := sourceChangeTotals(s.status)
	label := d.tr.ChatDetailsChanges()
	accessible := label
	if count > 0 {
		label += fmt.Sprintf(" %d", count)
		accessible = label + fmt.Sprintf(" +%d −%d", added, deleted)
	}
	row := n.Row(ctx.Key("changes")).FillWidth().Height(chatDetailsRowHeight).PaddingX(14).Gap(6).AlignItems(n.Center)
	if d.chatPressableRow(row, accessible) && d.viewShows(s.id) {
		d.showPanelCheckout(s.id)
		d.openViewTool(d.data.Session.WorktreeID, "source-control")
	}
	row.Children(func() {
		n.Icon(ctx, icons.Get("PlusMinusSquare01Icon", false)).Size(16, 16).Shrink(0).AccessHidden(true)
		n.Text(ctx, label).SingleLine().Grow(1).MinWidth(0)
		if count == 0 {
			return
		}
		row.Padding(0, 4, 0, 14)
		n.Text(ctx, "+"+d.formatCount(added)).Shrink(0).FontFeatures("tnum").TextColor(t.Tokens.Color("git-added"))
		n.Text(ctx, "−"+d.formatCount(deleted)).Shrink(0).FontFeatures("tnum").TextColor(t.Tokens.Color("git-deleted"))
		d.chatDetailsCommitButton(ctx, p, s)
	})
}

// chatDetailsCommitButton opens the commit dialog from the end of a row.
func (d *desktop) chatDetailsCommitButton(ctx *n.Context, p chatDetailsPanel, s *sourceWorktree) {
	help := ""
	if s.status.Operation != "none" {
		help = d.tr.SourceControlOperationActive(s.status.Operation)
	}
	blocked := s.busy || s.generating || s.statusFailure.Text != "" || s.status.Operation != "none"
	if d.chatDetailsRowAction(ctx.Key("commit"), d.tr.SourceControlCommit(), "GitCommitHorizontalIcon", help, blocked, s.generating || s.sending == "commit") {
		if p.floating {
			p.close()
		}
		s.openCommitDialog()
	}
}

func (d *desktop) chatDetailsSkeletonRow(ctx *n.Context, width float32, status string) {
	t := d.theme
	row := n.Row(ctx).FillWidth().Height(chatDetailsRowHeight).PaddingX(14).Gap(6).AlignItems(n.Center)
	if status != "" {
		row.Role(n.RoleStatus).Label(status)
	} else {
		row.AccessHidden(true)
	}
	row.Children(func() {
		t.SkeletonRadius(ctx.Key("icon"), u.RadiusXS).Size(16, 16)
		t.SkeletonRadius(ctx.Key("text"), u.RadiusXS).Size(width, 12)
	})
}

// chatDetailsPlace shows the name and the path of the folder that a Worktree is in. The row
// opens the menu with what can be done there.
func (d *desktop) chatDetailsPlace(ctx *n.Context, name, icon string, w c.Worktree, repository string, remote bool) {
	t, tr := d.theme, d.tr
	displayPath := strings.TrimRight(w.Path, `/\`)
	if displayPath == "" {
		displayPath = w.Path
	}
	// A remote path belongs to another machine's home, so only local paths shorten.
	if !remote {
		displayPath = homeRelativePath(displayPath)
	}
	// Keep the separator with the leaf, so truncating the parent reads
	// "~/.codex/wor…/hearth" rather than "…cod… hearth".
	split := max(0, strings.LastIndexAny(displayPath, `/\`))
	trigger := t.Button(ctx, u.ButtonOptions{Label: name + " · " + w.Path, Variant: u.ButtonGhost, Children: func() {
		n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).Shrink(0)
		n.Text(ctx, name).MaxWidthPercent(40).Shrink(0).SingleLine()
		n.Row(ctx).Grow(1).MinWidth(0).Justify(n.End).AlignItems(n.Center).Children(func() {
			tone := t.Tokens.Color("faint-foreground")
			n.Text(ctx, displayPath[:split]).MinWidth(0).SingleLine().TextColor(tone)
			n.Text(ctx, displayPath[split:]).MaxWidthPercent(100).Shrink(0).SingleLine().TextColor(tone)
		})
	}}).FillWidth().Radius(u.RadiusLG).Justify(n.Start).FontWeight(400)
	state := n.Local(trigger, "chat-place-menu", func() u.ContextMenuState { return u.ContextMenuState{MatchTriggerWidth: true} })
	actions := []u.ContextMenuAction{}
	if w.Availability != "available" {
		actions = append(actions, u.ContextMenuAction{ID: "copy", Label: tr.FileExplorerCopyPath(), Icon: "CopyLinkIcon"})
	} else {
		actions = d.worktreeOpenInActions(w.ID)
	}
	if w.Availability == "available" {
		actions = append(actions,
			u.ContextMenuAction{ID: "repo", Label: tr.ChatDetailsOpenRepository(), Icon: "GithubIcon", Disabled: repository == ""},
			u.ContextMenuAction{},
			u.ContextMenuAction{ID: "copy", Label: tr.FileExplorerCopyPath(), Icon: "CopyLinkIcon"},
			u.ContextMenuAction{ID: "terminal", Label: tr.ChatDetailsOpenTerminal(), Icon: "ComputerTerminal01Icon", Disabled: !d.canCreateTerminal()},
		)
	}
	action := t.ContextMenu(ctx, state, trigger, actions)
	switch action {
	case "copy":
		mygo.Clipboard.WriteText(w.Path)
	case "repo":
		d.openChatDetailURL(repository)
	case "terminal":
		d.createTerminalAt(d.terminalCwdIn(w.ID))
	default:
		d.openWorktreeIn(w.ID, action, remote)
	}
}

// openWorktreeIn opens a Worktree's folder with the application of an entry from
// worktreeOpenInActions. It does nothing for any other entry.
func (d *desktop) openWorktreeIn(worktree, action string, remote bool) {
	application, ok := strings.CutPrefix(action, "open:")
	if !ok {
		return
	}
	if remote {
		if err := d.openRemoteIn(worktree, "", application, false); err != nil {
			d.toastError(d.tr.ErrorTitlesOpenWith(), err, "userErrors.project")
		}
		return
	}
	go func() {
		target, err := d.client.FileTarget(context.Background(), worktree, "", "open")
		if err == nil {
			err = platform.OpenFileWith(context.Background(), target.AbsolutePath, application)
		}
		mygo.RunOnMain(func() {
			if err != nil {
				d.toastError(d.tr.ErrorTitlesOpenWith(), err, "userErrors.project")
			} else if d.preferences != nil {
				d.preferences.Update(func(p *app.Preferences) { p.DefaultExternalApplicationID = &application })
			}
		})
	}()
}

func (d *desktop) openChatDetailURL(address string) {
	if err := mygo.Shell.OpenExternal(address); err != nil {
		d.toastError(d.tr.ErrorTitlesOpenLink(), err, "userErrors.project")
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

// chatDetailsSeparator divides the card's groups. The inset belongs to a
// wrapper: a margin on the full-width rule would push it past the card.
func (d *desktop) chatDetailsSeparator(ctx *n.Context) {
	n.Box(ctx).FillWidth().PaddingX(6).PaddingY(chatDetailsSeparatorPadding).Children(func() {
		d.theme.Separator(ctx, false, true)
	})
}

// chatPressableRow makes a row one button, with the states and pointer of a
// ghost button. Buttons inside it remain their own targets: a click on one
// reaches only that button.
func (d *desktop) chatPressableRow(row n.Element, label string) bool {
	t := d.theme
	row.Focusable().Role(n.RoleButton).Label(label).Radius(u.RadiusLG).Cursor(t.ActionCursor(false))
	row.FocusRingColor(t.Tokens.Color("ring").Alpha(.7)).FocusRingOffset(2).FocusRing(row.FocusVisible())
	switch {
	case row.Pressed():
		row.Background(t.Tokens.Color("state-active"))
	case row.Hovered():
		row.Background(t.Tokens.Color("state-hover"))
	}
	return row.Clicked()
}

// worktreeUnavailableReason says why nothing can run in a Worktree that is not
// available.
func (d *desktop) worktreeUnavailableReason(w c.Worktree) string {
	if w.Availability == "removed" {
		return d.tr.ChatDetailsRemoved()
	}
	return d.tr.ChatDetailsUnavailable()
}
