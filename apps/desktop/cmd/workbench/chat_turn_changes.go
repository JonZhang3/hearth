package main

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/fileicons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

const chatEmptyTurnDiff = "empty"

// chatChangeGroup holds the files that a turn changed in one checkout.
type chatChangeGroup struct {
	// checkout is empty for the Chat's own Worktree.
	checkout string
	files    []*c.SourceControlChange
	// directories are the line counts of the folders, by path.
	directories map[string]c.SourceControlLineStats
}

// chatChangeRow is a row of the changes card: a file, a folder, or the name of a repository.
type chatChangeRow struct {
	sourceFileRow
	checkout string
	heading  bool
}

// key tells rows of two repositories with the same path apart.
func (r chatChangeRow) key() string { return r.checkout + "\x00" + r.path }

type chatTurnChangesState struct {
	request  uint64
	revision string
	// groups are the changed files by repository, the Chat's own first.
	groups []chatChangeGroup
	rows   []chatChangeRow
	// folders are the collapsed ones, by the key of their row.
	folders           map[string]bool
	expanded, partial bool
	total             c.SourceControlLineStats
	list              n.ListState
	retryAfter        time.Time
}

func (s *chatTurnChangesState) project() {
	s.rows = nil
	for _, group := range s.groups {
		if len(s.groups) > 1 || group.checkout != "" {
			s.rows = append(s.rows, chatChangeRow{checkout: group.checkout, heading: true})
		}
		for _, row := range projectSourceFiles(group.files, true, func(path string) bool { return s.folders[group.checkout+"\x00"+path] }) {
			s.rows = append(s.rows, chatChangeRow{sourceFileRow: row, checkout: group.checkout})
		}
	}
}

// directories are the line counts of the folders that a row belongs to.
func (s *chatTurnChangesState) directories(row chatChangeRow) map[string]c.SourceControlLineStats {
	for _, group := range s.groups {
		if group.checkout == row.checkout {
			return group.directories
		}
	}
	return nil
}

// Load the durable turn, including evidence outside the current transcript page.
func (d *desktop) chatTurnChanges(ctx *n.Context, view *chatView, turn, revision string) {
	thread := view.snapshot.Thread
	// A host-run Chat reads its turn evidence through the Worktree's Relay.
	if revision == chatEmptyTurnDiff || view.snapshot.Execution.TranscriptOnly() {
		return
	}
	if changed := view.projection.changedTurn; turn != changed {
		// A turn that changes files ends the Diffs of the turns before it, so read them again.
		revision += ":" + changed
	}
	if view.turnChanges == nil {
		view.turnChanges = map[string]*chatTurnChangesState{}
	}
	state := view.turnChanges[turn]
	if state == nil || state.revision != revision || !state.retryAfter.IsZero() && ctx.Now().After(state.retryAfter) {
		if state == nil {
			state = &chatTurnChangesState{folders: map[string]bool{}}
		}
		state.revision, state.retryAfter = revision, time.Time{}
		state.request++
		next, request := state, state.request
		view.turnChanges[turn] = state
		go func() {
			call, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			var summaries []c.SourceControlTurnSummary
			err := d.client.Request(call, "git.turnChanges", c.SourceControlRequest{WorktreeID: thread.WorktreeID, ThreadID: thread.ID, TurnIDs: []string{turn}}, &summaries)
			var groups []chatChangeGroup
			var total c.SourceControlLineStats
			if err == nil && len(summaries) == 1 && summaries[0].TurnID == turn {
				groups, total = chatChangeGroups(summaries[0].Files)
			}
			mygo.RunOnMain(func() {
				if d.chat.views[thread.ID] != view || view.turnChanges[turn] != next || next.request != request {
					return
				}
				if err != nil {
					next.retryAfter = time.Now().Add(5 * time.Second)
					return
				}

				next.groups, next.total = groups, total
				next.partial = len(summaries) == 1 && summaries[0].State != "ready"
				next.project()
				d.window.Invalidate()
			})
		}()
	}
	if len(state.groups) == 0 {
		return
	}
	open := func(checkout, path string, all bool) {
		src := c.GitDiffSource{Kind: "chat-activity", ThreadID: thread.ID, TurnID: &turn, ActivityID: "turn:" + turn, Path: path}
		if turn == view.projection.changedTurn && view.minimap.window == nil {
			src = sourceLastTurn(thread.ID, path)
		}
		src.Checkout = checkout
		d.sourceOpenDiffWithExpansion(thread.WorktreeID, src, all)
	}
	d.renderChatTurnChanges(ctx.Key("changes:"+turn), state, view, open)
}

