package main

import (
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

type sidebarProjectMotion struct {
	initialized, expanded, moving bool
}

// A layer only holds elements from the current build. Bounds on those elements
// come from the preceding layout, including the two scroll offsets.
type sidebarProjectLayer struct {
	active bool
	clip   n.Rect
	marks  []sidebarProjectMark
}

type sidebarProjectMark struct {
	item         c.WorktreeAgentSummary
	icon, button n.Element
	selected     bool
}

func (l *sidebarProjectLayer) interactive() bool { return l == nil || l.active }

func (l *sidebarProjectLayer) capture(item c.WorktreeAgentSummary, icon, button n.Element, selected bool) {
	if l != nil && item.Kind == "chat" {
		l.marks = append(l.marks, sidebarProjectMark{item: item, icon: icon, button: button, selected: selected})
	}
}

func (d *desktop) sidebarProjectDisclosure(ctx *n.Context, project c.ProjectWithWorktrees, expanded bool, selection sidebarAgentSelection, motion *sidebarProjectMotion) {
	frame := n.Column(ctx.Key("project-agents")).FillWidth().Shrink(0)
	target := float32(0)
	if expanded {
		target = 1
	}
	animation := d.theme.Tokens.Animation("motion-slow", "easing-standard")
	goal := target
	if motion.initialized && !motion.moving && motion.expanded != expanded && !ctx.Preferences().ReduceMotion {
		// Give the incoming layer one layout at its natural size before starting
		// the clock. A reversal already has both layouts and can start at once.
		goal = 1 - target
		ctx.AnimationFrame()
	}
	progress := frame.AnimateTo("disclosure", goal, animation)
	*motion = sidebarProjectMotion{initialized: true, expanded: expanded, moving: progress != target}
	frame.Children(func() {
		if !motion.moving {
			if !expanded {
				if h := d.sidebarChats.projects[project.Project.ID]; h != nil && h.limit > sidebarHistoryPage {
					h.limit = sidebarHistoryPage
					d.invalidateSidebarProjectHistory(project.Project.ID)
				}
			}
			d.sidebarProjectPanel(ctx, project, expanded, selection, nil, 1)
			return
		}

		frame.Clip()
		backdrop := n.Box(ctx.Key("shared-selection")).Absolute().Left(0).Top(0).Fill().
			IgnoreInput(true).AccessHidden(true)
		compact := sidebarProjectLayer{active: !expanded}
		list := sidebarProjectLayer{active: expanded}
		compactPanel := d.sidebarProjectPanel(ctx, project, false, selection, &compact, 1-progress)
		listPanel := d.sidebarProjectPanel(ctx, project, true, selection, &list, progress)
		frame.Height(sidebarProjectMix(compactPanel.Bounds().H, listPanel.Bounds().H, progress))

		d.paintSidebarProjectMatches(ctx, frame.Bounds(), backdrop, compact, list, progress)
	})
}

func (d *desktop) sidebarProjectPanel(ctx *n.Context, project c.ProjectWithWorktrees, expanded bool, selection sidebarAgentSelection, layer *sidebarProjectLayer, opacity float32) n.Element {
	panel := n.Column(ctx.Key(expanded)).FillWidth().Shrink(0)
	if layer != nil {
		panel.Absolute().Left(0).Top(0).Opacity(opacity).
			IgnoreInput(!layer.active || opacity == 0).AccessHidden(!layer.active || opacity == 0)
	}
	panel.Children(func() { d.projectChatRows(ctx, project, expanded, selection, layer) })
	return panel
}

func (d *desktop) paintSidebarProjectMatches(ctx *n.Context, frame n.Rect, backdrop n.Element, compact, list sidebarProjectLayer, progress float32) {
	if progress == 0 || progress == 1 {
		return
	}
	viewport := d.sidebarChats.viewport
	compactMarks := make(map[string]sidebarProjectMark, len(compact.marks))
	for _, mark := range compact.marks {
		bounds := mark.icon.Bounds()
		if sidebarProjectContains(compact.clip, bounds) && sidebarProjectContains(viewport, bounds) {
			compactMarks[mark.item.Key()] = mark
		}
	}
	t := d.theme
	for _, to := range list.marks {
		from, ok := compactMarks[to.item.Key()]
		if !ok {
			continue
		}
		end := to.icon.Bounds()
		if !sidebarProjectContains(viewport, end) {
			continue
		}
		start := from.icon.Bounds()
		from.icon.Opacity(0)
		to.icon.Opacity(0)
		color := t.Tokens.Color("sidebar-foreground").Mix(t.Tokens.Color("muted-foreground"), progress)
		if from.selected && to.selected {
			color = t.Tokens.Color("sidebar-accent-foreground")
			from.button.Background(n.Transparent).BorderColor(n.Transparent).NoShadow()
			to.button.Background(n.Transparent).NoShadow()
			a, b := from.button.Bounds(), to.button.Bounds()
			backdrop.Children(func() {
				surface := n.Box(ctx.Key(to.item.Key())).Absolute().
					Left(sidebarProjectMix(a.X, b.X, progress)-frame.X).
					Top(sidebarProjectMix(a.Y, b.Y, progress)-frame.Y).
					Size(sidebarProjectMix(a.W, b.W, progress), sidebarProjectMix(a.H, b.H, progress)).
					Radius(sidebarProjectMix(u.RadiusSM, u.RadiusLG, progress)).
					Background(t.Tokens.Color("raised")).Border(1-progress, t.Tokens.Color("border"))
				t.Tokens.Elevate(surface, "whisper")
			})
		}
		n.Box(ctx.Key(to.item.Key())).Absolute().
			Left(sidebarProjectMix(start.X, end.X, progress)-frame.X).
			Top(sidebarProjectMix(start.Y, end.Y, progress)-frame.Y).
			Size(end.W, end.H).TextColor(color).IgnoreInput(true).AccessHidden(true).
			Children(func() { d.sidebarChatMark(ctx, to.item, true) })
	}
}

func sidebarProjectMix(from, to, progress float32) float32 {
	return from + (to-from)*progress
}

func sidebarProjectContains(view, bounds n.Rect) bool {
	return bounds.W > 0 && bounds.H > 0 &&
		bounds.X >= view.X && bounds.X+bounds.W <= view.X+view.W &&
		bounds.Y >= view.Y && bounds.Y+bounds.H <= view.Y+view.H
}
