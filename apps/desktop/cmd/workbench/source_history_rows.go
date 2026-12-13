package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/fileicons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type sourceHistoryRow struct {
	key, label, detail string
	graph              sourceGraphRow
	file               *sourceFileRow
	commit             string
	worktree           bool
}

func (d *desktop) sourceHistoryRows(s *sourceWorktree, tree bool) []sourceHistoryRow {
	r, tr := &s.refs, d.tr
	filtered := r.historyQuery != "" || r.historyFilterCount() > 0
	scope := r.history.Scope
	divergence := r.historyContext.Divergence
	var rows []sourceHistoryRow
	appendFiles := func(scope string, entries []c.SourceControlChange, lanes []sourceGraphLane) {
		files := make([]*c.SourceControlChange, 0, len(entries))
		for i := range entries {
			files = append(files, &entries[i])
		}
		for _, file := range projectSourceFiles(files, tree, func(path string) bool {
			return r.historyFolders[scope+":"+path]
		}) {
			key := scope + ":" + file.path
			if file.file != nil {
				key += ":" + file.file.Area
			}
			rows = append(rows, sourceHistoryRow{key: key, graph: sourceGraphRow{output: lanes}, file: &file, commit: scope})
		}
	}
	graphs := sourceHistoryLanes(r.history.Items, scope, filtered)
	var incoming *sourceGraphRow
	if !filtered && divergence != nil && divergence.Behind > 0 && divergence.MergeBase != nil {
		color := "upstream"
		if scope != nil && scope.Mode == "comparison" {
			color = "comparison"
		}
		base := *divergence.MergeBase
		if slices.ContainsFunc(graphs, func(graph sourceGraphRow) bool { return graph.item.ID == base }) {
			for i := len(graphs) - 1; i >= 0; i-- {
				graph := &graphs[i]
				lane := slices.Index(graph.output, sourceGraphLane{base, color})
				if lane < 0 {
					continue
				}
				if len(graph.item.ParentIDs) != 2 || !slices.Contains(graph.item.ParentIDs, base) {
					incoming = &sourceGraphRow{output: graph.output, lane: lane, color: color, boundary: true}
				}
				break
			}
		}
	}
	for _, graph := range graphs {
		commit := graph.item
		if graph.gap {
			rows = append(rows, sourceHistoryRow{key: "gap:" + commit.ID, label: tr.SourceControlHistoryHiddenCommits(), graph: sourceGraphRow{gap: true}})
			graph.gap = false
		}
		if !filtered && s.status != nil && scope != nil && scope.Current != nil && scope.Current.Revision == commit.ID {
			currentIncluded := scope.Mode == "all" || slices.ContainsFunc(scope.Heads, func(ref c.SourceControlHistoryReference) bool {
				return ref.Revision == commit.ID
			})
			if currentIncluded && (len(s.status.Entries) > 0 || divergence != nil && divergence.Ahead > 0) {
				graph.input = slices.Clone(graph.input)
				if graph.lane == len(graph.input) {
					graph.input = append(graph.input, sourceGraphLane{commit.ID, "current"})
				} else {
					graph.input[graph.lane].color = "current"
				}
				boundary := sourceGraphRow{output: graph.input, lane: graph.lane, color: "current", boundary: true, startsGraph: len(rows) == 0}
				if len(s.status.Entries) > 0 {
					rows = append(rows, sourceHistoryRow{key: "worktree", label: tr.SourceControlHistoryWorktreeChanges(), detail: fmt.Sprint(len(s.status.Entries)), graph: boundary, worktree: true})
					if r.historyWorktreeExpanded {
						appendFiles("worktree", s.status.Entries, graph.input)
					}
				}
				if divergence != nil && divergence.Ahead > 0 {
					boundary.startsGraph = len(rows) == 0
					rows = append(rows, sourceHistoryRow{key: "outgoing", label: tr.SourceControlHistoryOutgoingChanges(), detail: divergence.Ref.Name, graph: boundary})
				}
			}
		}
		if incoming != nil && *divergence.MergeBase == commit.ID {
			rows = append(rows, sourceHistoryRow{key: "incoming:" + commit.ID, label: tr.SourceControlHistoryIncomingChanges(), detail: divergence.Ref.Name, graph: *incoming})
		}
		rows = append(rows, sourceHistoryRow{key: "commit:" + commit.ID, graph: graph})
		if r.expandedCommits[commit.ID] {
			appendFiles(commit.ID, r.commits[commit.ID], graph.output)
			if r.loadingCommitFiles[commit.ID] {
				rows = append(rows, sourceHistoryRow{key: "loading:" + commit.ID, label: tr.SourceControlHistoryLoadingFiles(), graph: sourceGraphRow{output: graph.output}})
			}
		}
	}
	return rows
}