// chatChangeHasDiff reports whether the content of a changed file is stored. Only the latest
// turn that changed files keeps it.
func chatChangeHasDiff(file *c.SourceControlChange) bool {
	return file.Status != "missing" && file.Status != c.SourceControlDiffExpired
}

// chatChangeGroups sorts the changed files of a turn by repository, with the line counts of
// all of them, which are empty unless every file has its own.
func chatChangeGroups(diffs []c.SourceControlDiff) ([]chatChangeGroup, c.SourceControlLineStats) {
	var groups []chatChangeGroup
	var total c.SourceControlLineStats
	complete := true
	for _, file := range diffs {
		if file.Additions == nil || file.Deletions == nil {
			complete = false
		}
		i := slices.IndexFunc(groups, func(group chatChangeGroup) bool { return group.checkout == file.Checkout })
		if i < 0 {
			i = len(groups)
			groups = append(groups, chatChangeGroup{checkout: file.Checkout})
		}
		groups[i].files = append(groups[i].files, &c.SourceControlChange{Path: file.Path, Status: file.State, Additions: file.Additions, Deletions: file.Deletions})
		if file.Additions != nil {
			total.Additions += *file.Additions
		}
		if file.Deletions != nil {
			total.Deletions += *file.Deletions
		}
	}
	if !complete {
		total = c.SourceControlLineStats{}
	}
	slices.SortStableFunc(groups, func(a, b chatChangeGroup) int {
		switch {
		case a.checkout == "" && b.checkout != "":
			return -1
		case a.checkout != "" && b.checkout == "":
			return 1
		}
		return 0
	})
	for i := range groups {
		groups[i].directories = chatChangeDirectories(groups[i].files)
	}
	return groups, total
}

// chatChangeDirectories adds up the line counts of each folder.
func chatChangeDirectories(files []*c.SourceControlChange) map[string]c.SourceControlLineStats {
	directories := map[string]c.SourceControlLineStats{}
	// A directory count is exact only if every descendant has that count.
	for _, row := range projectSourceFiles(files, true, func(string) bool { return false }) {
		if row.file != nil {
			continue
		}
		var stats c.SourceControlLineStats
		addedKnown, deletedKnown := true, true
		for _, file := range row.children {
			if file.Additions == nil {
				addedKnown = false
			} else {
				stats.Additions += *file.Additions
			}
			if file.Deletions == nil {
				deletedKnown = false
			} else {
				stats.Deletions += *file.Deletions
			}
		}
		if !addedKnown {
			stats.Additions = 0
		}
		if !deletedKnown {
			stats.Deletions = 0
		}
		directories[row.path] = stats
	}
	return directories
}

