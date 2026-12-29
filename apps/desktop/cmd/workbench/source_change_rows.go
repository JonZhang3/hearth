package main

import (
	"fmt"
	"slices"
	"unicode/utf16"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) sourceChangeRowStyle(ctx *n.Context, line n.Element, selected, spaced bool) {
	t := d.theme
	line.FillWidth().MinWidth(0).Height(32).AlignItems(n.Center).Radius(u.RadiusLG)
	if spaced {
		line.Height(30).Margin(2, 0, 0, 0)
	}
	background := n.Transparent
	if selected {
		background = t.Tokens.Color("state-selected")
	}
	if line.Hovered() {
		background = t.Tokens.Color("state-hover")
	}
	if !ctx.Preferences().ReduceMotion {
		background = line.AnimateColor("source-change-hover", background, t.Tokens.Animation("motion-base", "easing-standard"))
	}
	line.Background(background)
}

func (d *desktop) sourceChangeGroupRow(ctx *n.Context, s *sourceWorktree, row sourceChangeRow, spaced bool, pose sourceChangePose) {
	t := d.theme
	area, group := row.area, row.group
	line := n.Row(ctx)
	pose.apply(line)
	d.sourceChangeRowStyle(ctx, line, false, group && spaced)
	line.Children(func() {
		label := fmt.Sprintf("%s %d", row.label, len(row.children))
		button := t.ButtonBase(ctx, false).Label(label).Expanded(row.expanded).Grow(1).FillHeight().MinWidth(0).
			PaddingStart(float32(row.depth*16 + 8)).PaddingEnd(16).Gap(4).AlignItems(n.Center).Justify(n.Start).
			FocusRing(true).FocusRingOffset(-2).FocusRingColor(t.Tokens.Color("ring"))
		button.Children(func() {
			d.sourceRowChevron(ctx, row.expanded, 16)
			if !group {
				icon := "Folder01Icon"
				if row.expanded {
					icon = "FolderOpenIcon"
				}
				n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("icon"))
			}
			name := n.Text(ctx, row.label).SingleLine().MinWidth(0).FontWeight(400)
			n.Text(ctx, fmt.Sprint(len(row.children))).FontFeatures("tnum").FontSize(t.CaptionFontSize()).
				TextColor(t.Tokens.Color("muted-foreground")).Shrink(0)
			if group {
				name.TextColor(t.Tokens.Color("muted-foreground"))
			} else {
				name.Grow(1)
			}
		})
		if button.Clicked() {
			prefs := d.sourcePanelPrefs(s)
			if s.changeDisclosure != nil {
				prefs = *s.changeDisclosure
			}
			if group {
				prefs.CollapsedChangeAreas = slices.DeleteFunc(slices.Clone(prefs.CollapsedChangeAreas), func(x string) bool { return x == area })
				if row.expanded {
					prefs.CollapsedChangeAreas = append(prefs.CollapsedChangeAreas, area)
				}
			} else {
				keys := make([]string, 0, len(row.compactPaths))
				for _, path := range row.compactPaths {
					key := area + ":" + path
					if len(utf16.Encode([]rune(key))) <= 1024 {
						keys = append(keys, key)
					}
				}
				prefs.CollapsedBranchPaths = slices.DeleteFunc(slices.Clone(prefs.CollapsedBranchPaths), func(x string) bool { return slices.Contains(keys, x) })
				if row.expanded {
					prefs.CollapsedBranchPaths = append(prefs.CollapsedBranchPaths, keys...)
					if count := len(prefs.CollapsedBranchPaths); count > 200 {
						prefs.CollapsedBranchPaths = prefs.CollapsedBranchPaths[count-200:]
					}
				}
			}
			d.saveSourceChangeDisclosure(s, prefs)
		}
		changes := func() []c.SourceControlChange {
			entries := make([]c.SourceControlChange, 0, len(row.children))
			for _, entry := range row.children {
				entries = append(entries, *entry)
			}
			return entries
		}
		d.sourceChangeActions(ctx, s, line, area, group, func() []string {
			return sourceMutationPaths(changes())
		}, func() {
			d.openSourceDiscard(s, row.label, changes())
		})
	})
}

