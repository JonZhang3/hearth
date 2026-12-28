package main

import (
	"fmt"
	"runtime"
	"strings"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

type sourceDiffFindState struct {
	result  *c.SourceControlDiff
	query   string
	ignore  bool
	matches []editor.DiffLineRange
	index   int
}

func sourceDiffFindModifier() n.Modifiers {
	if runtime.GOOS == "darwin" {
		return n.Super
	}
	return n.Ctrl
}

// Route the standard shortcut to the owning card rather than either editor.
var sourceDiffBindings = []editor.Binding{
	{Mods: sourceDiffFindModifier(), Key: n.KeyF, Command: editor.NoCommand},
}

// Search the new snapshot once and include only changed old lines, since
// unchanged context is already counted on the new side.
func sourceDiffMatches(state *editor.DiffState, query string) []editor.DiffLineRange {
	if query == "" || state.Old == nil || state.New == nil {
		return nil
	}
	needle := strings.ToLower(query)
	var results []editor.DiffLineRange
	appendMatches := func(buf editor.Snapshot, side editor.DiffSide, start, end int) {
		for i := start; i < end; i++ {
			if strings.Contains(strings.ToLower(buf.Line(i)), needle) {
				results = append(results, editor.DiffLineRange{Side: side, Start: i, End: i})
			}
		}
	}
	old, current := state.Old.Snapshot(), state.New.Snapshot()
	appendMatches(current, editor.DiffNew, 0, current.LineCount())
	for _, hunk := range state.Hunks() {
		appendMatches(old, editor.DiffOld, hunk.OldStart, min(hunk.OldEnd, old.LineCount()))
	}
	return results
}

// The owner is one file card, while the search bar stays above the viewport
// when a match scrolls its card's header out of view.
func (d *desktop) openSourceDiffFind(v *sourceDiffView, key string) {
	if previous := v.files[v.findFile]; previous != nil && v.findFile != key {
		previous.reveal = nil
	}
	v.findFile, v.focused = key, key
	v.findInputFocus = true
	if f := v.files[key]; f != nil {
		f.open = true
		f.media.picture = false
	}
	d.saveSourceDiff(v)
}

func (d *desktop) sourceDiffFindBar(ctx *n.Context, v *sourceDiffView) {
	f := v.files[v.findFile]
	if f == nil || !f.open {
		return
	}
	t, tr := d.theme, d.tr
	key := v.findFile
	width, _ := ctx.Size()
	n.Row(ctx.Key(key)).Absolute().Top(52).Right(16).ZIndex(3).Width(min(360, max(152, width-40))).MaxWidthPercent(95).
		Padding(4).Gap(4).AlignItems(n.Center).Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("popover")).Role(n.RoleSearch).Label(tr.EditorFind()).Children(func() {
		input := t.Input(ctx, &f.findInput, u.FieldOptions{Label: tr.EditorFind(), Placeholder: tr.EditorFind()}).Grow(1).Width(0).AutoFocus().OnTextKey(func(key n.TextKey) bool {
			if key.Key != n.KeyEnter || key.Mods != 0 && key.Mods != n.Shift {
				return false
			}
			if key.Mods == n.Shift {
				f.findSteps--
			} else {
				f.findSteps++
			}
			return true
		})
		if v.findInputFocus {
			input.Focus()
			v.findInputFocus = false
		}
		query := f.findInput
		if query != v.prefs.Find[key] {
			if v.prefs.Find == nil {
				v.prefs.Find = make(map[string]string)
			}
			v.prefs.Find[key] = query
			d.saveSourceDiff(v)
		}
		if f.result != f.find.result || query != f.find.query || v.ignore != f.find.ignore {
			f.find = sourceDiffFindState{result: f.result, query: query, ignore: v.ignore}
			if f.failure.Text == "" && f.result != nil && (f.result.State == "text" || f.result.State == "patch") {
				f.state.IgnoreHorizontalSpace = v.ignore && f.result.State != "patch"
				f.find.matches = sourceDiffMatches(&f.state, query)
			}
			if len(f.find.matches) > 0 {
				v.requestDiffLine(key, f, f.find.matches[0])
			}
			ctx.AnimationFrame()
		}
		total := len(f.find.matches)
		if query != "" {
			current := 0
			if total > 0 {
				current = f.find.index + 1
			}
			n.Text(ctx, fmt.Sprintf("%d/%d", current, total)).FontFeatures("tnum").Shrink(0).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
		}
		if d.sourceIcon(ctx, tr.EditorPreviousMatch(), "ArrowUp01Icon", total == 0).KeepFocus().Clicked() {
			f.findSteps--
		}
		if d.sourceIcon(ctx, tr.EditorNextMatch(), "ArrowDown01Icon", total == 0).KeepFocus().Clicked() {
			f.findSteps++
		}
		if total > 0 && f.findSteps != 0 {
			f.find.index = (f.find.index + f.findSteps%total + total) % total
			v.requestDiffLine(key, f, f.find.matches[f.find.index])
			ctx.AnimationFrame()
		}
		f.findSteps = 0
		if d.sourceIcon(ctx, tr.EditorCloseFind(), "Cancel01Icon", false).Clicked() || input.Shortcut(0, n.KeyEscape) {
			if selected, ok := f.state.SelectedLines(); ok && total > 0 && selected == f.find.matches[f.find.index] {
				f.state.SetSelectedLines(editor.DiffLineRange{}, false)
			}
			f.reveal = nil
			v.findFile = ""
			v.returnFindFocus = key
			ctx.AnimationFrame()
			d.saveSourceDiff(v)
		}
	})
}

func (v *sourceDiffView) requestDiffLine(key string, f *sourceDiffFile, target editor.DiffLineRange) {
	v.settlingFocus = ""
	v.focused = key
	f.reveal, f.revealPrepared = &target, false
	f.open = true
	f.state.SetSelectedLines(target, true)
	first, last := v.list.Visible()
	for i, entry := range v.entries {
		if sourceDiffFileKey(entry.GitDiffSource) == key {
			if i < first || i > last {
				v.list.ScrollTo(i, n.Start)
			}
			return
		}
	}
}

func (v *sourceDiffView) moveDiffHunk(key string, f *sourceDiffFile, hunks []editor.DiffHunk, direction int) {
	if len(hunks) == 0 {
		return
	}
	if f.hunkIndex < 0 && direction < 0 {
		f.hunkIndex = len(hunks) - 1
	} else {
		f.hunkIndex = (f.hunkIndex + len(hunks) + direction) % len(hunks)
	}
	hunk := hunks[f.hunkIndex]
	side, first := editor.DiffNew, hunk.NewStart
	if hunk.NewStart == hunk.NewEnd {
		side, first = editor.DiffOld, hunk.OldStart
	}
	v.requestDiffLine(key, f, editor.DiffLineRange{Side: side, Start: first, End: first})
}
