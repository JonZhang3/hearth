package main

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/fileicons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

type sourceControlState struct {
	workspaces map[string]*sourceWorkspace
	diffs      map[string]*sourceDiffView
	avatars    map[string]*sourceAuthorAvatar
	writes     int
}

type sourceWorkspace struct {
	id                            string
	generating                    bool
	generationRevision            uint64
	statusRevision                uint64
	refs                          sourceRefs
	status                        *c.SourceControlStatus
	loading, refreshPending, busy bool
	failure, statusFailure        string
	message                       string
	changes                       sourceChangeList
	changeStatus                  *c.SourceControlStatus
	changeDisclosure              *c.WorkspaceSourceControlState
	amend, signoff                bool
	rangeAnchor                   string
	commitDialog                  u.DialogState
	commitActionsMenu             u.ContextMenuState
	commitOpen                    bool
	commitDialogMessage           string
	commitIncludeUnstaged         n.CheckState
	selected                      map[string]bool
	list                          n.ListState
	discardOpen                   bool
	discardDialog                 u.DialogState
	discardTargets                []c.ExplorerGitDecoration
	discardLabel                  string
}

func (d *desktop) sourceWorkspaceFor(id string) *sourceWorkspace {
	if d.sourceControl.workspaces == nil {
		d.sourceControl.workspaces = map[string]*sourceWorkspace{}
	}
	s := d.sourceControl.workspaces[id]
	if s == nil {
		s = &sourceWorkspace{
			id: id,
			refs: sourceRefs{
				loaded: map[string]bool{}, commits: map[string][]c.SourceControlChange{},
				expandedCommits: map[string]bool{}, loadingCommitFiles: map[string]bool{},
				historyFolders: map[string]bool{},
			},
			selected: map[string]bool{},
		}
		if d.preferences != nil {
			s.message = d.preferences.Current.SourceCommitDrafts[id]
		}
		d.sourceControl.workspaces[id] = s
		d.reloadSourceStatus(s)
	}
	return s
}

