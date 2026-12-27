package main

import (
	"errors"
	"net/url"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// sourceBranchSwitch is the list that switches a Worktree's branch. It stays
// open while Git works, and after a failure, so another branch can be chosen.
type sourceBranchSwitch struct {
	open, pending bool
	dialog        u.DialogState
	command       u.CommandState
	query         string
	failure       i18n.UserMessage
	failedQuery   string // The failure shows until the search changes.
}

// worktreeAgentsWorking reports an agent, in a Chat or a Terminal, that has
// not finished its work in the Worktree. It may be about to change files.
func (d *desktop) worktreeAgentsWorking(worktree string) bool {
	for _, item := range d.sidebarChats.active {
		if item.WorktreeID != worktree {
			continue
		}
		switch item.Activity {
		case "working", "connecting", "waiting-input", "waiting-permission":
			return true
		}
	}
	return false
}

// sourceDefaultBranch is the default branch on the remote, or nothing when
// Git does not know it.
func sourceDefaultBranch(remotes []c.SourceControlRemote) string {
	name := ""
	for _, remote := range remotes {
		if remote.HeadBranch != nil && (name == "" || remote.Name == "origin") {
			name = *remote.HeadBranch
		}
	}
	return name
}

// chatDetailsBranchRow shows the branch, and the one next step it is ready
// for. The row opens the menu with everything else.
func (d *desktop) chatDetailsBranchRow(ctx *n.Context, p chatDetailsPanel, s *sourceWorktree, repository string) {
	t, tr, status := d.theme, d.tr, s.status
	// What names the current commit: the branch, or the commit itself.
	name, startPoint := tr.SourceControlDetachedHead(), ""
	if status.Branch != nil {
		name, startPoint = *status.Branch, "refs/heads/"+*status.Branch
	} else if status.Head != nil {
		name, startPoint = (*status.Head)[:min(8, len(*status.Head))], *status.Head
	}
	upstream := ""
	if status.Upstream != nil {
		upstream = *status.Upstream
	}
	blocked := s.busy || s.generating || s.statusFailure.Text != "" || status.Operation != "none"
	canPublish := status.Branch != nil && status.Head != nil && status.Upstream == nil && len(s.refs.remotes) > 0
	canPush := status.Upstream != nil && status.Ahead > 0 && status.Behind == 0
	// A pull request needs a branch of its own that GitHub already has.
	canPullRequest := repository != "" && status.Branch != nil && status.Upstream != nil &&
		*status.Branch != sourceDefaultBranch(s.refs.remotes)

	act := func(action string) {
		switch action {
		case "push":
			d.sourceAction(s, "git.remote", c.SourceControlRequest{Action: "push"})
		case "publish":
			d.openSourcePublish(s)
		case "pr":
			d.openChatDetailURL(repository + "/compare/" + url.PathEscape(*status.Branch) + "?expand=1")
		}
	}
	next, nextLabel, nextIcon := "", "", ""
	switch {
	case canPublish:
		next, nextLabel, nextIcon = "publish", tr.SourceControlPublishBranch(), "CloudPublishIcon"
	case canPush:
		next, nextLabel, nextIcon = "push", tr.SourceControlPush(), "CloudUploadIcon"
	case canPullRequest && status.Ahead == 0:
		next, nextLabel, nextIcon = "pr", tr.GithubCreatePR(), "GithubIcon"
	}

	label := name
	divergence := d.sourceDivergence(status.Ahead, status.Behind, upstream)
	for _, item := range divergence {
		label += ", " + item.label
	}
	row := n.Row(ctx.Key("branch")).FillWidth().Height(chatDetailsRowHeight).PaddingX(14).Gap(6).AlignItems(n.Center)
	// The menu below reads the row's clicks.
	d.chatPressableRow(row, label)
	row.HasPopup(n.PopupMenu)
	menu := n.Local(row, "branch-menu", func() u.ContextMenuState { return u.ContextMenuState{MatchTriggerWidth: true} })
	row.Expanded(menu.Open)
	row.Children(func() {
		n.Icon(ctx, icons.Get("GitBranchIcon", false)).Size(16, 16).Shrink(0).AccessHidden(true)
		text := n.Text(ctx, name).SingleLine().Grow(1).MinWidth(0)
		t.TooltipIfTruncated(ctx, text, text, name)
		for _, item := range divergence {
			d.sourceDivergenceCount(ctx, item)
		}
		if next != "" {
			row.Padding(0, 4, 0, 14)
			sending := s.sending == "push" || s.sending == "publish"
			if d.chatDetailsRowAction(ctx.Key("next"), nextLabel, nextIcon, "", next != "pr" && blocked, sending) {
				act(next)
			}
		}
	})

	action := t.ContextMenuDynamic(ctx, menu, row, func(bool) []u.ContextMenuAction {
		// Both replace files that a working agent may be reading or changing.
		working, workingHint := d.worktreeAgentsWorking(s.id), ""
		if working {
			workingHint = tr.ChatDetailsAgentWorking()
		}
		actions := []u.ContextMenuAction{
			{ID: "copy", Label: tr.ChatDetailsCopyBranch(), Icon: "Copy01Icon", Disabled: status.Branch == nil},
			{ID: "create", Label: tr.ChatDetailsNewBranch(), Icon: "GitBranchPlusIcon", Disabled: s.branchCreationBlocked()},
			{ID: "switch", Label: tr.ChatDetailsSwitchBranch(), Icon: "ArrowLeftRightIcon", Hint: workingHint, Disabled: blocked || working},
			{},
			{ID: "pull", Label: tr.SourceControlPull(), Icon: "CloudDownloadIcon", Hint: workingHint, Disabled: blocked || working || status.Upstream == nil},
		}
		if status.Upstream == nil {
			actions = append(actions, u.ContextMenuAction{ID: "publish", Label: tr.SourceControlPublishBranch(), Icon: "CloudPublishIcon", Disabled: blocked || !canPublish})
		} else {
			actions = append(actions, u.ContextMenuAction{ID: "push", Label: tr.SourceControlPush(), Icon: "CloudUploadIcon", Disabled: blocked || !canPush})
		}
		actions = append(actions, u.ContextMenuAction{})
		if repository != "" {
			actions = append(actions, u.ContextMenuAction{ID: "pr", Label: tr.GithubCreatePR(), Icon: "GithubIcon", Disabled: !canPullRequest})
		}
		return append(actions, u.ContextMenuAction{ID: "terminal", Label: tr.ChatDetailsOpenTerminal(), Icon: "ComputerTerminal01Icon", Disabled: !d.canCreateTerminal()})
	})
	switch action {
	case "copy":
		mygo.Clipboard.WriteText(*status.Branch)
	case "create", "switch":
		if p.floating {
			p.close()
		}
		if action == "create" {
			d.openSourceCreateBranch(s, name, startPoint)
		} else {
			s.refs.switcher = sourceBranchSwitch{open: true, dialog: s.refs.switcher.dialog}
		}
	case "pull":
		d.sourceAction(s, "git.remote", c.SourceControlRequest{Action: "pull"})
	case "terminal":
		d.createTerminal()
	default:
		act(action)
	}
}

// chatDetailsRowAction is the button at the end of a row in the details card.
// help replaces the label in its tooltip, as to say why it is disabled.
func (d *desktop) chatDetailsRowAction(ctx *n.Context, label, icon, help string, disabled, busy bool) bool {
	t := d.theme
	button := t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-xs", Disabled: disabled, Children: func() {
		if busy {
			t.Spinner(ctx, label).Size(16, 16)
		} else {
			n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).AccessHidden(true)
		}
	}})
	if help == "" {
		help = label
	}
	t.Tooltip(ctx, button, help)
	return button.Clicked()
}

