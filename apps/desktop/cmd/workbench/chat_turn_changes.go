package main

import (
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

type chatTurnChangesState struct {
	request           uint64
	revision          string
	files             []*c.SourceControlChange
	rows              []sourceFileRow
	folders           map[string]bool
	expanded, partial bool
	total             c.SourceControlLineStats
	directoryStats    map[string]c.SourceControlLineStats
	list              n.ListState
	retryAfter        time.Time
}

func (s *chatTurnChangesState) project() {
	s.rows = projectSourceFiles(s.files, true, func(path string) bool { return s.folders[path] })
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
			var files []*c.SourceControlChange
			var total c.SourceControlLineStats
			var directories map[string]c.SourceControlLineStats
			if err == nil && len(summaries) == 1 && summaries[0].TurnID == turn {
				files, total, directories = chatChangeTreeData(summaries[0].Files)
			}
			mygo.RunOnMain(func() {
				if d.chat.views[thread.ID] != view || view.turnChanges[turn] != next || next.request != request {
					return
				}
				if err != nil {
					next.retryAfter = time.Now().Add(5 * time.Second)
					return
				}

				next.files, next.total, next.directoryStats = files, total, directories
				next.partial = len(summaries) == 1 && summaries[0].State != "ready"
				next.project()
				d.window.Invalidate()
			})
		}()
	}
	if len(state.files) == 0 {
		return
	}
	open := func(path string, all bool) {
		src := c.GitDiffSource{Kind: "chat-activity", ThreadID: thread.ID, TurnID: &turn, ActivityID: "turn:" + turn, Path: path}
		if turn == view.projection.changedTurn && view.minimap.window == nil {
			src = sourceLastTurn(thread.ID, path)
		}
		d.sourceOpenDiffWithExpansion(thread.WorktreeID, src, all)
	}
	d.renderChatTurnChanges(ctx.Key("changes:"+turn), state, view, open)
}

// chatChangeHasDiff reports whether the content of a changed file is stored. Only the latest
// turn that changed files keeps it.
func chatChangeHasDiff(file *c.SourceControlChange) bool {
	return file.Status != "missing" && file.Status != c.SourceControlDiffExpired
}