func (d *desktop) sourceChangeStats(ctx *n.Context, e c.SourceControlChange) {
	t := d.theme
	if e.Additions != nil && *e.Additions > 0 {
		n.Text(ctx, "+"+d.formatCount(*e.Additions)).FontSize(t.CaptionFontSize()).FontFeatures("tnum").TextColor(t.Tokens.Color("git-added"))
	}
	if e.Deletions != nil && *e.Deletions > 0 {
		n.Text(ctx, "−"+d.formatCount(*e.Deletions)).FontSize(t.CaptionFontSize()).FontFeatures("tnum").TextColor(t.Tokens.Color("git-deleted"))
	}
	badge, color := "?", "muted-foreground"
	switch e.Status {
	case "added":
		badge, color = "A", "git-added"
	case "modified":
		badge, color = "M", "git-modified"
	case "deleted":
		badge, color = "D", "git-deleted"
	case "renamed":
		badge, color = "R", "git-renamed"
	case "copied":
		badge, color = "C", "git-renamed"
	case "unmerged":
		badge, color = "U", "git-conflict"
	case "type-changed":
		badge, color = "T", "git-modified"
	}
	n.Row(ctx).Width(16).Shrink(0).Justify(n.Center).Children(func() {
		n.Text(ctx, badge).FontSize(t.CaptionFontSize()).FontWeight(500).TextColor(t.Tokens.Color(color))
	})
}

func (d *desktop) sourceChangeActions(ctx *n.Context, s *sourceWorktree, line n.Element, area string, group bool, paths func() []string, discard func()) {
	if area == "committed" {
		return
	}
	t, tr := d.theme, d.tr
	overlay := n.Row(ctx).Absolute().Right(8).Top(0).Bottom(0).PaddingX(4).Radius(u.RadiusLG).AlignItems(n.Center)
	// A click leaves the focus on its button, so only focus from the keyboard
	// keeps the actions shown without hover.
	visible := !ctx.Preferences().Hover() || line.Hovered()
	overlay.Children(func() {
		render := func(label, icon string) bool {
			button := t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-xs", Disabled: s.busy, Children: func() {
				n.Icon(ctx, icons.Get(icon, false)).Size(14, 14)
			}})
			t.TooltipWithOptions(ctx, button, label, u.TooltipOptions{Side: n.AnchorBottom})
			visible = visible || button.FocusVisible()
			return button.Clicked()
		}
		if area == "unstaged" || area == "untracked" {
			label, icon := tr.SourceControlDiscardChanges(), "Undo02Icon"
			if area == "untracked" {
				label, icon = tr.SourceControlDeleteUntracked(), "Delete02Icon"
			} else if group {
				label = tr.SourceControlDiscardAllChanges()
			}
			if render(label, icon) {
				discard()
			}
		}
		action, label, icon := "stage", tr.SourceControlStageChanges(), "Add01Icon"
		if area == "staged" {
			action, label, icon = "unstage", tr.SourceControlUnstageChanges(), "MinusSignIcon"
		} else if group && area == "unstaged" {
			label = tr.SourceControlStageAllChanges()
		}
		if render(label, icon) {
			d.sourceAction(s, "git.change", c.SourceControlRequest{Action: action, Area: area, Paths: paths()})
		}
	})
	opacity := float32(0)
	if visible {
		opacity = 1
	}
	if !ctx.Preferences().ReduceMotion {
		opacity = overlay.AnimateTo("source-change-actions", opacity, t.Tokens.Animation("motion-base", "easing-standard"))
	}
	// Ignoring input would drop the focus a click left here, and with it the
	// place the next Tab continues from.
	overlay.Background(t.Tokens.Color("state-hover-solid")).Opacity(opacity).IgnoreInput(!visible && !overlay.FocusWithin())
}

type sourceChangeRow struct {
	sourceFileRow
	key, area string
	group     bool
}

func (d *desktop) sourceChangeProjection(s *sourceWorktree) ([]sourceChangeRow, bool) {
	prefs := d.sourcePanelPrefs(s)
	if override := s.changeDisclosure; override != nil {
		prefs.CollapsedBranchPaths, prefs.CollapsedChangeAreas = override.CollapsedBranchPaths, override.CollapsedChangeAreas
	}
	tree := prefs.ViewMode != "list"
	changes := s.status.Entries
	if s.refs.comparison != nil {
		changes = append(slices.Clone(changes), s.refs.comparison.Entries...)
	}
	tr := d.tr
	if s.changeStatus != s.status {
		s.changeStatus = s.status
		if len(s.changes.rows) > 0 && reconcileSourceChangeDisclosure(&prefs, s.changes.rows, changes) {
			d.saveSourceChangeDisclosure(s, prefs)
		}
	}
	rows := projectSourceChangeRows(prefs, changes, false)
	labels := map[string]string{
		"conflict": tr.SourceControlAreaConflict(), "staged": tr.SourceControlAreaStaged(),
		"unstaged": tr.SourceControlAreaUnstaged(), "untracked": tr.SourceControlAreaUntracked(),
		"committed": tr.SourceControlAreaCommitted(),
	}
	for i := range rows {
		if rows[i].group {
			rows[i].label = labels[rows[i].area]
		}
	}
	return rows, tree
}