// sourceBranchDialogs mounts the active Worktree's branch and remote dialogs,
// which Chat details and the Source Control panel both open.
func (d *desktop) sourceBranchDialogs(ctx *n.Context) {
	if d.data == nil || d.data.Session == nil || !d.explorerGitEnabled(d.data.Session.WorktreeID) {
		return
	}
	s := d.sourceWorktreeFor(d.data.Session.WorktreeID)
	if s.status == nil {
		return
	}
	d.sourceRefDialog(ctx.Key("ref"), s)
	d.sourceBranchSwitchDialog(ctx.Key("switch"), s)
}

// sourceBranchSwitchDialog lists every branch once. A remote branch without a
// local one of its name is checked out in a new local branch that tracks it.
func (d *desktop) sourceBranchSwitchDialog(ctx *n.Context, s *sourceWorktree) {
	t, tr, r, w := d.theme, d.tr, &s.refs, &s.refs.switcher
	if w.open {
		d.loadSourceBranches(s)
	}
	t.CommandDialog(ctx, &w.dialog, &w.open, u.CommandDialogOptions{Centered: true, DialogOptions: u.DialogOptions{
		Title: tr.SourceControlSwitchBranchTitle(), Width: 448, HideCloseButton: true,
		AllowDismiss: func(u.DialogDismissReason) bool { return !w.pending },
	}}, func(n.Element) {
		var items []u.CommandItem
		current := ""
		eachSwitchableBranch(r.branches, func(branch c.SourceControlBranch) {
			detail := ""
			if branch.Current {
				current = branch.FullName
			} else if branch.Occupied {
				detail = tr.SourceControlCheckedOut()
			}
			items = append(items, u.CommandItem{ID: branch.FullName, Value: branch.Name, Label: branch.Name, Disabled: detail != "", Content: func() {
				n.Text(ctx, branch.Name).Grow(1).MinWidth(0).SingleLine()
				if detail != "" {
					n.Text(ctx, detail).MinWidth(0).MaxWidthPercent(50).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
				}
				if branch.Current {
					n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(16, 16).Shrink(0)
				}
			}})
		})
		// The status knows the current branch before the list has loaded.
		initial := current
		if s.status != nil && s.status.Branch != nil {
			initial = "refs/heads/" + *s.status.Branch
		}
		loading := r.branches == nil && s.failure.Text == ""
		chosen := t.Command(ctx, &w.command, &w.query, items, u.CommandOptions{
			Virtualize: true, Label: tr.ChatSearchBranches(), Placeholder: tr.ChatSearchBranches(), Empty: tr.ChatNoBranches(),
			Loop: true, MaxHeight: 320, Disabled: w.pending, HideEmpty: r.branches == nil, Initial: initial,
			AfterList: func() {
				var failure i18n.UserMessage
				if r.branches == nil {
					failure = s.failure
				} else if w.query == w.failedQuery {
					failure = w.failure
				}
				switch {
				case loading:
					n.Row(ctx).FillWidth().Height(48).Center().Children(func() { t.Spinner(ctx, tr.NavigationLoadingReferences()) })
				case w.pending:
					n.Row(ctx).FillWidth().Height(40).PaddingX(12).Gap(8).AlignItems(n.Center).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus).Children(func() {
						t.Spinner(ctx, "").Size(16, 16).AccessHidden(true)
						n.Text(ctx, tr.ChatSwitchingBranch()).SingleLine()
					})
				case failure.Text != "":
					n.Box(ctx).FillWidth().Padding(4, 8, 8).Children(func() { d.failureNotice(ctx, "", failure) })
				}
			},
		})
		if chosen == "" || !w.open || w.pending {
			return
		}
		if chosen == current {
			w.open = false
			return
		}
		// The Runtime refuses while a Chat works here, also one that started
		// after the menu opened, and keeps uncommitted changes.
		if d.runSourceAction(s, "git.branch", c.SourceControlRequest{Action: c.SourceControlChatSwitch, Branch: chosen}, false, func(err error) {
			w.pending = false
			if err == nil {
				w.open = false
			}
		}) {
			w.pending, w.failure, w.failedQuery = true, i18n.UserMessage{}, w.query
		}
	})
}