func chatChangeTreeData(diffs []c.SourceControlDiff) ([]*c.SourceControlChange, c.SourceControlLineStats, map[string]c.SourceControlLineStats) {
	files := make([]*c.SourceControlChange, 0, len(diffs))
	var total c.SourceControlLineStats
	directories := map[string]c.SourceControlLineStats{}
	complete := true
	for _, file := range diffs {
		if file.Additions == nil || file.Deletions == nil {
			complete = false
		}
		files = append(files, &c.SourceControlChange{Path: file.Path, Status: file.State, Additions: file.Additions, Deletions: file.Deletions})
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
	return files, total, directories
}

func (d *desktop) renderChatTurnChanges(ctx *n.Context, state *chatTurnChangesState, view *chatView, open func(string, bool)) {
	t, tr := d.theme, d.tr
	const previewRows = 3
	const rowHeight = 32
	const maxTreeHeight = 320

	card := n.Column(ctx).FillWidth().MinWidth(0).Margin(12, 0).Clip().Radius(u.Radius2XL).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("background")).Role(n.RoleRegion).Label(tr.DiffViewerTurn())
	width := card.LayoutBounds().W
	compact := width < 460
	rows := state.rows // Folder toggles may replace the projection during this build.
	hasMore := len(rows) > previewRows
	expanded := state.expanded && hasMore
	card.Children(func() {
		var header n.Element
		n.Row(ctx).FillWidth().MinWidth(0).MinHeight(40).AlignItems(n.Center).Gap(4).Padding(6, 8).Background(t.Tokens.Color("sunken")).Children(func() {
			header = n.Column(ctx.Key("summary")).Grow(1).MinWidth(0).Gap(2)
			header.Children(func() {
				n.Row(ctx).FillWidth().MinWidth(0).AlignItems(n.Center).Gap(6).Children(func() {
					n.Text(ctx, tr.DiffViewerTurnFiles(len(state.files))).SingleLine().MinWidth(0).FontWeight(500).FontFeatures("tnum")
					d.chatChangeStats(ctx, state.total)
				})
				if state.partial {
					n.Text(ctx, tr.DiffViewerPartialTurn()).SingleLine().MinWidth(0).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
				}
			})
			view.reading.Mark(header, false)
			if state.expanded && len(state.directoryStats) > 0 {
				label, icon := tr.DiffViewerCollapseFolders(), "UnfoldLessIcon"
				if len(state.folders) > 0 {
					label, icon = tr.DiffViewerExpandFolders(), "UnfoldMoreIcon"
				}
				if d.sourceIcon(ctx, label, icon, false).Clicked() {
					view.holdChatTitle(header)
					if len(state.folders) > 0 {
						clear(state.folders)
					} else {
						for path := range state.directoryStats {
							state.folders[path] = true
						}
					}
					state.project()
				}
			}
			first := slices.IndexFunc(state.files, chatChangeHasDiff)
			if first < 0 {
				return
			}
			var diff n.Element
			if compact {
				diff = d.sourceIcon(ctx, tr.DiffViewerOpenTurnDiff(), "FolderViewIcon", false)
			} else {
				diff = t.Button(ctx, u.ButtonOptions{Label: tr.DiffViewerOpenTurnDiff(), Variant: u.ButtonOutline, Size: "sm"})
			}
			if diff.Clicked() {
				open(state.files[first].Path, true)
			}
		})
		n.Column(ctx).FillWidth().MinWidth(0).BorderWidth(1, 0, 0, 0).BorderColor(t.Tokens.Color("edge")).Children(func() {
			if expanded {
				n.List(ctx.Key("full-tree"), &state.list, len(rows)).FillWidth().Padding(6).Height(min(maxTreeHeight, 12+float32(len(rows))*rowHeight)).ItemKey(func(i int) any { return rows[i].path }).Rows(func(r n.ListRow) {
					d.chatChangeFileRow(r.Context, state, view, rows[r.Index], compact, open)
				})
			} else {
				// The preview has no scroll owner. Wheel and trackpad input reach the timeline directly.
				n.Column(ctx.Key("preview")).FillWidth().MinHeight(12 + rowHeight).Padding(6).Children(func() {
					for _, row := range rows[:min(previewRows, len(rows))] {
						d.chatChangeFileRow(ctx.Key(row.path), state, view, row, compact, open)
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

func (d *desktop) chatChangeFileRow(rc *n.Context, state *chatTurnChangesState, view *chatView, row sourceFileRow, compact bool, open func(string, bool)) {
	t, tr := d.theme, d.tr
	indent := float32(8 + (row.depth-1)*14)
	if compact {
		indent = float32(4 + min(3, max(0, row.depth-1))*8)
	}
	content := func() {
		color := t.Tokens.Color("foreground")
		if row.file == nil {
			color = t.Tokens.Color("muted-foreground")
			d.sourceRowChevron(rc, row.expanded, 14)
			n.Icon(rc, icons.Get("Folder01Icon", false)).Size(16, 16).Shrink(0).TextColor(color)
		} else {
			if len(state.directoryStats) > 0 {
				n.Box(rc).Size(14, 14).Shrink(0)
			}
			n.Box(rc).Size(16, 16).Shrink(0).Children(func() { fileicons.Draw(rc, row.path, t.Tokens.Dark) })
		}
		name := n.Text(rc, row.label).Grow(1).MinWidth(0).SingleLine().FontWeight(400).TextColor(color)
		t.TooltipIfTruncated(rc, name, name, row.path)
		stats := state.directoryStats[row.path]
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
			open(row.path, false)
		} else {
			view.holdChatTitle(button)
			if row.expanded {
				state.folders[row.path] = true
			} else {
				delete(state.folders, row.path)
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
