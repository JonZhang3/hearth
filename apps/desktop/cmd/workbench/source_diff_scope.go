package main

import (
	"cmp"
	"context"
	"slices"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// sourceDiffScopes holds the menu that chooses which changes a Diff shows, and what the menu
// asked for when it opened.
type sourceDiffScopes struct {
	menu u.ContextMenuState
	// commits are those that the target lacks, or the recent ones if there is no target.
	commits       []c.SourceControlCommit
	commitsTarget *string // The target they were read for; nil before the first read.
	noTurn        bool    // The Chat has no turn that changed files.
	request       uint64
}

// sourceLastTurn names the changes of the latest turn of a Chat that changed files. Without
// a turn ID the Runtime finds it, so the Diff follows the Chat.
func sourceLastTurn(thread, path string) c.GitDiffSource {
	return c.GitDiffSource{Kind: "chat-activity", ThreadID: thread, ActivityID: "latest", Path: path}
}

// sameSourceDiffScope reports whether two Diffs show the same changes, whichever file of
// them each one was opened for. The target of a comparison may change without another scope.
func sameSourceDiffScope(a, b *c.GitDiffTab) bool {
	if optionalID(a.Collection) != optionalID(b.Collection) || a.In() != b.In() {
		return false
	}
	x, y := a.Source, b.Source
	switch optionalID(a.Collection) {
	case "":
		return x.Kind == y.Kind && x.Checkout == y.Checkout && x.Path == y.Path && x.Area == y.Area && x.Target == y.Target && x.Commit == y.Commit && x.ActivityID == y.ActivityID
	case "commit":
		return x.Commit == y.Commit
	case "turn":
		return x.ThreadID == y.ThreadID && optionalID(x.TurnID) == optionalID(y.TurnID)
	}
	return true
}

// sourceDiffEntries lists the files of a Diff that shows a group of changes.
func (d *desktop) sourceDiffEntries(ctx context.Context, tab *c.GitDiffTab) ([]c.SourceControlDiffEntry, error) {
	in := c.SourceControlRequest{WorktreeID: tab.In(), Source: tab.Source, Collection: *tab.Collection}
	var changes []c.SourceControlChange
	var err error
	switch in.Collection {
	case "turn":
		var entries []c.SourceControlDiffEntry
		err = d.client.Request(ctx, "git.turnDiffFiles", in, &entries)
		return entries, err
	case "commit":
		err = d.client.Request(ctx, "git.commitFiles", c.SourceControlRequest{WorktreeID: tab.In(), Commit: tab.Source.Commit}, &changes)
	case "committed":
		var comparison c.SourceControlComparison
		err = d.client.Request(ctx, "git.compare", c.SourceControlRequest{WorktreeID: tab.In(), Target: tab.Source.Target}, &comparison)
		changes = comparison.Entries
	default:
		var status c.SourceControlStatus
		err = d.client.Request(ctx, "git.status", c.SourceControlRequest{WorktreeID: tab.In(), Collection: "uncommitted"}, &status)
		if in.Collection == "uncommitted" {
			return sourceUncommittedDiffEntries(status), err
		}
		// Whatever is not staged counts as unstaged, new files and conflicts too.
		changes = slices.DeleteFunc(status.Entries, func(change c.SourceControlChange) bool {
			return change.Area == "committed" || (change.Area == "staged") != (in.Collection == "staged")
		})
	}
	entries := make([]c.SourceControlDiffEntry, 0, len(changes))
	for _, change := range changes {
		src := sourceDiffEntry(change)
		if tab.Source.Kind != "status" {
			src.Kind, src.Area, src.Target, src.Commit = tab.Source.Kind, "", tab.Source.Target, tab.Source.Commit
		}
		entries = append(entries, c.SourceControlDiffEntry{GitDiffSource: src, Additions: change.Additions, Deletions: change.Deletions})
	}
	return entries, err
}

// rescopeSourceDiff makes a Diff load other changes. The files it shows stay until those have
// arrived, so the view is never empty in between. Only the way it is displayed carries over.
func (d *desktop) rescopeSourceDiff(v *sourceDiffView, tab *c.GitDiffTab) {
	v.tab = tab
	v.prefs = app.DiffTabPreference{FollowDefaultLayout: v.prefs.FollowDefaultLayout}
	v.expandAll = tab.ExpandAll != nil && *tab.ExpandAll
	v.focusRequest = optionalID(tab.FocusRequest)
	v.focused, v.pendingFocus, v.settlingFocus, v.findFile, v.turnRevision = "", "", "", "", ""
	v.restoring, v.failure = false, i18n.UserMessage{}
	d.reloadSourceDiff(v)
}

// showSourceDiffScope starts the view of newly loaded changes at its top. A file that was
// shown before keeps its content until the new one has loaded.
func (v *sourceDiffView) showSourceDiffScope() {
	v.list.ScrollTo(0, n.Start)
	for _, file := range v.files {
		file.open, file.hunkIndex = v.expandAll, -1
		file.findInput, file.reveal = "", nil
		file.state.SetSelectedLines(editor.DiffLineRange{}, false)
	}
}

// chooseSourceDiffScope makes a Diff show other changes in the same Tab.
func (d *desktop) chooseSourceDiffScope(tab *c.GitDiffTab, collection string, src c.GitDiffSource) {
	d.changeChatView(tab.WorktreeID, func(current *c.ChatView) (*c.ChatView, error) {
		i := slices.IndexFunc(current.Tabs, func(item c.ViewTab) bool { return item.TabIdentity().ID == tab.ID })
		if i < 0 {
			return current, nil
		}
		shown, ok := current.Tabs[i].(*c.GitDiffTab)
		if !ok {
			return current, nil
		}
		next, copy := *current, *shown
		copy.Collection, copy.Source, copy.ExpandAll = &collection, src, new(true)
		next.Tabs = slices.Clone(current.Tabs)
		next.Tabs[i] = &copy
		return &next, nil
	})
}

// sourceDiffChat names the ordinary Chat that the presented view belongs to. The view of an
// agent Terminal and the new-chat page have none.
func (d *desktop) sourceDiffChat() string {
	session := d.data.Session
	if session == nil || !slices.ContainsFunc(session.Tabs, func(tab c.ViewTab) bool {
		chat, ok := tab.(*c.ChatTab)
		return ok && chat.ThreadID == session.ViewID
	}) {
		return ""
	}
	return session.ViewID
}

// loadSourceDiffScopes reads what the open menu offers: whether the Chat has a last turn,
// and the commits. The commits wait until the branch to compare with is known.
func (d *desktop) loadSourceDiffScopes(v *sourceDiffView, s *sourceWorktree, opened bool, chat string) {
	scopes := &v.scopes
	if opened {
		scopes.commitsTarget = nil
	}
	if opened && chat != "" {
		in := c.SourceControlRequest{Source: sourceLastTurn(chat, ""), Collection: "turn"}
		sourceRead(d, d.sourceWorktreeFor(v.tab.WorktreeID), "git.turnDiffFiles", in, func(entries []c.SourceControlDiffEntry, err error) {
			scopes.noTurn = err != nil || len(entries) == 0
		})
	}
	if !d.explorerGitEnabled(s.id) {
		return
	}
	d.chooseSourceComparison(s)
	target := s.refs.comparisonTarget
	known := target != "" || s.status != nil && s.refs.remotesReady && s.refs.branches != nil
	if !known || scopes.commitsTarget != nil && *scopes.commitsTarget == target {
		return
	}
	scopes.commitsTarget = &target
	scopes.request++
	request := scopes.request
	sourceRead(d, s, "git.history", c.SourceControlRequest{Target: target}, func(history c.SourceControlHistory, err error) {
		if scopes.request == request {
			scopes.commits = history.Items
		}
	})
}

// sourceDiffScopeMenu names the changes that a Diff shows and offers the others: the last
// turn of the Chat, the changes in the Worktree by area, and the commits.
func (d *desktop) sourceDiffScopeMenu(ctx *n.Context, v *sourceDiffView) {
	t, tr, scopes := d.theme, d.tr, &v.scopes
	s := d.sourceWorktreeFor(cmp.Or(v.tab.Checkout, v.tab.WorktreeID))
	chat, shown := d.sourceDiffChat(), optionalID(v.tab.Collection)
	if shown == "turn" && v.tab.Source.TurnID != nil {
		shown = "" // One certain turn, which the menu does not offer.
	}
	names := map[string]string{
		"turn": tr.DiffViewerScopeLastTurn(), "uncommitted": tr.DiffViewerScopeUncommitted(), "unstaged": tr.DiffViewerScopeUnstaged(),
		"staged": tr.DiffViewerScopeStaged(), "committed": tr.DiffViewerScopeCommitted(),
	}
	label, named := names[shown]
	if !named {
		label = d.sourceDiffScopeTitle(v.tab)
	}

	var actions []u.ContextMenuAction
	if chat != "" {
		actions = append(actions, u.ContextMenuAction{ID: "turn", Label: names["turn"], Checked: new(shown == "turn"), Disabled: scopes.noTurn})
	}
	if d.explorerGitEnabled(s.id) {
		if len(actions) > 0 {
			actions = append(actions, u.ContextMenuAction{})
		}
		for _, id := range []string{"uncommitted", "unstaged", "staged"} {
			actions = append(actions, u.ContextMenuAction{ID: id, Label: names[id], Checked: new(shown == id)})
		}
		var commits []u.ContextMenuAction
		if s.refs.comparisonTarget != "" {
			commits = append(commits, u.ContextMenuAction{ID: "committed", Label: tr.DiffViewerScopeAllCommitted(), Checked: new(shown == "committed")})
			if len(scopes.commits) > 0 {
				commits = append(commits, u.ContextMenuAction{})
			}
		}
		for _, commit := range scopes.commits {
			current := shown == "commit" && v.tab.Source.Commit == commit.ID
			if current {
				label = commit.Subject
			}
			commits = append(commits, u.ContextMenuAction{ID: commit.ID, Label: commit.Subject, Hint: commit.ID[:min(len(commit.ID), 7)], Checked: &current})
		}
		actions = append(actions, u.ContextMenuAction{}, u.ContextMenuAction{ID: "commits", Label: names["committed"], Children: commits, Disabled: len(commits) == 0, OmitIconPlaceholder: true})
	}

	scopes.menu.MinWidth, scopes.menu.FitContent = 200, true
	trigger := t.Button(ctx, u.ButtonOptions{Label: tr.DiffViewerScopeTitle() + ": " + label, Variant: u.ButtonSecondary, Size: "sm", Popup: n.PopupMenu, Expanded: scopes.menu.Open, Children: func() {
		text := n.Text(ctx, label).SingleLine().MinWidth(0)
		t.TooltipIfTruncated(ctx, text, text, label)
		n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(14, 14).Shrink(0)
	}}).MinWidth(0).MaxWidth(280)
	wasOpen := scopes.menu.Open
	choice := t.ContextMenu(ctx, &scopes.menu, trigger, actions)
	// The subject of a commit is only known from the list, which a restored Tab has not read yet.
	if scopes.menu.Open || shown == "commit" && scopes.commitsTarget == nil {
		d.loadSourceDiffScopes(v, s, scopes.menu.Open && !wasOpen, chat)
	}

	src := c.GitDiffSource{Kind: "status", Area: "unstaged", Path: v.tab.Source.Path}
	switch choice {
	case "":
		return
	case "turn":
		src = sourceLastTurn(chat, src.Path)
	case "staged":
		src.Area = "staged"
	case "uncommitted", "unstaged":
	case "committed":
		src = c.GitDiffSource{Kind: "committed", Target: s.refs.comparisonTarget, Path: src.Path}
	default:
		src, choice = c.GitDiffSource{Kind: "commit", Commit: choice, Path: src.Path}, "commit"
	}
	d.chooseSourceDiffScope(v.tab, choice, src)
}