func (d *desktop) sourceHistoryPanel(ctx *n.Context, s *sourceWorktree) {
	r, t, tr := &s.refs, d.theme, d.tr
	d.loadSourceRemotes(s)
	repositoryURL := sourceGitHubRepositoryURL(r.remotes)
	tree := d.data.Session.Sidebar.SourceControl.HistoryViewMode != "list"
	n.Column(ctx).Grow(1).MinHeight(0).Children(func() {
		n.Column(ctx).FillWidth().PaddingX(5).Children(func() { d.sourceHistorySearch(ctx, s) })
		if len(r.history.Items) == 0 {
			n.Row(ctx).FillWidth().Justify(n.Center).PaddingY(16).Children(func() {
				if r.historyLoading && r.history.Scope == nil {
					t.Spinner(ctx, tr.SourceControlRefreshing())
				} else {
					n.Text(ctx.Key("no-matching-commits"), tr.SourceControlHistoryNoResults()).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
				}
			})
		}
		rows := d.sourceHistoryRows(s, tree)
		rowCount := len(rows)
		if r.history.NextCursor != nil {
			rowCount++
		}
		r.commitList.KeepOffset = true
		list := n.List(ctx, &r.commitList, rowCount).Grow(1).MinHeight(0)
		width := list.Bounds().W
		laneLimit, laneWidth := 8, float32(11)
		switch {
		case width > 0 && width < 280:
			laneLimit, laneWidth = 4, 8
		case width == 0 || width < 420:
			laneLimit, laneWidth = 6, 10
		}
		list.ItemKey(func(i int) any {
			if i == len(rows) {
				return "history:load-more"
			}
			return rows[i].key
		}).Rows(func(item n.ListRow) {
			ctx := item.Context
			if item.Index == len(rows) {
				n.Row(ctx).FillWidth().Height(32).AlignItems(n.Center).Justify(n.Center).Children(func() {
					label := tr.SourceControlLoadMore()
					if t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "sm", Disabled: r.historyLoading, Children: func() {
						if r.historyLoading {
							t.Spinner(ctx, tr.SourceControlRefreshing())
						}
						n.Text(ctx, label)
					}}).Clicked() {
						d.refreshSourceHistory(s, true)
					}
				})
				return
			}
			row := rows[item.Index]
			switch {
			case row.graph.item.ID != "":
				d.sourceHistoryCommitRow(ctx, s, row.graph, repositoryURL, width, laneLimit, laneWidth)
			case row.file != nil:
				d.sourceHistoryFileRow(ctx, s, row, tree, laneLimit, laneWidth)
			default:
				line := n.Row(ctx)
				if row.worktree {
					line = d.theme.ButtonBase(ctx, false).Label(row.label).Expanded(r.historyWorktreeExpanded).FocusRing(true).FocusRingOffset(-2).FocusRingColor(t.Tokens.Color("ring"))
					if line.Clicked() {
						r.historyWorktreeExpanded = !r.historyWorktreeExpanded
					}
				}
				d.sourceHistoryRowStyle(line, row.worktree && line.Hovered())
				line.Children(func() {
					d.sourceHistoryGraph(ctx, row.graph, laneLimit, laneWidth)
					n.Text(ctx, row.label).SingleLine().Grow(1).MinWidth(0).TextColor(t.Tokens.Color("muted-foreground"))
					if row.detail != "" && width >= 280 {
						n.Text(ctx, row.detail).SingleLine().Shrink(1).MaxWidth(width * .55).TextColor(t.Tokens.Color("muted-foreground"))
					}
				})
			}
		})
		// Prefetch older commits when the visible range approaches the loaded edge.
		_, lastVisible := r.commitList.Visible()
		if cursor := r.history.NextCursor; cursor != nil && *cursor != r.historyAutoCursor &&
			!r.historyLoading && r.historySearchTimer == nil && lastVisible >= 0 && lastVisible+12 >= rowCount-5 {
			r.historyAutoCursor = *cursor
			d.refreshSourceHistory(s, true)
		}
	})
}