func (d *desktop) reloadSourceStatus(s *sourceWorkspace) {
	if s.loading || s.busy {
		s.refreshPending = true
		return
	}
	s.loading = true
	revision := s.statusRevision
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
		defer cancel()
		var status c.SourceControlStatus
		err := d.client.Request(ctx, "git.status", c.SourceControlRequest{WorkspaceID: s.id}, &status)
		mygo.RunOnMain(func() {
			s.loading = false
			if revision != s.statusRevision {
				if s.refreshPending && !s.busy {
					s.refreshPending = false
					d.reloadSourceStatus(s)
				}
				return
			}
			if err != nil {
				s.statusFailure = d.tr.UserError(err, "sourceControl.notifications.refreshFailed")
			} else {
				s.statusFailure = ""
				if s.status != nil && sourceRevisionChanged(*s.status, status) {
					clear(s.refs.loaded)
					if s.refs.comparisonTarget != "" {
						d.loadSourceComparison(s, s.refs.comparisonTarget)
					}
				}
				s.status = &status
				d.applySourceWorkspaceRevision(s.id, status)
				valid := map[string]bool{}
				for _, entry := range status.Entries {
					valid[sourceChangeKey(entry)] = true
				}
				for id := range s.selected {
					if !valid[id] {
						delete(s.selected, id)
					}
				}
			}
			if s.refreshPending {
				s.refreshPending = false
				d.reloadSourceStatus(s)
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) sourceChanged(workspace string) {
	if s := d.sourceControl.workspaces[workspace]; s != nil {
		d.reloadSourceStatus(s)
	}
	for _, v := range d.sourceControl.diffs {
		if v.tab.WorkspaceID == workspace && (v.tab.Source.Kind == "status" || v.tab.Source.Kind == "committed") {
			d.reloadSourceDiff(v)
		}
	}
}

func sourceChangeKey(entry c.SourceControlChange) string { return entry.Area + "\x00" + entry.Path }

func (d *desktop) sourceAction(s *sourceWorkspace, method string, in c.SourceControlRequest) {
	d.sourceActionWithOutcome(s, method, in, false)
}

func (d *desktop) sourceActionWithOutcome(s *sourceWorkspace, method string, in c.SourceControlRequest, fromCommit bool) {
	d.runSourceAction(s, method, in, fromCommit, nil)
}

func (d *desktop) beginSourceWrite(s *sourceWorkspace) func() {
	if s.busy || d.resourceRestartActive() {
		return nil
	}
	s.busy = true
	// Track requests through result delivery, even if their Workspace view
	// disappears or a commit callback immediately starts a push.
	d.sourceControl.writes++
	return func() { d.sourceControl.writes--; d.resumeApplicationClose() }
}

func (d *desktop) runSourceAction(s *sourceWorkspace, method string, in c.SourceControlRequest, fromCommit bool, done func(error)) bool {
	settled := d.beginSourceWrite(s)
	if settled == nil {
		return false
	}
	in.WorkspaceID = s.id
	s.failure = ""
	s.statusRevision++
	// Invalidate before dispatch: Git can change the index or HEAD even when it returns an error.
	switch method {
	case "git.change", "git.commit", "git.recover":
		s.generationRevision++
	case "git.branch":
		switch in.Action {
		case "switch", "checkout-tracking", "create", "rename", "merge", "rebase":
			s.generationRevision++
		}
	case "git.remote":
		switch in.Action {
		case "pull", "fast-forward", "sync":
			s.generationRevision++
		}
	}
	go func() {
		timeout := 50 * time.Second
		if method == "git.remote" {
			timeout = c.SourceControlRemoteTimeout + 10*time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		var result c.SourceControlMutation
		err := d.client.RequestWrite(ctx, method, in, &result)
		mygo.RunOnMain(func() {
			s.busy = false
			if err != nil {
				fallback := "sourceControl.notifications.refreshFailed"
				if method == "git.remote" || method == "git.branch" || method == "git.change" {
					fallback = "userErrors.git"
				}
				s.failure = d.tr.UserError(err, fallback)
				if fromCommit {
					s.failure = d.tr.SourceControlCommitSucceededPushFailed(s.failure)
				}
				if d.toasts != nil {
					d.toasts.Show(u.ToastError, s.failure, u.ToastOptions{})
				}
			} else {
				if result.StatusUnavailable {
					s.statusFailure = d.tr.SourceControlNotificationsRefreshFailed()
				} else {
					if s.status != nil && sourceRevisionChanged(*s.status, result.Status) && s.refs.comparisonTarget != "" {
						d.loadSourceComparison(s, s.refs.comparisonTarget)
					}
					s.status = &result.Status
					d.applySourceWorkspaceRevision(s.id, result.Status)
				}
				if result.RemoteChange != nil {
					d.applySourceRemoteChange(result.RemoteChange)
				}
				for _, remote := range result.RemoteResults {
					if remote.Error != "" {
						if s.failure != "" {
							s.failure += "\n"
						}
						code, message, _ := strings.Cut(remote.Error, ": ")
						s.failure += remote.Remote + ": " + d.tr.UserError(&c.RuntimeError{Code: code, Message: message}, "userErrors.git")
					}
				}
				if result.RemoteSummary != nil {
					d.presentSourceRemoteSummary(s, result.RemoteSummary, fromCommit, result.StatusUnavailable)
				}
				clear(s.refs.loaded)
				clear(s.selected)
				if method == "git.commit" {
					if in.Action == "push" || in.Action == "sync" {
						d.sourceActionWithOutcome(s, "git.remote", c.SourceControlRequest{Action: in.Action}, true)
					}
				}
			}
			s.refreshPending = false
			d.sourceChanged(s.id)
			if done != nil {
				done(err)
			}
			settled()
			d.window.Invalidate()
		})
	}()
	return true
}

func (d *desktop) sourceOpenDiff(workspace string, src c.GitDiffSource) {
	d.sourceOpenDiffWithExpansion(workspace, src, false)
}

func (d *desktop) sourceOpenDiffWithExpansion(workspace string, src c.GitDiffSource, expandAll bool) {
	session := d.data.Session
	if session == nil || session.WorkspaceID != workspace || d.workspaceUnavailable(workspace) {
		return
	}
	collection := ""
	if src.Kind == "status" {
		collection = "uncommitted"
	}
	if src.Kind == "commit" {
		collection = "commit"
	}
	if src.Kind == "chat-activity" && src.TurnID != nil {
		collection = "turn"
	}
	focus := uuid.NewString()
	title := path.Base(src.Path)
	switch collection {
	case "uncommitted":
		title = d.tr.DiffViewerUncommitted()
	case "commit":
		title = d.tr.SourceControlDiffToolbarCommitSource(src.Commit[:min(len(src.Commit), 8)])
	case "turn":
		title = d.tr.DiffViewerTurn()
	}
	tab := &c.GitDiffTab{WorkspaceTabBase: c.WorkspaceTabBase{ID: uuid.NewString(), Kind: "git-diff", Title: title, Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}, WorkspaceID: workspace, Source: src, FocusRequest: &focus}
	if expandAll {
		tab.ExpandAll = &expandAll
	}
	if collection != "" {
		tab.Collection = &collection
	}
	d.changeWorkspaceSession(workspace, func(current *c.WorkspaceSession) (*c.WorkspaceSession, error) {
		for _, item := range current.Tabs {
			tab, ok := item.(*c.GitDiffTab)
			if !ok || tab.WorkspaceID != workspace || tab.Source.Kind != src.Kind {
				continue
			}
			same := tab.Source.Path == src.Path && tab.Source.Area == src.Area && tab.Source.Target == src.Target
			if tab.Collection != nil && *tab.Collection == collection {
				switch collection {
				case "uncommitted":
					same = true
				case "commit":
					same = tab.Source.Commit == src.Commit
				case "turn":
					same = tab.Source.ThreadID == src.ThreadID && tab.Source.TurnID != nil && src.TurnID != nil && *tab.Source.TurnID == *src.TurnID
				}
			}
			if !same {
				continue
			}
			next, err := core.ActivateWorkspaceTab(current, tab.ID)
			if err != nil {
				return nil, err
			}
			for i, it := range next.Tabs {
				if it.TabIdentity().ID == tab.ID {
					copy := *tab
					copy.Source, copy.FocusRequest = src, &focus
					copy.ExpandAll = nil
					if expandAll {
						copy.ExpandAll = &expandAll
					}
					next.Tabs[i] = &copy
					break
				}
			}
			return next, nil
		}
		return core.InsertWorkspaceTab(current, tab, "")
	})
}

func sourceDiffEntry(entry c.SourceControlChange) c.GitDiffSource {
	src := c.GitDiffSource{Kind: "status", Area: entry.Area, Path: entry.Path}
	if entry.PreviousPath != "" {
		src.PreviousPath = &entry.PreviousPath
	}
	return src
}

func sourceSelectedChanges(s *sourceWorkspace, entry c.SourceControlChange) []c.SourceControlChange {
	if !s.selected[sourceChangeKey(entry)] {
		return []c.SourceControlChange{entry}
	}
	var entries []c.SourceControlChange
	for _, e := range s.status.Entries {
		if e.Area == entry.Area && s.selected[sourceChangeKey(e)] {
			entries = append(entries, e)
		}
	}
	return entries
}

func sourceMutationPaths(entries []c.SourceControlChange) []string {
	var paths []string
	for _, entry := range entries {
		paths = append(paths, entry.Path)
		if entry.Status == "renamed" && entry.PreviousPath != "" {
			paths = append(paths, entry.PreviousPath)
		}
	}
	return paths
}

func (d *desktop) openSourceDiscard(s *sourceWorkspace, name string, entries []c.SourceControlChange) {
	if len(entries) == 0 {
		return
	}
	targets := make([]c.ExplorerGitDecoration, 0, len(entries))
	for _, entry := range entries {
		targets = append(targets, entry.ExplorerGitDecoration)
	}
	switch {
	case name != "":
		name = fmt.Sprintf("%s (%s)", name, i18n.FormatNumber(d.tr.Locale, len(targets), i18n.NumberOptions{}))
	case len(targets) == 1:
		name = targets[0].Path
	default:
		name = d.tr.SourceControlSelectedChanges(len(targets))
	}
	s.discardTargets, s.discardLabel, s.discardOpen = targets, name, true
}

func (d *desktop) openSelectedSourceDiscard(s *sourceWorkspace, entry c.SourceControlChange) {
	d.openSourceDiscard(s, "", sourceSelectedChanges(s, entry))
}

func (d *desktop) sourcePanel(ctx *n.Context, workspace string) {
	s := d.sourceWorkspaceFor(workspace)
	t, tr := d.theme, d.tr
	n.Column(ctx).Fill().MinWidth(0).Background(t.Tokens.Color("background")).Children(func() {
		if s.status == nil {
			if s.statusFailure != "" {
				n.Text(ctx, s.statusFailure).Padding(8)
				if t.Button(ctx, u.ButtonOptions{Label: tr.CommonRefresh(), Variant: u.ButtonGhost}).Clicked() {
					d.reloadSourceStatus(s)
				}
			} else {
				n.Text(ctx, tr.DiffViewerLoading()).Padding(8)
			}
			return
		}
		d.sourceSummary(ctx, s)
		// The section header owns the count even while its history list is closed.
		if !s.refs.loaded["commits"] {
			s.refs.loaded["commits"] = true
			d.refreshSourceHistory(s, false)
		}
		if s.status.Operation != "none" {
			n.Row(ctx).Padding(8).Gap(8).AlignItems(n.Center).Background(t.Tokens.Color("destructive").Alpha(0.05)).Children(func() {
				n.Text(ctx, tr.SourceControlOperationActive(s.status.Operation)).Grow(1).MinWidth(0).FontSize(t.CaptionFontSize())
				if s.status.Operation == "unknown" {
					return
				}
				for _, item := range []struct {
					label, action string
					variant       u.ButtonVariant
				}{{tr.SourceControlContinue(), "continue", u.ButtonDefault}, {tr.SourceControlAbort(), "abort", u.ButtonOutline}} {
					if t.Button(ctx, u.ButtonOptions{Label: item.label, Variant: item.variant, Size: "xs", Disabled: s.busy || s.statusFailure != ""}).Clicked() {
						d.sourceAction(s, "git.recover", c.SourceControlRequest{Operation: s.status.Operation, Action: item.action})
					}
				}
			})
		}
		if s.statusFailure != "" {
			n.Text(ctx, s.statusFailure).Padding(6).TextColor(t.Tokens.Color("destructive"))
		}
		if s.failure != "" {
			n.Text(ctx, s.failure).Padding(6).TextColor(t.Tokens.Color("destructive"))
		}
		count := len(s.status.Entries)
		if s.refs.comparison != nil {
			count += len(s.refs.comparison.Entries)
		}
		d.sourceSection(ctx, s, "changes", tr.SourceControlChanges(), count, func() { d.sourceComposer(ctx, s); d.sourceChanges(ctx, s) })
		commitCount := s.refs.history.Count
		if s.refs.history.ScopeCount != nil {
			commitCount = *s.refs.history.ScopeCount
		} else if s.refs.history.Scope == nil {
			commitCount = -1
		}
		d.sourceSection(ctx, s, "commits", tr.SourceControlCommits(), commitCount, func() { d.sourceHistoryPanel(ctx, s) })
		d.sourceSection(ctx, s, "branches", tr.SourceControlBranches(), len(s.refs.branches), func() { d.sourceBranchesPanel(ctx, s) })
		d.sourceSection(ctx, s, "remotes", tr.SourceControlRemotes(), len(s.refs.remotes), func() { d.sourceRemotesPanel(ctx, s) })
	})
	discardOptions := u.AlertDialogOptions{Title: tr.SourceControlDiscardTitle()}
	t.AlertDialogContent(ctx, &s.discardDialog, &s.discardOpen, discardOptions, func(n.Element) {
		t.DialogHeader(ctx).Children(func() {
			t.DialogTitle(ctx, tr.SourceControlDiscardTitle())
			t.DialogDescription(ctx, tr.SourceControlDestructiveDescription(s.discardLabel))
		})
		t.DialogFooter(ctx).Children(func() {
			t.AlertDialogCancel(ctx, &s.discardOpen, discardOptions, u.ButtonOptions{Label: tr.CommonCancel()})
			if t.AlertDialogAction(ctx, &s.discardOpen, discardOptions, u.ButtonOptions{Label: tr.CommonConfirm(), Variant: u.ButtonDestructive, Disabled: s.busy || d.resourceRestartActive()}, false).Clicked() {
				d.sourceAction(s, "git.change", c.SourceControlRequest{Action: "discard", DiscardTargets: s.discardTargets})
			}
		})
	})
	d.sourceRefDialog(ctx, s)
	t.ContextMenuExit(ctx, &s.commitActionsMenu)
}

func (d *desktop) sourceChanges(ctx *n.Context, s *sourceWorkspace) {
	tr, t := d.tr, d.theme
	rows, tree := d.sourceChangeProjection(s)
	motion := &s.changes
	timing := t.Tokens.Duration("motion-slow")
	ease := t.Tokens.Easing("easing-standard")
	rows = motion.layout(ctx, &s.list, rows, timing, ease)
	if len(rows) == 0 {
		n.Row(ctx).FillWidth().Padding(16, 8).Justify(n.Center).Children(func() {
			n.Text(ctx, tr.SourceControlClean()).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
		})
		return
	}
	list := n.List(ctx, &s.list, len(rows)).Grow(1).MinHeight(0).PaddingX(4).ItemKey(func(i int) any { return rows[i].key })
	viewport := list.Bounds()
	if viewport.H > 0 {
		motion.viewportHeight = float64(viewport.H)
	}
	list.ObserveInput(func(event n.InputEvent) {
		if event.Kind == n.InputScroll {
			motion.scrolled = true
		}
	})
	list.Rows(func(item n.ListRow) {
		ctx, i := item.Context, item.Index
		r := rows[i]
		if r.file == nil {
			d.sourceChangeGroupRow(ctx, s, r, i > 0, motion.pose(r.key, ctx.Now(), timing, ease))
			return
		}
		e := *r.file
		src := sourceDiffEntry(e)
		if e.Area == "committed" && s.refs.comparison != nil {
			src.Kind, src.Area, src.Target = "committed", "", s.refs.comparison.Target
		}
		line := n.Row(ctx)
		pose := motion.pose(r.key, ctx.Now(), timing, ease)
		pose.apply(line)
		d.sourceChangeRowStyle(ctx, line, s.selected[r.key], false)
		line.Children(func() {
			inset := float32(r.depth*16 + 8)
			if tree {
				inset += 20
			}
			button := d.theme.ButtonBase(ctx, false).Label(e.Path).Role(n.RoleToggleButton).Checked(s.selected[r.key]).Grow(1).MinWidth(0).Height(32).PaddingStart(inset).PaddingEnd(16).Gap(4).AlignItems(n.Center).Justify(n.Start).FocusRing(true).FocusRingOffset(-2).FocusRingColor(t.Tokens.Color("ring"))
			button.Children(func() {
				n.Box(ctx).Size(16, 16).Shrink(0).Children(func() { fileicons.Draw(ctx, e.Path, t.Tokens.Dark) })
				label := n.Text(ctx, r.label).SingleLine().MinWidth(0)
				if r.parent != "" {
					n.Text(ctx, r.parent).SingleLine().MinWidth(0).Grow(1).TextColor(t.Tokens.Color("muted-foreground"))
				} else {
					label.Grow(1)
				}
				d.sourceChangeStats(ctx, e)
			})
			if button.Clicked() {
				if ctx.Modifiers()&n.Shift != 0 {
					from := slices.IndexFunc(rows, func(other sourceChangeRow) bool { return other.key == s.rangeAnchor })
					if from < 0 {
						from = i
					}
					for _, candidate := range rows[min(from, i) : max(from, i)+1] {
						if candidate.file != nil && !motion.exiting(candidate.key) {
							s.selected[candidate.key] = true
						}
					}
				} else if ctx.Modifiers()&(n.Super|n.Ctrl) != 0 {
					s.selected[r.key] = !s.selected[r.key]
					s.rangeAnchor = r.key
				} else {
					clear(s.selected)
					s.rangeAnchor = r.key
					d.sourceOpenDiff(s.id, src)
				}
			}
			menu := n.Local(button, "source-file-menu", func() u.ContextMenuState { return u.ContextMenuState{} })
			action, label := "stage", tr.SourceControlStageChanges()
			if e.Area == "staged" {
				action, label = "unstage", tr.SourceControlUnstageChanges()
			}
			discard := e.Area == "unstaged" || e.Area == "untracked"
			switch t.SecondaryContextMenu(ctx, menu, button, []u.ContextMenuAction{
				{ID: "diff", Label: tr.SourceControlChanges()},
				{ID: "open", Label: tr.SourceControlDiffToolbarOpenFile(), Disabled: e.Status == "deleted"},
				{ID: "copy", Label: tr.DiffViewerCopyPath()},
				{ID: "change", Label: label, Disabled: s.busy || e.Area == "committed"},
				{ID: "discard", Label: tr.SourceControlDiscardChanges(), Destructive: true, Disabled: !discard || s.busy},
			}) {
			case "diff":
				d.sourceOpenDiff(s.id, src)
			case "open":
				if view := d.explorerView(); view != nil {
					d.openExplorerFile(view, e.Path)
				}
			case "copy":
				mygo.Clipboard.WriteText(e.Path)
			case "change":
				d.sourceAction(s, "git.change", c.SourceControlRequest{Action: action, Area: e.Area, Paths: sourceMutationPaths(sourceSelectedChanges(s, e))})
			case "discard":
				d.openSelectedSourceDiscard(s, e)
			}
			d.sourceChangeActions(ctx, s, line, e.Area, false, func() []string {
				return sourceMutationPaths(sourceSelectedChanges(s, e))
			}, func() {
				d.openSelectedSourceDiscard(s, e)
			})
		})
	})
}

func (d *desktop) applySourceWorkspaceRevision(id string, status c.SourceControlStatus) {
	if d.data == nil {
		return
	}
	for i := range d.data.Projects {
		for j := range d.data.Projects[i].Workspaces {
			workspace := &d.data.Projects[i].Workspaces[j]
			if workspace.ID == id {
				workspace.Branch, workspace.Head = status.Branch, status.Head
				return
			}
		}
	}
}

func sourceRevisionChanged(before, after c.SourceControlStatus) bool {
	value := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	return value(before.Head) != value(after.Head) || value(before.Branch) != value(after.Branch) || value(before.Upstream) != value(after.Upstream)
}