func projectSourceChangeRows(p c.ViewSourceControlState, changes []c.SourceControlChange, allDirectories bool) []sourceChangeRow {
	var rows []sourceChangeRow
	closed := make(map[string]bool, len(p.CollapsedBranchPaths))
	for _, key := range p.CollapsedBranchPaths {
		closed[key] = true
	}
	for _, area := range []string{"conflict", "staged", "unstaged", "untracked", "committed"} {
		var entries []*c.SourceControlChange
		for i := range changes {
			if changes[i].Area == area {
				entries = append(entries, &changes[i])
			}
		}
		if len(entries) == 0 {
			continue
		}
		expanded := !slices.Contains(p.CollapsedChangeAreas, area)
		rows = append(rows, sourceChangeRow{sourceFileRow: sourceFileRow{children: entries, expanded: expanded}, key: area, area: area, group: true})
		if !expanded {
			continue
		}
		for _, file := range projectSourceFiles(entries, p.ViewMode != "list" || allDirectories, func(path string) bool {
			return !allDirectories && closed[area+":"+path]
		}) {
			key := area + ":" + file.path
			if file.file != nil {
				key = sourceChangeKey(*file.file)
			}
			rows = append(rows, sourceChangeRow{sourceFileRow: file, key: key, area: area})
		}
	}
	return rows
}

// Keep a visible file visible when Git moves it, and keep expanded parents
// expanded when a change causes a directory chain to be compacted.
func reconcileSourceChangeDisclosure(p *c.ViewSourceControlState, previous []sourceChangeRow, entries []c.SourceControlChange) bool {
	keys := make(map[string]bool, len(entries))
	for _, entry := range entries {
		keys[sourceChangeKey(entry)] = true
	}
	moved := map[string]bool{}
	expanded := map[string]bool{}
	for _, row := range previous {
		switch {
		case row.file != nil && row.area != "committed" && !keys[row.key]:
			moved[row.file.Path] = true
		case row.file == nil && !row.group && row.expanded:
			for _, path := range row.compactPaths {
				expanded[row.area+":"+path] = true
			}
		}
	}
	openAreas, openPaths := map[string]bool{}, map[string]bool{}
	for _, entry := range entries {
		if entry.Area == "committed" || !moved[entry.Path] {
			continue
		}
		openAreas[entry.Area] = true
		for i, char := range entry.Path {
			if char == '/' {
				openPaths[entry.Area+":"+entry.Path[:i]] = true
			}
		}
	}
	areas := slices.DeleteFunc(slices.Clone(p.CollapsedChangeAreas), func(area string) bool { return openAreas[area] })
	prefs := *p
	prefs.CollapsedChangeAreas = areas
	for _, row := range projectSourceChangeRows(prefs, entries, true) {
		chain := row.compactPaths
		if len(chain) < 2 {
			continue
		}
		if slices.ContainsFunc(chain[:len(chain)-1], func(path string) bool { return expanded[row.area+":"+path] }) {
			for _, path := range chain {
				openPaths[row.area+":"+path] = true
			}
		}
	}
	paths := slices.DeleteFunc(slices.Clone(p.CollapsedBranchPaths), func(path string) bool { return openPaths[path] })
	changed := len(areas) != len(p.CollapsedChangeAreas) || len(paths) != len(p.CollapsedBranchPaths)
	p.CollapsedBranchPaths, p.CollapsedChangeAreas = paths, areas
	return changed
}

func (d *desktop) saveSourceChangeDisclosure(s *sourceWorktree, prefs c.ViewSourceControlState) {
	if d.data.Session.WorktreeID != s.id {
		d.sourcePrefs(s, func(p *c.ViewSourceControlState) {
			p.CollapsedBranchPaths, p.CollapsedChangeAreas = prefs.CollapsedBranchPaths, prefs.CollapsedChangeAreas
		})
		return
	}
	s.changeDisclosure = &prefs
	d.reconcileChatView(s.id, func(current *c.ChatView) *c.ChatView {
		if current == nil {
			return nil
		}
		next := *current
		next.Sidebar.SourceControl.CollapsedBranchPaths = prefs.CollapsedBranchPaths
		next.Sidebar.SourceControl.CollapsedChangeAreas = prefs.CollapsedChangeAreas
		return &next
	}, func() {
		if s.changeDisclosure == &prefs {
			s.changeDisclosure = nil
		}
	})
}
