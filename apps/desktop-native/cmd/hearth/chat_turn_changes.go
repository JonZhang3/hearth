package main

import (
	"context"
	"strconv"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/fileicons"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type chatTurnChangesState struct {
	revision        string
	files           []*c.SourceControlChange
	rows            []sourceFileRow
	folders         map[string]bool
	closed, partial bool
	total           c.SourceControlLineStats
	directoryStats  map[string]c.SourceControlLineStats
	list            n.ListState
	retryAfter      time.Time
}

func (s *chatTurnChangesState) project() {
	s.rows = projectSourceFiles(s.files, true, func(path string) bool { return s.folders[path] })
}

// Load the durable turn, including evidence outside the current transcript page.
func (d *desktop) chatTurnChanges(ctx *n.Context, view *chatView, turn, revision string) {
	thread := view.snapshot.Thread
	// A host-run Chat reads its turn evidence through the Workspace's Relay.
	if view.snapshot.Execution == c.ChatExecutionHostHistory {
		return
	}
	if view.turnChanges == nil {
		view.turnChanges = map[string]*chatTurnChangesState{}
	}
	state := view.turnChanges[turn]
	if state == nil || state.revision != revision || !state.retryAfter.IsZero() && ctx.Now().After(state.retryAfter) {
		next := &chatTurnChangesState{revision: revision, folders: map[string]bool{}}
		if state != nil {
			next.closed, next.folders = state.closed, state.folders
		}
		state = next
		view.turnChanges[turn] = state
		go func() {
			call, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			var summaries []c.SourceControlTurnSummary
			err := d.client.Request(call, "git.turnChanges", c.SourceControlRequest{WorkspaceID: thread.WorkspaceID, ThreadID: thread.ID, TurnIDs: []string{turn}}, &summaries)
			var files []*c.SourceControlChange
			var total c.SourceControlLineStats
			var directories map[string]c.SourceControlLineStats
			if err == nil && len(summaries) == 1 && summaries[0].TurnID == turn {
				files, total, directories = chatChangeTreeData(summaries[0].Files)
			}
			mygo.RunOnMain(func() {
				if d.chat.views[thread.ID] != view || view.turnChanges[turn] != next {
					return
				}
				if err != nil {
					next.retryAfter = time.Now().Add(5 * time.Second)
					return
				}
				if len(files) == 0 {
					return
				}
				next.files, next.total, next.directoryStats = files, total, directories
				next.partial = summaries[0].State != "ready"
				next.project()
				d.window.Invalidate()
			})
		}()
	}
	if len(state.files) == 0 {
		return
	}
	open := func(path string, all bool) {
		d.sourceOpenDiffWithExpansion(thread.WorkspaceID, c.GitDiffSource{Kind: "chat-activity", ThreadID: thread.ID, TurnID: &turn, ActivityID: "turn:" + turn, Path: path}, all)
	}
	d.renderChatTurnChanges(ctx.Key("changes:"+turn), state, open)
}

func chatChangeTreeData(diffs []c.SourceControlDiff) ([]*c.SourceControlChange, c.SourceControlLineStats, map[string]c.SourceControlLineStats) {
	files := make([]*c.SourceControlChange, 0, len(diffs))
	var total c.SourceControlLineStats
	directories := map[string]c.SourceControlLineStats{}
	for _, file := range diffs {
		files = append(files, &c.SourceControlChange{Path: file.Path, Status: file.State, Additions: file.Additions, Deletions: file.Deletions})
		if file.Additions != nil {
			total.Additions += *file.Additions
		}
		if file.Deletions != nil {
			total.Deletions += *file.Deletions
		}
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

func (d *desktop) renderChatTurnChanges(ctx *n.Context, state *chatTurnChangesState, open func(string, bool)) {
	t, tr := d.theme, d.tr
	n.Column(ctx).FillWidth().Margin(12, 0).Clip().Radius(u.Radius2XL).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("background")).Role(n.RoleRegion).Label(tr.DiffViewerTurn()).Children(func() {
		n.Row(ctx).FillWidth().MinHeight(40).Wrap().AlignItems(n.Center).Justify(n.SpaceBetween).Gap(4).Padding(6, 12).Background(t.Tokens.Color("sunken")).Children(func() {
			toggle := d.theme.ButtonBase(ctx, false).Label(tr.DiffViewerTurn()).Expanded(!state.closed).Grow(1).MinWidth(0).MinHeight(28).Wrap().AlignContent(n.Center).Gap(12).AlignItems(n.Center).Justify(n.Start).FocusRing(true).FocusRingColor(t.Tokens.Color("ring"))
			toggle.Children(func() {
				d.sourceRowChevron(ctx, !state.closed, 14)
				n.Text(ctx, tr.DiffViewerTurnFiles(len(state.files))).FontWeight(500).FontFeatures("tnum")
				d.chatChangeStats(ctx, state.total)
				if state.partial {
					n.Text(ctx, tr.DiffViewerPartialTurn()).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
				}
			})
			if toggle.Clicked() {
				state.closed = !state.closed
			}
			n.Row(ctx).AlignItems(n.Center).Gap(4).Shrink(0).Children(func() {
				if len(state.directoryStats) > 0 {
					label, icon := tr.DiffViewerCollapseFolders(), "UnfoldLessIcon"
					if len(state.folders) > 0 {
						label, icon = tr.DiffViewerExpandFolders(), "UnfoldMoreIcon"
					}
					if d.sourceIcon(ctx, label, icon, false).Clicked() {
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
				if t.Button(ctx, u.ButtonOptions{Label: tr.DiffViewerOpenTurnDiff(), Variant: u.ButtonOutline, Size: "sm"}).Clicked() {
					open(state.files[0].Path, true)
				}
			})
		})
		if state.closed {
			return
		}
		n.Column(ctx).FillWidth().BorderWidth(1, 0, 0, 0).BorderColor(t.Tokens.Color("edge")).Children(func() {
			n.List(ctx, &state.list, len(state.rows)).FillWidth().Padding(6).Height(min(320, 12+float32(len(state.rows))*32)).ItemKey(func(i int) any { return state.rows[i].path }).Rows(func(r n.ListRow) {
				row, rc := state.rows[r.Index], r.Context
				button := t.Button(rc, u.ButtonOptions{Label: row.path, Variant: u.ButtonGhost, Children: func() {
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
					n.Text(rc, row.label).Grow(1).MinWidth(0).SingleLine().FontWeight(400).TextColor(color)
					stats := state.directoryStats[row.path]
					if file := row.file; file != nil {
						if file.Status == "missing" {
							n.Text(rc, tr.DiffViewerUnavailable()).SingleLine().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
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
				}}).FillWidth().Height(32).Radius(u.RadiusMD).Gap(8).Padding(4, 8).PaddingStart(float32(8 + (row.depth-1)*14)).Justify(n.Start)
				if row.file == nil {
					button.Expanded(row.expanded)
				}
				if button.Clicked() {
					if row.file != nil {
						open(row.path, false)
					} else {
						if row.expanded {
							state.folders[row.path] = true
						} else {
							delete(state.folders, row.path)
						}
						state.project()
					}
				}
			})
		})
	})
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