func (d *desktop) renderChatTurnChanges(ctx *n.Context, state *chatTurnChangesState, view *chatView, open func(string, string, bool)) {
	t, tr := d.theme, d.tr
	const previewRows = 3
	const rowHeight = 32
	const maxTreeHeight = 320

	card := n.Column(ctx).FillWidth().MinWidth(0).Margin(12, 0).Clip().Radius(u.Radius2XL).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("background")).Role(n.RoleRegion).Label(tr.DiffViewerTurn())
	width := card.LayoutBounds().W
	compact := width < 460
	rows := state.rows // Folder toggles may replace the projection during this build.
	// The preview counts files and folders, not the names of repositories.
	preview, shown := 0, 0
	for preview < len(rows) && shown < previewRows {
		if !rows[preview].heading {
			shown++
		}
		preview++
	}
	files, folders := 0, 0
	for _, group := range state.groups {
		files += len(group.files)
		folders += len(group.directories)
	}
	hasMore := len(rows) > preview
	expanded := state.expanded && hasMore
	card.Children(func() {
		var header n.Element
		n.Row(ctx).FillWidth().MinWidth(0).MinHeight(40).AlignItems(n.Center).Gap(4).Padding(6, 8).Background(t.Tokens.Color("sunken")).Children(func() {
			header = n.Column(ctx.Key("summary")).Grow(1).MinWidth(0).Gap(2)
			header.Children(func() {
				n.Row(ctx).FillWidth().MinWidth(0).AlignItems(n.Center).Gap(6).Children(func() {
					n.Text(ctx, tr.DiffViewerTurnFiles(files)).SingleLine().MinWidth(0).FontWeight(500).FontFeatures("tnum")
					d.chatChangeStats(ctx, state.total)
				})
				if state.partial {
					n.Text(ctx, tr.DiffViewerPartialTurn()).SingleLine().MinWidth(0).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
				}
			})
			view.reading.Mark(header, false)
			if state.expanded && folders > 0 {
				label, icon := tr.DiffViewerCollapseFolders(), "UnfoldLessIcon"
				if len(state.folders) > 0 {
					label, icon = tr.DiffViewerExpandFolders(), "UnfoldMoreIcon"
				}
				if d.sourceIcon(ctx, label, icon, false).Clicked() {
					view.holdChatTitle(header)
					if len(state.folders) > 0 {
						clear(state.folders)
					} else {
						for _, group := range state.groups {
							for path := range group.directories {
								state.folders[group.checkout+"\x00"+path] = true
							}
						}
					}
					state.project()
				}
			}
			var firstFile *c.SourceControlChange
			firstCheckout := ""
			for _, group := range state.groups {
				if i := slices.IndexFunc(group.files, chatChangeHasDiff); i >= 0 {
					firstFile, firstCheckout = group.files[i], group.checkout
					break
				}
			}
			if firstFile == nil {
				return
			}
			var diff n.Element
			if compact {
				diff = d.sourceIcon(ctx, tr.DiffViewerOpenTurnDiff(), "FolderViewIcon", false)
			} else {
				diff = t.Button(ctx, u.ButtonOptions{Label: tr.DiffViewerOpenTurnDiff(), Variant: u.ButtonOutline, Size: "sm"})
			}
			if diff.Clicked() {
				open(firstCheckout, firstFile.Path, true)
			}
		})
		n.Column(ctx).FillWidth().MinWidth(0).BorderWidth(1, 0, 0, 0).BorderColor(t.Tokens.Color("edge")).Children(func() {
			if expanded {
				n.List(ctx.Key("full-tree"), &state.list, len(rows)).FillWidth().Padding(6).Height(min(maxTreeHeight, 12+float32(len(rows))*rowHeight)).ItemKey(func(i int) any { return rows[i].key() }).Rows(func(r n.ListRow) {
					d.chatChangeFileRow(r.Context, state, view, rows[r.Index], compact, open)
				})
			} else {
				// The preview has no scroll owner. Wheel and trackpad input reach the timeline directly.
				n.Column(ctx.Key("preview")).FillWidth().MinHeight(12 + rowHeight).Padding(6).Children(func() {
					for _, row := range rows[:preview] {
						d.chatChangeFileRow(ctx.Key(row.key()), state, view, row, compact, open)
					}
				})
			}
		})
		if hasMore || state.expanded {
			label, icon := tr.ChatSideViewMore(), "ChevronsDownIcon"
			if state.expanded {
				label, icon = tr.ChatShowLess(), "ChevronsUpIcon"
			}
			more := t.Button(ctx.Key("toggle-preview"), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "sm", Children: func() {
				n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).AccessHidden(true)
			}}).FillWidth().Expanded(state.expanded)
			if more.Clicked() {
				view.holdChatTitle(header)
				state.expanded = !state.expanded
				if !state.expanded {
					state.list.ScrollTo(0, n.Start)
				}
			}
		}
	})
}

