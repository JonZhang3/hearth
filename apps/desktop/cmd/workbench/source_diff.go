package main

import (
	"cmp"
	"context"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/editorappearance"
	"github.com/JonZhang3/hearth/apps/desktop/internal/fileicons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	native "github.com/egoist/mygo/i18n"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

const (
	firstSourceDiffFiles     = 8
	firstSourceDiffFilesWait = 3 * time.Second
)

type sourceDiffView struct {
	prefs     app.DiffTabPreference
	persist   *time.Timer
	restoring bool

	tab                                          *c.GitDiffTab
	shown                                        *c.GitDiffTab // The Tab as it was when its entries were loaded.
	files                                        map[string]*sourceDiffFile
	list                                         n.ListState
	focusRequest, focused, pendingFocus          string
	failure                                      i18n.UserMessage
	findFile, returnFindFocus                    string
	findInputFocus                               bool
	settlingFocus                                string
	focusHeight                                  float32
	settlingInset                                float64 // How much of the settling file is above the view.
	turnRevision                                 string
	loading, refreshPending, copying             bool
	entries                                      []c.SourceControlDiffEntry
	expandAll, wrap, inline, full, words, ignore bool
	menu                                         u.ContextMenuState
	scopes                                       sourceDiffScopes
	jumpPopup                                    u.MorphPopoverState
	jumpCommand                                  u.CommandState
	query                                        string
	jumpOpen                                     bool
}

type sourceDiffFile struct {
	state                             editor.DiffState
	result                            *c.SourceControlDiff
	open, loading, stale, initialized bool
	failure                           i18n.UserMessage
	disclosure                        u.DisclosureState
	find                              sourceDiffFindState
	findInput                         string
	findSteps                         int
	reveal                            *editor.DiffLineRange
	revealPrepared                    bool
	rawStats                          *c.SourceControlLineStats
	hunkIndex                         int
	copiedUntil                       time.Time
	media                             diffMedia
	changedBytes                      int
}

func sourceDiffKey(src c.GitDiffSource) string {
	key := src.Kind + "\x00" + src.Area + "\x00" + src.Path
	if src.Checkout != "" {
		key += "\x00" + src.Checkout // Another repository may have a file of that name.
	}
	return key
}

// sourceDiffFileKey names a file in a Diff. A path is there once, whatever its area.
func sourceDiffFileKey(src c.GitDiffSource) string {
	if src.Kind == "status" {
		src.Area = ""
	}
	return sourceDiffKey(src)
}

// restoredSourceDiffKey turns a key saved by an earlier version, which had the area, into today's.
func restoredSourceDiffKey(key string) string {
	parts := strings.SplitN(key, "\x00", 3)
	if len(parts) == 3 && parts[0] == "status" {
		return sourceDiffFileKey(c.GitDiffSource{Kind: parts[0], Path: parts[2]})
	}
	return key
}

func sourceDiffPreference[T any](values map[string]T, key string, src c.GitDiffSource) (T, bool) {
	if value, ok := values[key]; ok {
		return value, true
	}
	if src.Area == c.GitDiffAreaCombined {
		for _, area := range []string{"staged", "unstaged", "untracked"} {
			src.Area = area
			if value, ok := values[sourceDiffKey(src)]; ok {
				return value, true
			}
		}
	}
	value, ok := values[sourceDiffKey(src)]
	return value, ok
}

func sourceUncommittedDiffEntries(status c.SourceControlStatus) []c.SourceControlDiffEntry {
	entries := make([]c.SourceControlDiffEntry, 0, len(status.Entries))
	indices := make(map[string]int, len(status.Entries))
	for _, change := range status.Entries {
		if change.Area == "committed" {
			continue
		}
		src := sourceDiffEntry(change)
		if index, exists := indices[src.Path]; exists {
			entry := &entries[index]
			if src.Area == "staged" {
				entry.PreviousPath = src.PreviousPath
			}
			entry.Area = c.GitDiffAreaCombined
			entry.Additions, entry.Deletions = nil, nil
			if stats, ok := status.WorktreeFileLineStats[src.Path]; ok {
				entry.Additions, entry.Deletions = &stats.Additions, &stats.Deletions
			}
			continue
		}
		indices[src.Path] = len(entries)
		entries = append(entries, c.SourceControlDiffEntry{GitDiffSource: src, Additions: change.Additions, Deletions: change.Deletions})
	}
	return entries
}

// sourceDiffTitle resolves generated collection titles in the current UI language.
// The changes of a repository that is not the view's own have its name behind them.
func (d *desktop) sourceDiffTitle(tab *c.GitDiffTab) string {
	title := d.sourceDiffScopeTitle(tab)
	if tab.In() != tab.WorktreeID {
		if name := d.checkoutName(tab.Checkout); name != "" {
			title += " · " + name
		}
	}
	return title
}

func (d *desktop) sourceDiffScopeTitle(tab *c.GitDiffTab) string {
	if tab.Collection != nil {
		switch *tab.Collection {
		case "uncommitted":
			return d.tr.DiffViewerUncommitted()
		case "unstaged":
			return d.tr.SourceControlAreaUnstaged()
		case "staged":
			return d.tr.SourceControlAreaStaged()
		case "committed":
			return d.tr.SourceControlAreaCommitted()
		case "commit":
			commit := tab.Source.Commit
			return d.tr.SourceControlDiffToolbarCommitSource(commit[:min(len(commit), 8)])
		case "turn":
			if tab.Source.TurnID == nil {
				return d.tr.DiffViewerLastTurnChanges()
			}
			return d.tr.DiffViewerTurn()
		}
	}
	return tab.Title
}

func (d *desktop) sourceDiffFor(tab *c.GitDiffTab) *sourceDiffView {
	if d.sourceControl.diffs == nil {
		d.sourceControl.diffs = map[string]*sourceDiffView{}
	}
	v := d.sourceControl.diffs[tab.ID]
	if v != nil && !sameSourceDiffScope(v.tab, tab) {
		d.rescopeSourceDiff(v, tab)
	}
	if v == nil {
		v = &sourceDiffView{tab: tab, files: map[string]*sourceDiffFile{}, words: true, wrap: true}
		v.focused = sourceDiffFileKey(tab.Source)
		v.prefs.FollowDefaultLayout = true
		v.expandAll = tab.ExpandAll != nil && *tab.ExpandAll
		if d.preferences != nil {
			if prefs, ok := d.preferences.Current.SourceDiffTabs[tab.ID]; ok {
				v.prefs = prefs
				v.inline, v.wrap, v.full, v.words, v.ignore, v.expandAll = prefs.Inline, prefs.Wrap, prefs.Full, prefs.Words, prefs.Ignore, prefs.Expand
				v.focused = restoredSourceDiffKey(prefs.Focus)
				v.findFile = restoredSourceDiffKey(prefs.FindOwner)
				v.prefs.Anchor = restoredSourceDiffKey(prefs.Anchor)
				v.focusRequest = prefs.FocusRequest
				v.restoring = true
			}
		}
		if !v.restoring {
			v.pendingFocus = v.focused
		}
		d.sourceControl.diffs[tab.ID] = v
		d.reloadSourceDiff(v)
	}
	retargeted := v.tab != nil && v.tab.Source.Kind == "committed" && v.tab.Source.Target != tab.Source.Target
	v.tab = tab
	if retargeted {
		d.reloadSourceDiff(v)
	}
	request := ""
	if tab.FocusRequest != nil {
		request = *tab.FocusRequest
	}
	if v.focusRequest != request {
		v.focusRequest = request
		if tab.ExpandAll != nil && *tab.ExpandAll {
			v.expandAll = true
			for _, file := range v.files {
				file.open = true
			}
		}
		d.sourceDiffFocus(v, sourceDiffFileKey(tab.Source))
		d.saveSourceDiff(v)
	}
	return v
}

func (d *desktop) sourceDiffFocus(v *sourceDiffView, key string) {
	v.restoring = false
	v.focused = key
	v.pendingFocus = key
	v.applyPendingFocus()
}

func (v *sourceDiffView) applyPendingFocus() {
	if v.pendingFocus == "" {
		return
	}
	for i, entry := range v.entries {
		if key := sourceDiffFileKey(entry.GitDiffSource); key == v.pendingFocus {
			v.files[key].open = true
			v.list.ScrollTo(i, n.Start)
			v.settlingFocus, v.focusHeight, v.settlingInset = key, 0, 0
			v.pendingFocus = ""
			return
		}
	}
}

func (d *desktop) reloadSourceDiff(v *sourceDiffView) {
	if v.loading {
		v.refreshPending = true
		return
	}
	v.loading = true
	tab := v.tab
	rescoped := v.shown != nil && !sameSourceDiffScope(v.shown, tab)
	initial := c.SourceControlDiffEntry{GitDiffSource: tab.Source}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
		defer cancel()
		entries := []c.SourceControlDiffEntry{initial}
		var err error
		if tab.Collection != nil {
			entries, err = d.sourceDiffEntries(ctx, tab)
		}
		var first []sourceDiffLoad
		if rescoped && err == nil {
			first = d.requestFirstSourceDiffFiles(ctx, tab.In(), entries)
		}
		mygo.RunOnMain(func() {
			v.loading = false
			if d.sourceControl.diffs[tab.ID] != v {
				return
			}
			if !sameSourceDiffScope(v.tab, tab) {
				// Another scope was chosen meanwhile. Its own load follows below.
			} else if err != nil {
				v.failure = d.tr.ExplainError(err, "sourceControl.diff.loadFailed.description")
				if rescoped {
					v.entries = nil
				}
			} else {
				v.failure = i18n.UserMessage{}
				v.shown = tab
				if rescoped {
					v.showSourceDiffScope()
					d.saveSourceDiff(v)
				}
				focusPath := ""
				reopen := false
				for _, prior := range v.entries {
					if sourceDiffFileKey(prior.GitDiffSource) == v.focused {
						focusPath = prior.Path
						if file := v.files[v.focused]; file != nil {
							reopen = file.open
						}
						break
					}
				}
				v.entries = entries
				live := map[string]bool{}
				for _, src := range entries {
					key := sourceDiffFileKey(src.GitDiffSource)
					live[key] = true
					f := v.files[key]
					if f == nil {
						open := v.expandAll || key == v.focused
						findInput := v.prefs.Find[key]
						if v.restoring {
							if prior, ok := sourceDiffPreference(v.prefs.Open, key, src.GitDiffSource); ok {
								open = prior
							}
							findInput, _ = sourceDiffPreference(v.prefs.Find, key, src.GitDiffSource)
						}
						v.files[key] = &sourceDiffFile{open: open, hunkIndex: -1, findInput: findInput}
					} else {
						f.stale = true
					}
				}
				for i, load := range first {
					src := entries[i].GitDiffSource
					if f := v.files[sourceDiffFileKey(src)]; load.err == nil && !f.loading {
						f.stale = false
						d.showSourceDiffFile(v, src, f, load)
					}
				}
				if !live[v.focused] && focusPath != "" {
					for _, next := range entries {
						if next.Path == focusPath {
							v.focused = sourceDiffFileKey(next.GitDiffSource)
							if reopen {
								v.files[v.focused].open = true
							}
							break
						}
					}
				}
				if v.oneAtATime() {
					v.keepOneOpen()
				}
				if v.restoring {
					for i, src := range entries {
						if sourceDiffFileKey(src.GitDiffSource) == v.prefs.Anchor {
							v.list.RestoreScrollAnchor(i, v.prefs.Inset)
							// The place inside a file exists only once its content is there.
							if v.files[v.prefs.Anchor].open {
								v.settlingFocus, v.focusHeight, v.settlingInset = v.prefs.Anchor, 0, v.prefs.Inset
							}
							break
						}
					}
					v.restoring = false
				}
				v.applyPendingFocus()
				for key := range v.files {
					if !live[key] {
						v.files[key].media.close()
						delete(v.files, key)
					}
				}
				if !live[v.findFile] {
					v.findFile = ""
				}
			}
			if v.refreshPending {
				v.refreshPending = false
				d.reloadSourceDiff(v)
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) refreshSourceTurnDiffs(event *c.ChatUpdatedEvent) {
	for _, v := range d.sourceControl.diffs {
		src := v.tab.Source
		if src.Kind != "chat-activity" || src.ThreadID != event.ThreadID || v.tab.WorktreeID != event.WorktreeID {
			continue
		}
		// Without a turn the Diff follows the latest one, so any turn's changes count.
		revision := v.turnRevision
		for _, activity := range event.Activities {
			if activity.IsTurnDiff() && (src.TurnID == nil || activity.LogicalTurnID == *src.TurnID) {
				revision = activity.ID + "\x00" + activity.UpdatedAt
			}
		}
		if revision != v.turnRevision {
			v.turnRevision = revision
			d.reloadSourceDiff(v)
		}
	}
}

// sourceDiffLoad is the answer to a request for the content of a file in a Diff.
type sourceDiffLoad struct {
	result c.SourceControlDiff
	size   diffChangeSize
	err    error
}

func (d *desktop) requestSourceDiffFile(ctx context.Context, worktree string, src c.GitDiffSource) sourceDiffLoad {
	var load sourceDiffLoad
	load.err = d.client.Request(ctx, "git.diff", c.SourceControlRequest{WorktreeID: worktree, Source: src}, &load.result)
	if load.err == nil {
		load.size = limitSourceDiff(&load.result)
	}
	return load
}

// requestFirstSourceDiffFiles reads the files at the top of a Diff at once, so that other
// changes can take the place of the shown ones without an empty view. What takes longer than
// firstSourceDiffFilesWait is left to the rows.
func (d *desktop) requestFirstSourceDiffFiles(ctx context.Context, worktree string, entries []c.SourceControlDiffEntry) []sourceDiffLoad {
	ctx, cancel := context.WithTimeout(ctx, firstSourceDiffFilesWait)
	defer cancel()
	loads := make([]sourceDiffLoad, min(len(entries), firstSourceDiffFiles))
	var done sync.WaitGroup
	for i := range loads {
		done.Go(func() { loads[i] = d.requestSourceDiffFile(ctx, worktree, entries[i].GitDiffSource) })
	}
	done.Wait()
	return loads
}

func (d *desktop) loadSourceDiffFile(v *sourceDiffView, src c.GitDiffSource, f *sourceDiffFile) {
	if f.loading {
		return
	}
	f.loading, f.stale = true, false
	worktree := v.tab.In()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
		defer cancel()
		load := d.requestSourceDiffFile(ctx, worktree, src)
		mygo.RunOnMain(func() {
			f.loading = false
			d.showSourceDiffFile(v, src, f, load)
			d.window.Invalidate()
		})
	}()
}

// showSourceDiffFile puts the loaded content of a file into its row.
func (d *desktop) showSourceDiffFile(v *sourceDiffView, src c.GitDiffSource, f *sourceDiffFile, load sourceDiffLoad) {
	result := load.result
	if load.err != nil {
		f.failure = d.tr.ExplainError(load.err, "sourceControl.diff.loadFailed.description")
		if src.Kind == "committed" {
			f.rawStats = nil
		}
		return
	}
	f.failure = i18n.UserMessage{}
	f.rawStats = nil
	f.hunkIndex = -1
	if f.result != nil && f.result.State == "patch" && result.State == "text" || result.State == "too-large" {
		f.state = editor.DiffState{}
	}
	f.changedBytes = load.size.bytes
	f.result = &result
	f.media.update(&result)
	if result.Additions != nil && result.Deletions != nil {
		f.rawStats = &c.SourceControlLineStats{Additions: *result.Additions, Deletions: *result.Deletions}
	}
	if result.State == "patch" {
		patches, err := editor.ParsePatch(result.Patch)
		if err != nil || len(patches) != 1 {
			f.failure = i18n.UserMessage{Text: d.tr.DiffViewerInvalid()}
		} else {
			f.state.SetPatch(patches[0])
			add, del := f.state.Stats()
			f.rawStats = &c.SourceControlLineStats{Additions: add, Deletions: del}
		}
	}
	if result.State == "text" {
		if f.state.Old == nil || f.state.New == nil {
			f.state.Old = editor.NewBuffer(result.Original)
			f.state.New = editor.NewBuffer(result.Modified)
		} else {
			if f.state.Old.String() != result.Original {
				f.state.Old.Set(result.Original)
			}
			if f.state.New.String() != result.Modified {
				f.state.New.Set(result.Modified)
			}
		}
		if f.rawStats == nil && src.Kind != "committed" {
			raw := editor.DiffState{Old: f.state.Old, New: f.state.New}
			add, del := raw.Stats()
			f.rawStats = &c.SourceControlLineStats{Additions: add, Deletions: del}
		}
	}
	if f.state.Old != nil && f.state.New != nil {
		lang := editorappearance.FileLanguage(src.Path)
		f.state.Old.SetLanguage(lang)
		f.state.New.SetLanguage(lang)
		if !f.initialized {
			f.initialized = true
			key := sourceDiffFileKey(src)
			selected, ok := v.prefs.Selections[key]
			if !ok && src.Area != c.GitDiffAreaCombined {
				selected, ok = v.prefs.Selections[sourceDiffKey(src)]
			}
			if ok {
				side := editor.DiffNew
				if selected.Old {
					side = editor.DiffOld
				}
				f.state.SetSelectedLines(editor.DiffLineRange{Side: side, Start: selected.Start, End: selected.End}, true)
			}
		}
	}
}

func (d *desktop) copySourcePatch(v *sourceDiffView) {
	if v.copying {
		return
	}
	v.copying = true
	tab := v.tab
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
		defer cancel()
		var result c.SourceControlPatch
		in := c.SourceControlRequest{WorktreeID: tab.In(), Source: tab.Source}
		if tab.Collection != nil {
			in.Collection = *tab.Collection
		}
		err := d.client.Request(ctx, "git.exportPatch", in, &result)
		mygo.RunOnMain(func() {
			v.copying = false
			tr := d.tr
			var failure string
			if err != nil {
				d.toastError(tr.ErrorTitlesExportPatch(), err, "diffViewer.export.failed")
			} else if result.State == "ready" {
				mygo.Clipboard.WriteText(sourceApplyCommand(result.Patch))
				if d.toasts != nil {
					d.toasts.Show(u.ToastSuccess, tr.DiffViewerCopiedCommand(), u.ToastOptions{})
				}
			} else {
				failure = map[string]string{"conflict": tr.DiffViewerExportConflict(), "empty": tr.DiffViewerExportEmpty(), "historical": tr.DiffViewerExportHistorical(), "tooLarge": tr.DiffViewerExportTooLarge()}[result.Reason]
				if failure == "" {
					failure = tr.DiffViewerExportFailed()
				}
			}
			if failure != "" && d.toasts != nil {
				d.toasts.Show(u.ToastError, tr.ErrorTitlesExportPatch(), u.ToastOptions{Description: failure})
			}
			d.window.Invalidate()
		})
	}()
}

func sourceApplyCommand(patch string) string {
	delimiter := "HEARTH_PATCH"
	lines := strings.Split(patch, "\n")
	for slices.Contains(lines, delimiter) {
		delimiter += "_"
	}
	if !strings.HasSuffix(patch, "\n") {
		patch += "\n"
	}
	return "git apply <<'" + delimiter + "'\n" + patch + delimiter
}

func sourceDiffStats(entry c.SourceControlDiffEntry, file *sourceDiffFile) *c.SourceControlLineStats {
	if entry.Additions != nil && entry.Deletions != nil {
		return &c.SourceControlLineStats{Additions: *entry.Additions, Deletions: *entry.Deletions}
	}
	return file.rawStats
}

func (d *desktop) sourceDiffStatsText(ctx *n.Context, stats c.SourceControlLineStats) {
	tr, t := d.tr, d.theme
	format := func(value int) string { return native.FormatNumber(tr.Locale, value, native.NumberOptions{}) }
	n.Text(ctx, "+"+format(stats.Additions)).FontFeatures("tnum").Shrink(0).TextColor(t.Tokens.Color("git-added"))
	n.Text(ctx, "−"+format(stats.Deletions)).FontFeatures("tnum").Shrink(0).TextColor(t.Tokens.Color("git-deleted"))
}

func (d *desktop) sourceDiffSourceLabel(source c.GitDiffSource) string {
	tr := d.tr
	if source.Kind == "committed" && source.Target != "" {
		target := strings.TrimPrefix(strings.TrimPrefix(source.Target, "refs/heads/"), "refs/remotes/")
		return tr.SourceControlComparisonAgainst(target)
	}
	if source.Kind == "chat-activity" {
		return tr.ChatResponseChangedFiles()
	}
	switch source.Area {
	case "staged":
		return tr.SourceControlAreaStaged()
	case "unstaged":
		return tr.SourceControlAreaUnstaged()
	case "conflict":
		return tr.SourceControlAreaConflict()
	case "untracked":
		return tr.SourceControlAreaUntracked()
	}
	return ""
}

func (d *desktop) sourceDiffLoading(ctx *n.Context) {
	n.Column(ctx).FillWidth().Padding(12).Role(n.RoleStatus).Label(d.tr.DiffViewerLoading()).Children(func() {
		d.theme.Skeleton(ctx).FillWidth().Height(96)
	})
}

func (d *desktop) sourceDiffInline(v *sourceDiffView) bool {
	if v.prefs.FollowDefaultLayout && d.preferences != nil {
		return d.preferences.Current.DefaultDiffLayout == "inline"
	}
	return v.inline
}

func (d *desktop) sourceDiffToolbar(ctx *n.Context, v *sourceDiffView) {
	t, tr := d.theme, d.tr
	allOpen, completeStats := len(v.entries) > 0, len(v.entries) > 0
	refreshing := v.loading
	var total c.SourceControlLineStats
	for _, entry := range v.entries {
		file := v.files[sourceDiffFileKey(entry.GitDiffSource)]
		allOpen = allOpen && file != nil && file.open
		refreshing = refreshing || file != nil && file.loading
		if stats := sourceDiffStats(entry, file); stats != nil {
			total.Additions += stats.Additions
			total.Deletions += stats.Deletions
		} else {
			completeStats = false
		}
	}
	inline := d.sourceDiffInline(v)
	n.Row(ctx).Padding(6, 12).MinHeight(44).Shrink(0).Gap(4).AlignItems(n.Center).FillWidth().Children(func() {
		n.Row(ctx).Grow(1).MinWidth(0).Gap(6).AlignItems(n.Center).Children(func() {
			d.sourceDiffScopeMenu(ctx, v)
			n.Text(ctx, native.FormatNumber(tr.Locale, len(v.entries), native.NumberOptions{})).Shrink(0).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
			if completeStats {
				d.sourceDiffStatsText(ctx, total)
			} else if len(v.entries) > 0 {
				t.Tooltip(ctx, n.Text(ctx, "—").Shrink(0).TextColor(t.Tokens.Color("muted-foreground")), tr.DiffViewerStatsUnavailable())
			}
		})
		button := d.sourceIcon(ctx, tr.DiffViewerMore(), "MoreHorizontalIcon", false)
		copyLabel := tr.DiffViewerCopyCommand()
		if v.copying {
			copyLabel = tr.DiffViewerCopyingCommand()
		}
		action := t.ContextMenu(ctx, &v.menu, button, []u.ContextMenuAction{
			{ID: "full", Label: tr.DiffViewerFullFile(), Checked: &v.full},
			{ID: "words", Label: tr.DiffViewerWordDiff(), Checked: &v.words},
			{ID: "ignore", Label: tr.DiffViewerIgnoreWhitespace(), Checked: &v.ignore},
			{ID: "copy", Label: copyLabel, Disabled: v.copying || len(v.entries) == 0},
		})
		switch action {
		case "full":
			v.full = !v.full
		case "words":
			v.words = !v.words
		case "ignore":
			v.ignore = !v.ignore
		case "copy":
			d.copySourcePatch(v)
		}
		if action != "" && action != "copy" {
			d.saveSourceDiff(v)
		}
		d.sourceDiffJump(ctx, v)
		refreshLabel := tr.DiffViewerRefresh()
		refresh := t.Button(ctx, u.ButtonOptions{Label: refreshLabel, Variant: u.ButtonGhost, Size: "icon-sm", Children: func() {
			t.RefreshIcon(ctx, refreshing)
		}}).Busy(refreshing).FocusRingOffset(-2)
		if t.Tooltip(ctx, refresh, refreshLabel).Clicked() {
			d.reloadSourceDiff(v)
			ctx.AnimationFrame()
		}
		wrapLabel := tr.DiffViewerWrapOn()
		if v.wrap {
			wrapLabel = tr.DiffViewerWrapOff()
		}
		wrap := t.Button(ctx, u.ButtonOptions{Label: wrapLabel, Variant: u.ButtonToggle, Size: "icon-sm", Selected: v.wrap, Children: func() { n.Icon(ctx, icons.Get("TextWrapIcon", false)).Size(16, 16) }})
		if t.Tooltip(ctx, wrap, wrapLabel).Clicked() {
			v.wrap = !v.wrap
			d.saveSourceDiff(v)
		}
		expandIcon, expandLabel := "UnfoldMoreIcon", tr.DiffViewerExpandAll()
		if allOpen {
			expandIcon, expandLabel = "UnfoldLessIcon", tr.DiffViewerCollapseAll()
		}
		if d.sourceIcon(ctx, expandLabel, expandIcon, len(v.entries) == 0 || !allOpen && v.oneAtATime()).Clicked() {
			v.expandAll = !allOpen
			for _, f := range v.files {
				f.open = v.expandAll
			}
			d.saveSourceDiff(v)
		}
		layoutLabel, layoutIcon := tr.DiffViewerInline(), "LayoutTwoColumnIcon"
		if inline {
			layoutLabel, layoutIcon = tr.DiffViewerSplit(), "LayoutTwoRowIcon"
		}
		if d.sourceIcon(ctx, layoutLabel, layoutIcon, false).AccessSelected(!inline).Clicked() {
			v.prefs.FollowDefaultLayout = false
			v.inline = !inline
			d.saveSourceDiff(v)
		}
	})
}

func (d *desktop) sourceDiffJump(ctx *n.Context, v *sourceDiffView) {
	t, tr := d.theme, d.tr
	label := tr.DiffViewerJump()
	trigger := d.sourceIcon(ctx, label, "Search01Icon", len(v.entries) == 0).HasPopup(n.PopupDialog).Expanded(v.jumpOpen)
	if trigger.Clicked() {
		v.jumpOpen = !v.jumpOpen
		v.query = ""
		v.jumpCommand = u.CommandState{}
	}
	width, _ := ctx.Size()
	t.MorphPopover(ctx, &v.jumpPopup, trigger, &v.jumpOpen, min(480, width-32), label, func() {
		items := make([]u.CommandItem, 0, len(v.entries))
		for _, entry := range v.entries {
			file := entry.Path
			if entry.Checkout != "" {
				file = d.checkoutName(entry.Checkout) + "/" + file
			}
			folder, name := path.Split(file)
			folder = strings.TrimSuffix(folder, "/")
			area := d.sourceDiffSourceLabel(entry.GitDiffSource)
			items = append(items, u.CommandItem{ID: sourceDiffFileKey(entry.GitDiffSource), Label: strings.TrimSpace(file + " " + area), Value: file, Keywords: []string{area}, Content: func() {
				n.Box(ctx).Size(16, 16).Shrink(0).Children(func() { fileicons.Draw(ctx, entry.Path, t.Tokens.Dark) })
				n.Text(ctx, name).SingleLine().MinWidth(0)
				n.Text(ctx, folder).SingleLine().Grow(1).MinWidth(0).TextColor(t.Tokens.Color("muted-foreground"))
				if area != "" {
					n.Text(ctx, area).SingleLine().Shrink(0).TextColor(t.Tokens.Color("muted-foreground"))
				}
			}})
		}
		if key := t.Command(ctx, &v.jumpCommand, &v.query, items, u.CommandOptions{Label: label, Placeholder: label, Empty: tr.DiffViewerNoFiles(), MaxHeight: 320, Loop: true, Transparent: true}); key != "" && v.jumpOpen {
			d.sourceDiffFocus(v, key)
			v.jumpOpen = false
			d.saveSourceDiff(v)
		}
	})
}

func (d *desktop) sourceDiff(ctx *n.Context, tab *c.GitDiffTab) {
	v := d.sourceDiffFor(tab)
	t, tr := d.theme, d.tr
	surface := n.Column(ctx).Fill().MinWidth(0)
	surface.Children(func() {
		d.sourceDiffToolbar(ctx, v)
		n.Box(ctx).FillWidth().Height(1).Shrink(0).Background(t.Tokens.Color("edge"))
		if v.failure.Text != "" {
			n.Row(ctx).FillWidth().Padding(8).Gap(8).AlignItems(n.Center).Children(func() {
				n.Box(ctx).Grow(1).MinWidth(0).Children(func() { d.failureNotice(ctx, "", v.failure) })
				if t.Button(ctx, u.ButtonOptions{Label: tr.DiffViewerRetry(), Variant: u.ButtonGhost, Size: "sm", Disabled: v.loading}).Clicked() {
					d.reloadSourceDiff(v)
				}
			})
		}
		if v.entries == nil {
			if v.loading {
				d.sourceDiffLoading(ctx)
			}
			return
		}
		if len(v.entries) == 0 {
			n.Text(ctx, tr.DiffViewerEmpty()).Padding(8)
			return
		}
		if v.oneAtATime() {
			n.Text(ctx, tr.DiffViewerOneAtATime()).FillWidth().Padding(6, 18).FontSize(t.CaptionFontSize()).
				TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
			if v.keepOneOpen() {
				// Closing a file above moves the one just opened.
				if file := v.files[v.focused]; file != nil && file.open {
					v.pendingFocus = v.focused
					v.applyPendingFocus()
				}
				d.saveSourceDiff(v)
			}
		}
		if row, inset, ready := v.list.ScrollAnchor(); ready && row < len(v.entries) && v.settlingFocus == "" {
			key := sourceDiffFileKey(v.entries[row].GitDiffSource)
			if key != v.prefs.Anchor || inset != v.prefs.Inset {
				v.prefs.Anchor, v.prefs.Inset = key, inset
				d.saveSourceDiff(v)
			}
		}
		theme := d.fileEditorTheme()
		list := n.List(ctx, &v.list, len(v.entries)).Grow(1).MinHeight(0).ItemKey(func(i int) any { return sourceDiffFileKey(v.entries[i].GitDiffSource) })
		list.ObserveInput(func(event n.InputEvent) {
			if event.Kind == n.InputScroll {
				v.settlingFocus = ""
			}
		})
		list.Rows(func(item n.ListRow) {
			ctx, i := item.Context, item.Index
			entry := v.entries[i]
			src := entry.GitDiffSource
			key := sourceDiffFileKey(src)
			f := v.files[key]
			fileRow := item.Element().FillWidth().MinWidth(0)
			// An estimated jump mounts the row. Re-anchor after its real
			// height is known, unless the user starts scrolling or folds it first.
			if v.settlingFocus == key && !f.open {
				v.settlingFocus = ""
			}
			if v.settlingFocus == key && (f.result != nil || f.failure.Text != "") {
				height := fileRow.Bounds().H
				if height > 42 && height == v.focusHeight {
					v.list.RestoreScrollAnchor(i, v.settlingInset)
					v.settlingFocus = ""
				} else {
					v.focusHeight = height
				}
				ctx.AnimationFrame()
			}
			if fileRow.FocusWithin() {
				v.focused = key
			}
			if !v.jumpOpen && fileRow.Shortcut(sourceDiffFindModifier(), n.KeyF) {
				d.openSourceDiffFind(v, key)
				ctx.AnimationFrame()
			}
			row := n.Row(ctx).Height(40).Shrink(0).PaddingEnd(6).AlignItems(n.Center).Gap(2).
				Background(t.Tokens.Color("muted")).BorderWidth(0, 0, 1, 0).BorderColor(t.Tokens.Color("edge")).
				FillWidth().MinWidth(0).Sticky().Top(0)
			hoverFill := t.Tokens.Color("state-hover")
			row.Draw(func(p *n.Painter, bounds n.Rect) {
				if row.Hovered() {
					p.Fill(bounds, hoverFill, 0)
				}
			})
			row.Children(func() {
				label := src.Path
				if src.PreviousPath != nil && *src.PreviousPath != "" {
					label = *src.PreviousPath + " → " + label
				}
				if src.Checkout != "" {
					label = d.checkoutName(src.Checkout) + "/" + label
				}
				stats := sourceDiffStats(entry, f)
				// File actions are siblings so their clicks stay outside the disclosure hit area.
				header := t.ButtonBase(ctx, false).Label(label).Expanded(f.open).
					Grow(1).Shrink(1).MinWidth(0).FillHeight().Justify(n.Start).AlignItems(n.Center).
					PaddingStart(18).Gap(2).
					FocusRing(true).FocusRingOffset(-2).FocusRingColor(t.Tokens.Color("ring"))
				if stats != nil {
					header.Description(tr.DiffViewerLineStatistics(d.formatCount(stats.Additions), d.formatCount(stats.Deletions)))
				}
				header.Children(func() {
					icon := "ArrowRight01Icon"
					if f.open {
						icon = "ArrowDown01Icon"
					}
					n.Row(ctx).Grow(1).MinWidth(0).AlignItems(n.Center).Gap(4).Children(func() {
						n.Icon(ctx, icons.Get(icon, false)).Size(14, 14)
						n.Box(ctx).Size(15, 15).Children(func() { fileicons.Draw(ctx, src.Path, t.Tokens.Dark) })
						n.Text(ctx, label).SingleLine().Grow(1).MinWidth(0).FontSize(t.UIFontSize - 1.2).FontWeight(500)
					})
					if stats != nil {
						d.sourceDiffStatsText(ctx, *stats)
					}
				})
				if v.returnFindFocus == key {
					header.Focus()
					v.returnFindFocus = ""
				}
				if header.Clicked() {
					f.open = !f.open
					v.focused = key
					if !f.open && v.findFile == key {
						v.findFile = ""
					}
					d.saveSourceDiff(v)
				}
				var hunks []editor.DiffHunk
				if f.failure.Text == "" && f.result != nil && (f.result.State == "text" || f.result.State == "patch") {
					f.state.IgnoreHorizontalSpace = v.ignore && f.result.State != "patch"
					hunks = f.state.Hunks()
				}
				// Revealing a hunk opens its file. Only navigate within an expanded diff.
				disableNavigation := !f.open || len(hunks) == 0 || f.media.picture && sourceDiffPicture(f.result)
				if d.sourceIcon(ctx, tr.SourceControlDiffToolbarPreviousChange(), "ArrowUp01Icon", disableNavigation).Clicked() {
					v.moveDiffHunk(key, f, hunks, -1)
				}
				if d.sourceIcon(ctx, tr.SourceControlDiffToolbarNextChange(), "ArrowDown01Icon", disableNavigation).Clicked() {
					v.moveDiffHunk(key, f, hunks, 1)
				}
				if f.result != nil && f.result.State == "text" && sourceDiffPicture(f.result) {
					label, icon := tr.SourceControlDiffShowImage(), "Image01Icon"
					if f.media.picture {
						label, icon = tr.SourceControlDiffShowSource(), "SourceCodeIcon"
					}
					if d.sourceIcon(ctx, label, icon, !f.open).Clicked() {
						f.media.picture = !f.media.picture
						// Find searches the source, which the image replaces.
						if f.media.picture && v.findFile == key {
							v.findFile, f.reveal = "", nil
							d.saveSourceDiff(v)
						}
					}
				}
				copyIcon := "Copy01Icon"
				if ctx.Now().Before(f.copiedUntil) {
					copyIcon = "Tick02Icon"
				}
				if d.sourceIcon(ctx, tr.DiffViewerCopyPath(), copyIcon, false).Clicked() {
					mygo.Clipboard.WriteText(src.Path)
					f.copiedUntil = ctx.Now().Add(time.Second)
					time.AfterFunc(time.Second, d.window.Invalidate)
				}
				if d.sourceIcon(ctx, tr.SourceControlDiffToolbarOpenFile(), "File01Icon", false).Clicked() {
					if view := d.explorerViewOf(cmp.Or(src.Checkout, v.tab.In())); view != nil {
						d.openExplorerFile(view, src.Path)
					}
				}
			})
			if f.open && (f.result == nil && f.failure.Text == "" || f.stale) && !f.loading {
				d.loadSourceDiffFile(v, src, f)
				ctx.AnimationFrame()
			}
			t.SidebarDisclosure(ctx, &f.disclosure, f.open, func() {
				if f.failure.Text != "" {
					n.Box(ctx).FillWidth().Padding(8).Children(func() { d.failureNotice(ctx, "", f.failure) })
					if t.Button(ctx, u.ButtonOptions{Label: tr.DiffViewerRetry(), Variant: u.ButtonGhost, Size: "sm"}).Clicked() {
						d.loadSourceDiffFile(v, src, f)
					}
					return
				}
				if f.result == nil {
					d.sourceDiffLoading(ctx)
					return
				}
				if !slices.Contains([]string{"text", "patch"}, f.result.State) {
					d.sourceDiffContent(ctx.Key("content"), v, src, f)
					return
				}
				if f.media.picture && sourceDiffPicture(f.result) {
					d.sourceDiffContent(ctx.Key("content"), v, src, f)
					return
				}
				d.sourceDiffEncoding(ctx, f.result)
				st := &f.state
				st.Layout = editor.DiffSplit
				if d.sourceDiffInline(v) || f.result.ChangeType == "added" || f.result.ChangeType == "deleted" {
					st.Layout = editor.DiffUnified
				}
				st.Inline = editor.DiffInlineNone
				if v.words {
					paired := 0
					for _, hunk := range st.Hunks() {
						paired += min(hunk.OldEnd-hunk.OldStart, hunk.NewEnd-hunk.NewStart)
					}
					if paired <= 320 {
						st.Inline = editor.DiffInlineWordAlt
					}
				}
				patch := f.result.State == "patch"
				if patch && (v.full || v.ignore) {
					n.Text(ctx, tr.DiffViewerPartialOptions()).Padding(8).TextColor(t.Tokens.Color("muted-foreground"))
				}
				st.ExpandUnchanged = !patch && (v.full || v.findFile == key && f.findInput != "")
				st.Wrap, st.LineSelection, st.FitContent = v.wrap, true, true
				st.IgnoreHorizontalSpace = v.ignore && !patch
				st.ExpansionLines = 20
				st.Font = n.Font{Family: t.CodeFont, Size: t.CodeFontSize}
				st.Theme = theme
				st.Bindings = sourceDiffBindings
				if !patch && len(st.Hunks()) == 0 {
					label := tr.DiffViewerEmpty()
					if v.ignore {
						label = tr.DiffViewerFilteredEmpty()
					}
					n.Text(ctx, label).Padding(8).TextColor(t.Tokens.Color("muted-foreground"))
					if !st.ExpandUnchanged {
						return
					}
				}
				if selected, ok := st.SelectedLines(); ok {
					value := app.DiffSelection{Old: selected.Side == editor.DiffOld, Start: selected.Start, End: selected.End}
					if v.prefs.Selections == nil {
						v.prefs.Selections = map[string]app.DiffSelection{}
					}
					if old, exists := v.prefs.Selections[key]; !exists || old != value {
						v.prefs.Selections[key] = value
						d.saveSourceDiff(v)
					}
				} else if _, exists := v.prefs.Selections[key]; exists {
					delete(v.prefs.Selections, key)
					d.saveSourceDiff(v)
				}
				view := editor.DiffView(ctx, st).FillWidth().MinWidth(0)
				if target := f.reveal; target != nil && f.open {
					if !f.revealPrepared || view.Bounds().H <= 0 {
						f.revealPrepared = true
						ctx.AnimationFrame()
					} else {
						lineTop := st.LineTop(target.Side, target.Start)
						v.list.RestoreScrollAnchor(i, max(0, lineTop+float64(view.Bounds().Y-fileRow.Bounds().Y)-60))
						f.reveal = nil
						ctx.AnimationFrame()
					}
				}
			})
		})
		d.sourceDiffFindBar(ctx, v)
		if !v.jumpOpen && surface.Shortcut(sourceDiffFindModifier(), n.KeyF) {
			if v.findFile != "" {
				v.findInputFocus = true
			} else if v.files[v.focused] != nil {
				d.openSourceDiffFind(v, v.focused)
			}
			ctx.AnimationFrame()
		}

	})
}

func (d *desktop) saveSourceDiff(v *sourceDiffView) {
	if d.preferences == nil {
		return
	}
	if v.persist != nil {
		v.persist.Stop()
	}
	v.persist = time.AfterFunc(180*time.Millisecond, func() {
		mygo.RunOnMain(func() {
			if d.sourceControl.diffs[v.tab.ID] != v {
				return
			}
			d.writeSourceDiff(v)
		})
	})
}

func (d *desktop) writeSourceDiff(v *sourceDiffView) {
	prefs := v.prefs
	prefs.Inline, prefs.Wrap, prefs.Full, prefs.Words, prefs.Ignore, prefs.Expand = v.inline, v.wrap, v.full, v.words, v.ignore, v.expandAll
	prefs.Open = map[string]bool{}
	prefs.Focus, prefs.FocusRequest = v.focused, v.focusRequest
	prefs.FindOwner = v.findFile
	for key, file := range v.files {
		prefs.Open[key] = file.open
	}
	d.preferences.Update(func(p *app.Preferences) {
		if p.SourceDiffTabs == nil {
			p.SourceDiffTabs = map[string]app.DiffTabPreference{}
		}
		p.SourceDiffTabs[v.tab.ID] = prefs
	})
}

func (d *desktop) releaseClosedDiffs(before, after *c.ChatView) {
	for _, tab := range before.Tabs {
		diff, ok := tab.(*c.GitDiffTab)
		if ok && !slices.ContainsFunc(after.Tabs, func(tab c.ViewTab) bool {
			return tab.TabIdentity().ID == diff.ID
		}) {
			d.removeSourceDiff(diff.ID)
		}
	}
}

func (d *desktop) removeSourceDiff(id string) {
	v := d.sourceControl.diffs[id]
	if v != nil {
		if v.persist != nil {
			v.persist.Stop()
		}
		for _, file := range v.files {
			file.media.close()
		}
	}
	delete(d.sourceControl.diffs, id)
	if d.preferences != nil && d.preferences.Current.SourceDiffTabs[id].Open != nil {
		d.preferences.Update(func(p *app.Preferences) { delete(p.SourceDiffTabs, id) })
	}
}