func (d *desktop) sourceHistoryRowStyle(line n.Element, highlighted bool) {
	line.Row().FillWidth().MinWidth(0).Height(32).PaddingEnd(8).Gap(4).AlignItems(n.Center).Justify(n.Start).Radius(u.RadiusLG).FontSize(d.theme.UIFontSize).FontWeight(400)
	if highlighted {
		line.Background(d.theme.Tokens.Color("state-hover"))
	}
}

func (d *desktop) sourceHistoryCommitRow(ctx *n.Context, s *sourceWorktree, graph sourceGraphRow, repositoryURL string, width float32, laneLimit int, laneWidth float32) {
	r, t, tr := &s.refs, d.theme, d.tr
	commit := graph.item
	expanded := r.expandedCommits[commit.ID]
	line := d.theme.ButtonBase(ctx, false).Label(commit.Subject).Expanded(expanded).HasPopup(n.PopupMenu).FocusRing(true).FocusRingOffset(-2).FocusRingColor(t.Tokens.Color("ring"))
	menu := n.Local(line, "source-commit-menu", func() u.ContextMenuState { return u.ContextMenuState{Width: 320} })
	d.sourceHistoryRowStyle(line, line.Hovered() || menu.Open)
	if line.Clicked() {
		r.expandedCommits[commit.ID] = !expanded
		if _, loaded := r.commits[commit.ID]; !expanded && !loaded && !r.loadingCommitFiles[commit.ID] {
			r.loadingCommitFiles[commit.ID] = true
			sourceRead(d, s, "git.commitFiles", c.SourceControlRequest{Commit: commit.ID}, func(entries []c.SourceControlChange, err error) {
				delete(r.loadingCommitFiles, commit.ID)
				if err != nil {
					s.failure = tr.UserError(err, "sourceControl.notifications.refreshFailed")
					delete(r.expandedCommits, commit.ID)
					return
				}
				r.commits[commit.ID] = entries
			})
		}
	}
	date := sourceCommitDate(commit.CommittedAt, tr.Locale)
	line.Children(func() {
		d.sourceHistoryGraph(ctx, graph, laneLimit, laneWidth)
		d.sourceRowChevron(ctx, expanded, 12)
		n.Text(ctx, commit.Subject).MinWidth(0).Grow(1).SingleLine()
		if width >= 360 {
			n.Text(ctx, commit.Author).SingleLine().MaxWidth(96).TextColor(t.Tokens.Color("muted-foreground"))
		}
		if width >= 420 {
			n.Text(ctx, date).SingleLine().Shrink(0).TextColor(t.Tokens.Color("muted-foreground"))
		}
		if laneLimit > 4 {
			d.sourceHistoryRefBadges(ctx, graph, r.remotes, laneLimit/2-2, width*.45)
		}
	})
	if !menu.Open {
		description := fmt.Sprintf("%s\n%s <%s>\n%s\n%s", sourceShortCommitID(commit.ID), commit.Author, commit.AuthorEmail, date, commit.Subject)
		t.TooltipContent(ctx, line, description, u.TooltipOptions{Side: n.AnchorLeft}, func() {
			n.Column(ctx).Gap(2).Children(func() {
				n.Text(ctx, sourceShortCommitID(commit.ID)).Font(t.UIMonospaceFont)
				d.sourceCommitAuthor(ctx, repositoryURL, commit, u.AvatarXSmall)
				n.Text(ctx, date)
				n.Text(ctx, commit.Subject)
			})
		})
	}
	actions := []u.ContextMenuAction{
		{ID: "hash", Label: tr.SourceControlCopyCommitHash(), Icon: "Copy01Icon"},
		{ID: "message", Label: tr.SourceControlCopyCommitMessage(), Icon: "Copy01Icon"},
		{},
		{ID: "tag", Label: tr.SourceControlCreateTag(), Icon: "Tag01Icon", Disabled: s.busy},
	}
	if repositoryURL != "" && githubCommitID.MatchString(commit.ID) {
		actions = append(actions, u.ContextMenuAction{ID: "github", Label: tr.SourceControlOpenOnGitHub(), Icon: "GithubIcon"})
	}
	switch t.SecondaryContextMenuWithHeader(ctx, menu, line, actions, func() {
		n.Column(ctx).Padding(8, 10).Gap(4).FontSize(t.UIFontSize).Children(func() {
			n.Text(ctx, commit.Subject).FontWeight(500)
			d.sourceCommitAuthor(ctx, repositoryURL, commit, u.AvatarSmall).TextColor(t.Tokens.Color("muted-foreground"))
			n.Row(ctx).FillWidth().AlignItems(n.Center).Justify(n.SpaceBetween).Gap(8).Children(func() {
				n.Text(ctx, date).MinWidth(0).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
				n.Text(ctx, sourceShortCommitID(commit.ID)).Shrink(0).Font(t.UIMonospaceFont).TextColor(t.Tokens.Color("faint-foreground"))
			})
		})
	}) {
	case "hash":
		mygo.Clipboard.WriteText(commit.ID)
		if d.toasts != nil {
			d.toasts.Show(u.ToastSuccess, tr.SourceControlCommitHashCopied(), u.ToastOptions{})
		}
	case "message":
		mygo.Clipboard.WriteText(commit.Message)
		if d.toasts != nil {
			d.toasts.Show(u.ToastSuccess, tr.SourceControlCommitMessageCopied(), u.ToastOptions{})
		}
	case "tag":
		d.setSourceRefDialog(r, sourceRefDialog{method: "git.createTag", request: c.SourceControlRequest{Commit: commit.ID}})
	case "github":
		if err := mygo.Shell.OpenExternal(repositoryURL + "/commit/" + commit.ID); err != nil && d.toasts != nil {
			d.toasts.Show(u.ToastError, tr.UserError(err, "userErrors.git"), u.ToastOptions{})
		}
	}
}