func (d *desktop) chatChangeFileRow(rc *n.Context, state *chatTurnChangesState, view *chatView, row chatChangeRow, compact bool, open func(string, string, bool)) {
	t, tr := d.theme, d.tr
	directories := state.directories(row)
	indent := float32(8 + max(0, row.depth-1)*14)
	if compact {
		indent = float32(4 + min(3, max(0, row.depth-1))*8)
	}
	if row.heading {
		// It starts where the rows below do, which have a border.
		n.Row(rc).FillWidth().Height(32).Shrink(0).PaddingX(indent + 1).AlignItems(n.Center).Children(func() {
			n.Text(rc, d.checkoutName(cmp.Or(row.checkout, view.snapshot.Thread.WorktreeID))).SingleLine().MinWidth(0).
				FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
		})
		return
	}
	content := func() {
		color := t.Tokens.Color("foreground")
		if row.file == nil {
			color = t.Tokens.Color("muted-foreground")
			d.sourceRowChevron(rc, row.expanded, 14)
			n.Icon(rc, icons.Get("Folder01Icon", false)).Size(16, 16).Shrink(0).TextColor(color)
		} else {
			if len(directories) > 0 {
				n.Box(rc).Size(14, 14).Shrink(0)
			}
			n.Box(rc).Size(16, 16).Shrink(0).Children(func() { fileicons.Draw(rc, row.path, t.Tokens.Dark) })
		}
		name := n.Text(rc, row.label).Grow(1).MinWidth(0).SingleLine().FontWeight(400).TextColor(color)
		t.TooltipIfTruncated(rc, name, name, row.path)
		stats := directories[row.path]
		if file := row.file; file != nil {
			if file.Status == "missing" {
				if compact {
					icon := n.Icon(rc, icons.Get("UnavailableIcon", false)).Size(14, 14).Shrink(0).Label(tr.DiffViewerUnavailable()).TextColor(t.Tokens.Color("icon"))
					t.Tooltip(rc, icon, tr.DiffViewerUnavailable())
				} else {
					n.Text(rc, tr.DiffViewerUnavailable()).SingleLine().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
				}
				return
			}
			if file.Additions != nil {
				stats.Additions = *file.Additions
			}
			if file.Deletions != nil {
				stats.Deletions = *file.Deletions
			}
		}
		d.chatChangeStats(rc, stats)
	}
	place := func(e n.Element) n.Element {
		return e.FillWidth().Height(32).Radius(u.RadiusMD).Gap(8).Padding(4, 8).PaddingStart(indent).Justify(n.Start)
	}
	if row.file != nil && !chatChangeHasDiff(row.file) {
		// The transparent border keeps the row in line with the buttons of other rows.
		place(n.Row(rc).AlignItems(n.Center).Border(1, n.Transparent)).Children(content)
		return
	}
	button := place(t.Button(rc, u.ButtonOptions{Label: row.path, Variant: u.ButtonGhost, Children: content}))
	if row.file == nil {
		button.Expanded(row.expanded)
	}
	if button.Clicked() {
		if row.file != nil {
			open(row.checkout, row.path, false)
		} else {
			view.holdChatTitle(button)
			if row.expanded {
				state.folders[row.key()] = true
			} else {
				delete(state.folders, row.key())
			}
			state.project()
		}
	}
}

func (d *desktop) chatChangeStats(ctx *n.Context, stats c.SourceControlLineStats) {
	if stats.Additions == 0 && stats.Deletions == 0 {
		return
	}
	t := d.theme
	n.Row(ctx).AlignItems(n.Center).Gap(8).Shrink(0).Children(func() {
		if stats.Additions > 0 {
			n.Text(ctx, "+"+strconv.Itoa(stats.Additions)).FontSize(t.CaptionFontSize()).FontWeight(400).FontFeatures("tnum").TextColor(t.Tokens.Color("git-added"))
		}
		if stats.Deletions > 0 {
			n.Text(ctx, "−"+strconv.Itoa(stats.Deletions)).FontSize(t.CaptionFontSize()).FontWeight(400).FontFeatures("tnum").TextColor(t.Tokens.Color("git-deleted"))
		}
	})
}