// eachSwitchableBranch visits the local branches, then the remote ones that no
// local branch of the same name stands for.
func eachSwitchableBranch(rows []c.SourceControlBranch, visit func(c.SourceControlBranch)) {
	local := map[string]bool{}
	for _, branch := range rows {
		if branch.Kind == "local" {
			local[branch.Name] = true
			visit(branch)
		}
	}
	for _, branch := range rows {
		if branch.Kind == "remote" && !local[composerLocalBranch(branch.FullName)] {
			visit(branch)
		}
	}
}

// sourceSwitchFailure explains a refused switch without the new-Worktree
// switch, which only the Composer offers.
func (d *desktop) sourceSwitchFailure(err error) i18n.UserMessage {
	var refused *c.RuntimeError
	if errors.As(err, &refused) {
		switch refused.Code {
		case "GIT_SWITCH_CHAT_RUNNING":
			return i18n.UserMessage{Text: d.tr.SourceControlSwitchChatRunning()}
		case "GIT_SWITCH_CONFLICT":
			return i18n.UserMessage{Text: d.tr.SourceControlSwitchConflict()}
		case "GIT_SWITCH_DETACHED":
			return i18n.UserMessage{Text: d.tr.SourceControlSwitchDetached()}
		}
	}
	return d.tr.ExplainError(err, "userErrors.git")
}