// sourceCommitAuthor shows a commit's author with their avatar, wherever the
// commit's details appear.
func (d *desktop) sourceCommitAuthor(ctx *n.Context, repositoryURL string, commit c.SourceControlCommit, size u.AvatarSize) n.Element {
	t := d.theme
	gap := float32(6)
	if size == u.AvatarXSmall {
		gap = 4
	}
	return n.Row(ctx).AlignItems(n.Center).Gap(gap).Children(func() {
		t.Avatar(ctx, u.AvatarOptions{Image: d.sourceGitHubAuthorAvatar(repositoryURL, commit.ID, commit.AuthorEmail), Alt: commit.Author, Fallback: sourceAuthorInitials(commit.Author), Size: size})
		n.Text(ctx, fmt.Sprintf("%s <%s>", commit.Author, commit.AuthorEmail)).MinWidth(0).SingleLine()
	})
}

func sourceAuthorInitials(author string) string {
	words := strings.Fields(author)
	if len(words) == 0 {
		return "?"
	}
	initials := []rune{[]rune(words[0])[0]}
	if len(words) > 1 {
		initials = append(initials, []rune(words[len(words)-1])[0])
	}
	return strings.ToUpper(string(initials))
}

func sourceCommitDate(raw, locale string) string {
	date, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return raw
	}
	date = date.Local()
	if strings.HasPrefix(locale, "zh") || strings.HasPrefix(locale, "ja") {
		return fmt.Sprintf("%d年%d月%d日", date.Year(), date.Month(), date.Day())
	}
	return date.Format("Jan 2, 2006")
}

func (d *desktop) sourceHistoryRefBadges(ctx *n.Context, graph sourceGraphRow, remotes []c.SourceControlRemote, limit int, maxWidth float32) {
	type badge struct {
		ref         c.SourceControlHistoryReference
		color, name string
		rank        int
	}
	var refs []badge
	locals, remoteCounts := map[string]bool{}, map[string]int{}
	for _, ref := range graph.item.Refs {
		color, ok := graph.refColors[ref.FullName]
		if !ok {
			continue
		}
		item := badge{ref: ref, color: color, rank: 3}
		switch ref.Kind {
		case "local":
			item.rank = 1
			locals[ref.Name] = true
		case "remote":
			item.rank = 2
			for _, remote := range remotes {
				if name, ok := strings.CutPrefix(ref.FullName, "refs/remotes/"+remote.Name+"/"); ok {
					item.name = name
					break
				}
			}
			if item.name == "HEAD" || strings.HasPrefix(item.name, "HEAD -> ") {
				continue
			}
			remoteCounts[item.name]++
		}
		if ref.IsHead {
			item.rank = 0
		}
		refs = append(refs, item)
	}
	refs = slices.DeleteFunc(refs, func(item badge) bool { return item.name != "" && locals[item.name] && remoteCounts[item.name] == 1 })
	slices.SortFunc(refs, func(a, b badge) int {
		if a.rank != b.rank {
			return a.rank - b.rank
		}
		return strings.Compare(a.ref.FullName, b.ref.FullName)
	})
	if len(refs) == 0 {
		return
	}
	t := d.theme
	n.Row(ctx).MaxWidth(maxWidth).MinWidth(0).Shrink(1).Gap(4).AlignItems(n.Center).Clip().Children(func() {
		for _, item := range refs[:min(limit, len(refs))] {
			icon := "GitBranchIcon"
			switch {
			case item.ref.IsHead:
				icon = "Target02Icon"
			case item.ref.Kind == "remote":
				icon = "CloudIcon"
			case item.ref.Kind == "tag":
				icon = "Tag01Icon"
			}
			n.Row(ctx).MaxWidth(112).MinWidth(0).Shrink(1).Height(20).PaddingX(6).Gap(4).AlignItems(n.Center).Radius(u.RadiusLG).
				Background(t.Tokens.Color("git-ref-" + item.color)).TextColor(t.Tokens.Color("background")).FontSize(t.CaptionFontSize()).FontWeight(500).Children(func() {
				n.Icon(ctx, icons.Get(icon, true)).Size(12, 12).Shrink(0).AccessHidden(true)
				n.Text(ctx, item.ref.Name).SingleLine().MinWidth(0)
			})
		}
		if hidden := len(refs) - limit; hidden > 0 {
			t.Badge(ctx, u.BadgeOptions{Label: fmt.Sprintf("+%d", hidden), Variant: "secondary"}).Shrink(0).FontFeatures("tnum")
		}
	})
}

