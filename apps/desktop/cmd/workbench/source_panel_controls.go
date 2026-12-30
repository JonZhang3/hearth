package main

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	native "github.com/egoist/mygo/i18n"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) sourceIcon(ctx *n.Context, label, icon string, disabled bool) n.Element {
	t := d.theme
	return t.Tooltip(ctx, t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-sm", Disabled: disabled, Children: func() { n.Icon(ctx, icons.Get(icon, false)).Size(16, 16) }}).FocusRingOffset(-2), label)
}

// chooseSourceComparison compares the Worktree with the branch chosen for this view, else
// with the default branch of its remote or its upstream, once those are known.
func (d *desktop) chooseSourceComparison(s *sourceWorktree) {
	r := &s.refs
	d.loadSourceBranches(s)
	d.loadSourceRemotes(s)
	if r.comparisonTarget == "" && s.status != nil {
		preferred := d.sourcePanelPrefs(s).TargetBranch
		if preferred == nil {
			for _, remote := range r.remotes {
				if remote.HeadBranch != nil && (preferred == nil || remote.Name == "origin") {
					name := remote.Name + "/" + *remote.HeadBranch
					preferred = &name
				}
			}
		}
		for _, choice := range r.branches {
			if (preferred != nil && (choice.Name == *preferred || choice.FullName == *preferred)) ||
				preferred == nil && s.status.Upstream != nil && choice.Name == *s.status.Upstream {
				r.comparisonTarget = choice.FullName
				d.loadSourceComparison(s, choice.FullName)
				break
			}
		}
	}
}

func (d *desktop) sourceSummary(ctx *n.Context, s *sourceWorktree) {
	tr := d.tr
	d.chooseSourceComparison(s)
	d.loadSourceSettings()
	branch := tr.SourceControlDetachedHead()
	if s.status.Branch != nil {
		branch = *s.status.Branch
	} else if s.status.Head != nil {
		branch = (*s.status.Head)[:min(8, len(*s.status.Head))]
	}
	row := n.Row(ctx).FillWidth().Height(36).Shrink(0).PaddingX(8).Gap(8).AlignItems(n.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(d.theme.Tokens.Color("edge"))
	row.Children(func() {
		d.panelFolderSwitch(ctx, true)
		// The branches and the numbers share what the folder leaves of the row.
		summary := n.Row(ctx).Grow(1).MinWidth(0).FillHeight().Gap(8).AlignItems(n.Center)
		summary.Children(func() {
			d.sourceSummaryRefs(ctx, s, branch, summary.Bounds().W)
		})
	})
}

// sourceSummaryRefs shows the branch and the numbers of its comparison. Pointing at the branch
// also shows the target it is compared with, for which the numbers give way if the width,
// that of both together, is too small.
func (d *desktop) sourceSummaryRefs(ctx *n.Context, s *sourceWorktree, branch string, width float32) {
	t, tr, r := d.theme, d.tr, &s.refs
	tokens := t.Tokens
	refs := n.Row(ctx).Grow(1).MinWidth(0).FillHeight().Gap(8).AlignItems(n.Center)
	target := cmp.Or(r.comparisonTarget, tr.SourceControlSelectTarget())
	if i := slices.IndexFunc(r.branches, func(choice c.SourceControlBranch) bool { return choice.FullName == r.comparisonTarget }); i >= 0 {
		target = r.branches[i].Name
	}
	revealed := refs.Hovered() || r.comparisonOpen || !ctx.Preferences().Hover()
	// The width of the numbers in the last frame, as they are built after the branches.
	numbers := n.Local(refs, "comparison-numbers", func() float32 { return 0 })
	branchWidth, _ := ctx.MeasureText(0, n.Span{Text: branch, Font: t.UIFont, Size: t.UIFontSize})
	targetWidth, _ := ctx.MeasureText(0, n.Span{Text: target, Font: t.UIFont, Size: t.UIFontSize})
	// Both icons before the names, the arrow in the button, its padding and border, and all gaps.
	const icon, arrow, gap, inset, border = 16, 14, 8, 6, 1
	const besideNames = icon + gap + gap + arrow + 4 + inset + 4 + arrow + inset + 2*border
	yields := *numbers > 0 && besideNames+branchWidth+targetWidth+gap+*numbers > width
	refs.Children(func() {
		n.Icon(ctx, icons.Get("GitCompareIcon", false)).Size(16, 16).Shrink(0).TextColor(tokens.Color("icon"))
		current := n.Text(ctx, branch).SingleLine().MinWidth(0).Focusable()
		t.TooltipIfTruncated(ctx, current, current, branch)
		var name n.Element
		reveal := n.Row(ctx).Gap(4).MinWidth(0).AlignItems(n.Center).Clip()
		reveal.Children(func() {
			n.Icon(ctx, icons.Get("ArrowRight01Icon", false)).Size(14, 14).Shrink(0).TextColor(tokens.Color("icon"))
			trigger := t.Button(ctx, u.ButtonOptions{Label: tr.SourceControlSelectTarget(), Variant: u.ButtonGhost, Size: "sm", Popup: n.PopupDialog, Expanded: r.comparisonOpen, Children: func() {
				name = n.Text(ctx, target).SingleLine().MinWidth(0).FontWeight(400)
				n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(14, 14).Shrink(0).TextColor(tokens.Color("icon"))
			}}).PaddingX(6).MinWidth(0)
			// A click leaves the focus on the branch or the trigger, so only
			// focus from the keyboard keeps the target shown without hover.
			revealed = revealed || current.FocusVisible() || trigger.FocusVisible()
			if trigger.Clicked() {
				r.comparisonOpen = !r.comparisonOpen
				r.comparisonQuery = ""
			}
			t.TooltipWithOptions(ctx, trigger, target, u.TooltipOptions{Hidden: r.comparisonOpen || !name.Truncated()})
			t.MorphPopover(ctx, &r.comparisonPopup, trigger, &r.comparisonOpen, 384, tr.SourceControlSelectTarget(), func() {
				items := make([]u.CommandItem, 0, min(200, len(r.branches)))
				query := strings.ToLower(strings.TrimSpace(r.comparisonQuery))
				seen := map[string]bool{}
				for _, choice := range r.branches {
					if len(items) == 200 {
						break
					}
					if seen[choice.Name] || !strings.Contains(strings.ToLower(choice.Name+" "+choice.FullName), query) ||
						choice.Kind == "remote" && strings.HasSuffix(choice.FullName, "/HEAD") {
						continue
					}
					seen[choice.Name] = true
					group := tr.SourceControlLocalBranches()
					if choice.Kind == "remote" {
						group = tr.SourceControlRemoteBranches()
					}
					items = append(items, u.CommandItem{ID: choice.FullName, Value: choice.Name, Label: choice.Name, Group: group, Content: func() {
						n.Text(ctx, choice.Name).Grow(1).MinWidth(0).SingleLine()
						if choice.FullName == r.comparisonTarget {
							n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(14, 14).Shrink(0)
						}
					}})
				}
				label := tr.SourceControlHistoryRefSearch()
				if next := t.Command(ctx, &r.comparisonCommand, &r.comparisonQuery, items, u.CommandOptions{Label: label, Placeholder: label, Empty: tr.SourceControlHistoryNoRefs(), MaxHeight: 320, Loop: true, NoFilter: true, Transparent: true}); next != "" && r.comparisonOpen {
					d.selectSourceComparison(s, next)
					r.comparisonOpen = false
				}
			})
		})
		phase, duration := float32(0), 150*time.Millisecond
		if revealed {
			phase, duration = 1, 200*time.Millisecond
			// Names that don't both fit get half each, and one that needs less leaves the rest.
			names := width - besideNames
			if *numbers > 0 {
				names -= gap // Stays when the numbers are gone.
			}
			if !yields {
				names -= *numbers
			}
			share := max(32, names/2, names-targetWidth)
			current.MaxWidth(share).Shrink(0)
			name.MaxWidth(max(32, names-min(branchWidth, share)))
		}
		alpha := reveal.AnimateTo("comparison-reveal", phase, n.Animation{Duration: duration, Ease: n.CubicBezier(.2, 0, 0, 1)})
		// Ignoring input would drop the focus that closing the popover returns
		// to the trigger, and with it the place the next Tab continues from.
		inert := !revealed && !reveal.FocusWithin()
		reveal.MaxWidth(max(0, refs.Bounds().W-32) * alpha).Opacity(alpha).AccessHidden(inert).IgnoreInput(inert)
	})
	if comparison := r.comparison; comparison != nil {
		type metric struct{ value, color string }
		var metrics []metric
		target := strings.TrimPrefix(strings.TrimPrefix(r.comparisonTarget, "refs/heads/"), "refs/remotes/")
		divergence := d.sourceDivergence(comparison.Ahead, comparison.Behind, target)
		if stats := comparison.LineStats; stats != nil {
			if stats.Additions > 0 {
				metrics = append(metrics, metric{"+" + d.formatCount(stats.Additions), "git-added"})
			}
			if stats.Deletions > 0 {
				metrics = append(metrics, metric{"−" + d.formatCount(stats.Deletions), "git-deleted"})
			}
		}
		if len(divergence)+len(metrics) > 0 {
			hidden := float32(0)
			if yields && revealed {
				hidden = 1
			}
			fold := n.Row(ctx).Shrink(0).AlignItems(n.Center).Clip()
			fold.Children(func() {
				shown := n.Row(ctx).Shrink(0).Gap(6).AlignItems(n.Center)
				shown.Children(func() {
					for _, item := range divergence {
						d.sourceDivergenceCount(ctx, item).FontSize(t.CaptionFontSize())
					}
					for _, metric := range metrics {
						n.Text(ctx, metric.value).SingleLine().FontSize(t.CaptionFontSize()).FontFeatures("tnum").TextColor(tokens.Color(metric.color))
					}
				})
				*numbers = shown.Bounds().W
			})
			alpha := 1 - fold.AnimateTo("numbers-yield", hidden, n.Animation{Duration: 200 * time.Millisecond, Ease: n.CubicBezier(.2, 0, 0, 1)})
			fold.Opacity(alpha)
			if alpha < 1 {
				fold.MaxWidth(*numbers * alpha)
			}
			return
		}
	}
	*numbers = 0
}

type sourceDivergenceItem struct{ icon, count, label string }

// sourceDivergence lists the nonzero commit counts ahead of and behind target.
func (d *desktop) sourceDivergence(ahead, behind int, target string) []sourceDivergenceItem {
	var items []sourceDivergenceItem
	if ahead > 0 {
		count := d.formatCount(ahead)
		items = append(items, sourceDivergenceItem{"ArrowUp02Icon", count, d.tr.SourceControlBranchAhead(ahead, count, target)})
	}
	if behind > 0 {
		count := d.formatCount(behind)
		items = append(items, sourceDivergenceItem{"ArrowDown02Icon", count, d.tr.SourceControlBranchBehind(behind, count, target)})
	}
	return items
}

// sourceDivergenceCount shows an arrow and a number, which a tooltip puts in words.
func (d *desktop) sourceDivergenceCount(ctx *n.Context, item sourceDivergenceItem) n.Element {
	count := n.Row(ctx).Shrink(0).Gap(2).AlignItems(n.Center).TextColor(d.theme.Tokens.Color("muted-foreground")).Role(n.RoleImage).Label(item.label).Children(func() {
		n.Icon(ctx, icons.Get(item.icon, false)).Size(14, 14)
		n.Text(ctx, item.count).SingleLine().FontFeatures("tnum")
	})
	return d.theme.Tooltip(ctx, count, item.label)
}

func (d *desktop) selectSourceComparison(s *sourceWorktree, target string) {
	if target == s.refs.comparisonTarget {
		return
	}
	s.refs.comparisonTarget, s.refs.comparison = target, nil
	s.refs.comparisonFailure = i18n.UserMessage{}
	d.sourcePrefs(s, func(p *c.ViewSourceControlState) { p.TargetBranch = &target })
	d.loadSourceComparison(s, target)
}

func (d *desktop) sourceChangeMenu(ctx *n.Context, s *sourceWorktree) {
	t, tr := d.theme, d.tr
	p := d.data.Session.Sidebar.SourceControl
	button := d.sourceIcon(ctx, tr.SourceControlMoreActions(), "MoreHorizontalIcon", false)
	menu := n.Local(button, "source-change-menu", func() u.ContextMenuState { return u.ContextMenuState{} })
	switch t.ContextMenu(ctx, menu, button, []u.ContextMenuAction{
		{ID: "tree", Label: tr.SourceControlTreeView(), Icon: "FolderTreeIcon", Checked: new(p.ViewMode == "tree")},
		{ID: "list", Label: tr.SourceControlListView(), Icon: "ListIcon", Checked: new(p.ViewMode == "list")},
		{ID: "refresh", Label: tr.CommonRefresh(), Icon: "Refresh01Icon", Disabled: s.loading || s.busy},
		{ID: "stage", Label: tr.SourceControlStageAllChanges(), Icon: "Add01Icon", Disabled: s.busy || len(s.status.Entries) == 0},
		{ID: "unstage", Label: tr.SourceControlUnstageChanges(), Icon: "MinusSignIcon", Disabled: s.busy || !sourceHasArea(s, "staged")},
		{ID: "discard", Label: tr.SourceControlDiscardAllChanges(), Icon: "Delete02Icon", Disabled: s.busy || !sourceHasArea(s, "unstaged") && !sourceHasArea(s, "untracked"), Destructive: true},
	}) {
	case "tree":
		d.sourcePrefs(s, func(p *c.ViewSourceControlState) { p.ViewMode = "tree" })
	case "list":
		d.sourcePrefs(s, func(p *c.ViewSourceControlState) { p.ViewMode = "list" })
	case "refresh":
		s.failure = i18n.UserMessage{}
		d.sourceChanged(s.id, true)
	case "stage":
		d.sourceAction(s, "git.change", c.SourceControlRequest{Action: "stage-all"})
	case "unstage":
		d.sourceAction(s, "git.change", c.SourceControlRequest{Action: "unstage-all"})
	case "discard":
		entries := slices.DeleteFunc(slices.Clone(s.status.Entries), func(entry c.SourceControlChange) bool {
			return entry.Area != "unstaged" && entry.Area != "untracked"
		})
		d.openSourceDiscard(s, tr.SourceControlDiscardAllChanges(), entries)
	}
}

func sourceHasArea(s *sourceWorktree, area string) bool {
	return s.status != nil && slices.ContainsFunc(s.status.Entries, func(e c.SourceControlChange) bool { return e.Area == area })
}

func (d *desktop) sourceComposer(ctx *n.Context, s *sourceWorktree) {
	t, tr := d.theme, d.tr
	busy := s.busy || d.resourceRestartActive() || s.statusFailure.Text != ""
	staged := sourceHasArea(s, "staged")
	upstream := s.status.Upstream != nil
	canWrite := !busy && s.status.Operation == "none"
	hasMessage := strings.TrimSpace(s.message) != ""
	hasRemote := len(s.refs.remotes) > 0
	stage := !staged && !s.amend && len(s.status.Entries) > 0
	push := !staged && !s.amend && !stage && upstream && s.status.Ahead > 0
	publish := !staged && !s.amend && !stage && !upstream && hasRemote && s.status.Branch != nil && s.status.Head != nil
	label, primaryIcon, disabled := tr.SourceControlCommit(), "GitCommitHorizontalIcon", !canWrite || !staged || !hasMessage
	switch {
	case s.amend:
		label, disabled = tr.SourceControlAmendCommit(), !canWrite || s.status.Head == nil || !hasMessage
	case stage:
		label, primaryIcon, disabled = tr.SourceControlStageAll(), "Add01Icon", busy
	case push:
		label, primaryIcon, disabled = tr.SourceControlPush(), "CloudUploadIcon", !canWrite || s.status.Behind > 0
	case publish:
		label, primaryIcon, disabled = tr.SourceControlPublishBranch(), "CloudPublishIcon", !canWrite
	}
	// Status can change mid-flight, as between a commit and its push, so the
	// button names the running action instead of the next one.
	switch s.sending {
	case "commit":
		label = tr.SourceControlCommit()
		if s.amend {
			label = tr.SourceControlAmendCommit()
		}
	case "push":
		label = tr.SourceControlPush()
	case "publish":
		label = tr.SourceControlPublishBranch()
	case "sync":
		label = tr.SourceControlSync()
	}
	n.Column(ctx).Padding(8).FillWidth().Gap(8).Children(func() {
		d.sourceCommitMessageInput(ctx, s, &s.message, tr.SourceControlCommitPlaceholder(), tr.SourceControlCommitPlaceholder(), "auto",
			len(s.status.Entries) == 0 && (!s.amend || s.status.Head == nil),
			!s.busy && staged && !hasMessage && d.canGenerateSourceCommit())
		t.ButtonGroup(ctx, label, false, func(group *u.ButtonGroupContent) {
			primary := group.Button(u.ButtonOptions{Label: label, Variant: u.ButtonOutline, Size: "sm", Disabled: disabled, Children: func() {
				if s.sending != "" {
					t.Spinner(ctx, "").AccessHidden(true)
				} else {
					n.Icon(ctx, icons.Get(primaryIcon, false)).Size(16, 16)
				}
				n.Text(ctx, label).SingleLine()
			}}).Grow(1).MinWidth(0)
			if disabled {
				primary.TextColor(t.Tokens.Color("muted-foreground"))
			}
			if primary.Clicked() {
				switch {
				case push:
					d.sourceAction(s, "git.remote", c.SourceControlRequest{Action: "push"})
				case stage:
					d.sourceAction(s, "git.change", c.SourceControlRequest{Action: "stage-all"})
				case publish:
					d.openSourcePublish(s)
				default:
					d.submitSourceCommit(s, false, "")
				}
			}
			menu := &s.commitActionsMenu
			menu.AlignEnd, menu.FitContent = true, true
			button := group.Button(u.ButtonOptions{Label: tr.SourceControlMoreActions(), Variant: u.ButtonOutline, Size: "icon-sm", Popup: n.PopupMenu, Expanded: menu.Open, Children: func() {
				n.Icon(ctx, icons.Get("ArrowDown01Icon", true)).Size(16, 16)
			}})
			t.Tooltip(ctx, button, tr.SourceControlMoreActions())
			target := s.refs.comparisonTarget
			hasTrackedChanges := staged || sourceHasArea(s, "unstaged") || sourceHasArea(s, "conflict")
			hasPushSource := s.status.Branch != nil && s.status.Head != nil && hasRemote
			action := t.ContextMenu(ctx, menu, button, []u.ContextMenuAction{
				{ID: "all", Label: tr.SourceControlCommitAll(), Icon: "GitCommitHorizontalIcon", Hint: "add -A + commit", Disabled: !canWrite || !hasMessage || len(s.status.Entries) == 0},
				{ID: "commit-push", Label: tr.SourceControlCommitPush(), Icon: "CloudUploadIcon", Hint: "commit + push", Disabled: !canWrite || !hasMessage || !staged || !upstream || s.status.Behind > 0},
				{ID: "commit-sync", Label: tr.SourceControlCommitSync(), Icon: "CloudSyncIcon", Hint: "commit + pull + push", Disabled: !canWrite || !hasMessage || !staged || !upstream},
				{},
				{ID: "amend", Label: tr.SourceControlAmend(), Icon: "PencilEdit01Icon", Hint: "commit --amend", Checked: &s.amend, Disabled: !canWrite || s.status.Head == nil},
				{ID: "signoff", Label: tr.SourceControlSignoff(), Icon: "SignatureIcon", Hint: "commit --signoff", Checked: &s.signoff, Disabled: !canWrite},
				{},
				{ID: "push", Label: tr.SourceControlPush(), Icon: "CloudUploadIcon", Hint: "push", Disabled: !canWrite || !upstream || s.status.Ahead == 0 || s.status.Behind > 0},
				{ID: "force-push", Label: tr.SourceControlForcePush(), Icon: "ArrowUpDoubleIcon", Hint: "push --force-with-lease", Disabled: !canWrite || !upstream || s.status.Ahead == 0 && s.status.Behind == 0},
				{ID: "create-pr", Label: tr.SourceControlCreatePr(), Icon: "GitPullRequestCreateIcon", Disabled: true},
				{ID: "push-before-pr", Label: tr.SourceControlPushBeforePr(), Icon: "GitPullRequestCreateArrowIcon", Disabled: true},
				{},
				{ID: "pull", Label: tr.SourceControlPull(), Icon: "CloudDownloadIcon", Hint: "pull", Disabled: !canWrite || !upstream},
				{ID: "fast-forward", Label: tr.SourceControlFastForward(), Icon: "GitFastForwardIcon", Hint: "pull --ff-only", Disabled: !canWrite || !upstream},
				{ID: "sync", Label: tr.SourceControlSync(), Icon: "CloudSyncIcon", Hint: "pull + push", Disabled: !canWrite || !upstream},
				{ID: "rebase", Label: tr.SourceControlRebaseFrom(target), Icon: "GitRebaseIcon", Hint: "rebase", Disabled: !canWrite || target == "" || hasTrackedChanges},
				{ID: "fetch", Label: tr.SourceControlFetch(), Icon: "Download04Icon", Hint: "fetch --prune", Disabled: busy || !hasRemote},
				{ID: "push-to", Label: tr.SourceControlPushTo(), Icon: "CloudUploadIcon", Hint: "push", Disabled: !canWrite || !hasPushSource},
				{ID: "publish", Label: tr.SourceControlPublishBranch(), Icon: "CloudPublishIcon", Hint: "push --set-upstream", Disabled: !canWrite || !hasPushSource || upstream},
			})
			switch action {
			case "all":
				d.submitSourceCommit(s, true, "")
			case "commit-push":
				d.submitSourceCommit(s, false, "push")
			case "commit-sync":
				d.submitSourceCommit(s, false, "sync")
			case "amend":
				s.amend = !s.amend
				s.generationRevision++
			case "signoff":
				s.signoff = !s.signoff
			case "publish":
				d.openSourcePublish(s)
			case "push-to":
				d.openSourcePushTo(s)
			case "rebase":
				d.sourceAction(s, "git.branch", c.SourceControlRequest{Action: action, Branch: target})
			case "push", "force-push", "pull", "fast-forward", "sync", "fetch":
				d.sourceAction(s, "git.remote", c.SourceControlRequest{Action: action})
			}
		}).FillWidth()
	})
}

func (d *desktop) presentSourceRemoteSummary(result *c.SourceControlRemoteSummary, remoteFailures []string, fromCommit, refreshFailed bool) {
	tr := d.tr
	var title string
	kind := u.ToastSuccess
	var details []string
	number := func(n int) string { return native.FormatNumber(tr.Locale, n, native.NumberOptions{}) }
	switch result.Action {
	case "fetch", "fetch-all":
		switch {
		case !result.Completed:
			kind, title = u.ToastWarning, tr.SourceControlNotificationsFetchPartial()
		case !result.Changed:
			kind, title = u.ToastInfo, tr.SourceControlNotificationsFetchUnchanged()
		default:
			title = tr.SourceControlNotificationsFetchDone()
		}
		if count := result.UpdatedBranches; count > 0 {
			details = append(details, tr.SourceControlNotificationsUpdatedBranches(count, number(count)))
		}
		if count := result.AddedBranches; count > 0 {
			details = append(details, tr.SourceControlNotificationsAddedBranches(count, number(count)))
		}
		if count := result.RemovedBranches; count > 0 {
			details = append(details, tr.SourceControlNotificationsRemovedBranches(count, number(count)))
		}
		if count := result.ChangedTags; count > 0 {
			details = append(details, tr.SourceControlNotificationsChangedTags(count, number(count)))
		}
	case "sync":
		switch {
		case result.FailedPhase == "push":
			kind, title = u.ToastError, tr.SourceControlNotificationsPullDonePushFailed()
			if fromCommit {
				title = tr.ErrorTitlesCommitPush()
			}
		case !result.Changed:
			kind, title = u.ToastInfo, tr.SourceControlNotificationsSyncUnchanged()
		default:
			title = tr.SourceControlNotificationsSyncDone()
			details = append(details, tr.SourceControlNotificationsPulled(result.Pulled, number(result.Pulled)))
			if result.Pushed > 0 {
				details = append(details, tr.SourceControlNotificationsPushed(result.Pushed, number(result.Pushed)))
			} else {
				details = append(details, tr.SourceControlNotificationsNothingToPush())
			}
		}
	case "pull", "fast-forward":
		if result.Pulled > 0 {
			title = tr.SourceControlNotificationsPulled(result.Pulled, number(result.Pulled))
		} else {
			kind, title = u.ToastInfo, tr.SourceControlNotificationsPullUnchanged()
		}
	}
	details = append(details, remoteFailures...)
	if refreshFailed {
		if kind == u.ToastSuccess || kind == u.ToastInfo {
			kind = u.ToastWarning
		}
		details = append(details, tr.SourceControlNotificationsRefreshFailed())
	}
	if title != "" && d.toasts != nil {
		d.toasts.Show(kind, title, u.ToastOptions{Description: strings.Join(details, " · ")})
	}
}

func (d *desktop) applySourceRemoteChange(change *c.SourceControlRemoteChange) {
	remap := map[string]*string{}
	for _, entry := range change.Refs {
		remap[entry.From] = entry.To
	}
	for _, id := range change.WorktreeIDs {
		if s := d.sourceControl.worktrees[id]; s != nil {
			clear(s.refs.loaded)
			s.refs.historySelection = nil
			if target, ok := remap[s.refs.comparisonTarget]; ok {
				s.refs.comparisonRequest++
				s.refs.comparisonRequestTarget = ""
				s.refs.comparison = nil
				s.refs.comparisonTarget = ""
				s.refs.comparisonFailure = i18n.UserMessage{}
				if target != nil {
					s.refs.comparisonTarget = *target
					d.loadSourceComparison(s, *target)
				}
			}
		}
		d.changeChatView(id, func(current *c.ChatView) (*c.ChatView, error) {
			next := *current
			p := &next.Sidebar.SourceControl
			changed := false
			if p.TargetBranch != nil {
				if target, ok := remap[*p.TargetBranch]; ok {
					p.TargetBranch = target
					changed = true
				}
			}
			if p.HistoryRefFilter.Mode == "custom" {
				var refs []string
				for _, ref := range p.HistoryRefFilter.Refs {
					if target, ok := remap[ref]; ok {
						changed = true
						if target != nil {
							refs = append(refs, *target)
						}
					} else {
						refs = append(refs, ref)
					}
				}
				if len(refs) == 0 {
					p.HistoryRefFilter.Mode = "auto"
				}
				p.HistoryRefFilter.Refs = refs
			}
			next.Tabs = slices.Clone(next.Tabs)
			for i, tab := range next.Tabs {
				if diff, ok := tab.(*c.GitDiffTab); ok && diff.Source.Kind == "committed" {
					if target, ok := remap[diff.Source.Target]; ok && target != nil {
						copy := *diff
						copy.Source.Target = *target
						next.Tabs[i] = &copy
						changed = true
					}
				}
			}
			if !changed {
				return current, nil
			}
			return &next, nil
		})
	}
}

func (d *desktop) openSourcePublish(s *sourceWorktree) {
	if len(s.refs.remotes) == 1 {
		d.sourceAction(s, "git.remote", c.SourceControlRequest{Action: "publish", Remote: s.refs.remotes[0].Name})
		return
	}
	choices := make([]u.SelectOption, 0, len(s.refs.remotes))
	for _, remote := range s.refs.remotes {
		choices = append(choices, u.SelectOption{Value: remote.Name, Label: remote.Name})
	}
	d.setSourceRefDialog(&s.refs, sourceRefDialog{choices: choices, method: "git.remote", request: c.SourceControlRequest{Action: "publish"}})
}

// formatCount groups digits for the UI locale, so large diff stats such as
// +209,764 stay scannable and match the other source-control counts.
func (d *desktop) formatCount(value int) string {
	return native.FormatNumber(d.tr.Locale, value, native.NumberOptions{})
}