func (d *desktop) sourceRowChevron(ctx *n.Context, expanded bool, size float32) {
	chevron := n.Icon(ctx, icons.Get("ArrowDown01Icon", true)).Size(size, size).Shrink(0).AccessHidden(true).TextColor(d.theme.Tokens.Color("muted-foreground"))
	angle := float32(-90)
	if expanded {
		angle = 0
	}
	if !ctx.Preferences().ReduceMotion {
		angle = chevron.AnimateTo("source-disclosure", angle, d.theme.Tokens.Animation("motion-base", "easing-standard"))
	}
	chevron.Rotate(angle)
}

func (d *desktop) sourceHistoryFileRow(ctx *n.Context, s *sourceWorktree, row sourceHistoryRow, tree bool, laneLimit int, laneWidth float32) {
	file, t := row.file, d.theme
	line := d.theme.ButtonBase(ctx, false).Label(file.path).FocusRing(true).FocusRingOffset(-2).FocusRingColor(t.Tokens.Color("ring"))
	d.sourceHistoryRowStyle(line, line.Hovered())
	line.Children(func() {
		d.sourceHistoryGraph(ctx, row.graph, laneLimit, laneWidth)
		inset := float32(file.depth*16 + 4)
		if tree {
			inset = float32(file.depth*16 + 8)
			if file.file != nil {
				inset += 20
			}
		}
		n.Row(ctx).Grow(1).MinWidth(0).Gap(4).PaddingStart(inset).AlignItems(n.Center).Children(func() {
			if file.file == nil {
				d.sourceRowChevron(ctx, file.expanded, 16)
				icon := "Folder01Icon"
				if file.expanded {
					icon = "FolderOpenIcon"
				}
				n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("muted-foreground"))
			} else {
				size := float32(16)
				if !tree {
					size = 14
				}
				n.Box(ctx).Size(size, size).Shrink(0).Children(func() { fileicons.Draw(ctx, file.path, t.Tokens.Dark) })
			}
			label := n.Text(ctx, file.label).SingleLine().MinWidth(0)
			if file.parent != "" {
				n.Text(ctx, file.parent).SingleLine().MinWidth(0).Grow(1).TextColor(t.Tokens.Color("muted-foreground"))
			} else {
				label.Grow(1)
			}
			status := ""
			if file.file == nil {
				status = fmt.Sprint(len(file.children))
			} else if file.file.Status != "" {
				status = strings.ToUpper(file.file.Status[:1])
			}
			n.Text(ctx, status).Shrink(0).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
		})
	})
	if file.file == nil {
		line.Expanded(file.expanded)
		if line.Clicked() {
			for _, path := range file.compactPaths {
				s.refs.historyFolders[row.commit+":"+path] = file.expanded
			}
		}
	} else if line.Clicked() {
		src := sourceDiffEntry(*file.file)
		if row.commit != "worktree" {
			src.Kind, src.Commit, src.Area = "commit", row.commit, ""
		}
		d.sourceOpenDiff(s.id, src)
	}
}
