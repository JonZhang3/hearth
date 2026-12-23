package main

import (
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

type resourceDisclosure struct {
	open   bool
	motion u.DisclosureState
}

func resourceBranch(state *map[string]*resourceDisclosure, id string, initial bool) *resourceDisclosure {
	if *state == nil {
		*state = make(map[string]*resourceDisclosure)
	}
	branch := (*state)[id]
	if branch == nil {
		branch = &resourceDisclosure{open: initial}
		(*state)[id] = branch
	}
	return branch
}

type resourceProject struct {
	id, name  string
	worktrees []c.WorktreeResourceSummary
}

func resourceProjects(worktrees []c.WorktreeResourceSummary) []resourceProject {
	var projects []resourceProject
	index := make(map[string]int)
	for _, worktree := range worktrees {
		if len(worktree.Sources) == 0 {
			continue
		}
		i, found := index[worktree.ProjectID]
		if !found {
			i = len(projects)
			index[worktree.ProjectID] = i
			projects = append(projects, resourceProject{id: worktree.ProjectID, name: worktree.ProjectName})
		}
		projects[i].worktrees = append(projects[i].worktrees, worktree)
	}
	return projects
}

func (d *desktop) resourceUsagePanel(ctx *n.Context, height float32) {
	v, t, tr := &d.resourceUsage, d.theme, d.tr
	current := ""
	if d.data != nil && d.data.Session != nil {
		current = d.data.Session.WorktreeID
	}
	if v.worktree != current {
		v.worktree, v.worktrees = current, nil
	}
	snapshot := v.snapshot
	n.Column(ctx).FillWidth().MinWidth(0).Children(func() {
		n.Row(ctx.Key("resource-header")).FillWidth().MinHeight(44).PaddingX(12).Gap(4).AlignItems(n.Center).Children(func() {
			n.Text(ctx, tr.ResourcesTitle()).FontWeight(600).Grow(1).MinWidth(0).SingleLine()
			d.resourceActionButton(ctx.Key("restart"), resourceRestart)
			d.resourceActionButton(ctx.Key("terminate"), resourceTerminate)
		})
		if message := d.resourceUsageStatus(); message != "" && snapshot.Status != "" {
			n.Box(ctx.Key("resource-state")).FillWidth().Padding(8, 12).Background(t.Tokens.Color("well")).Children(func() {
				n.Text(ctx, message).FillWidth().Wrap().Role(n.RoleStatus)
			})
		}
		switch {
		case snapshot.Status == "":
			t.Skeleton(ctx.Key("resource-loading")).Height(96).Margin(8, 12, 12, 12).Label(tr.ResourcesLoading())
			return
		case snapshot.CollectedAt == nil:
			return
		}
		projects := resourceProjects(snapshot.Worktrees)
		if len(projects) == 0 && len(snapshot.SharedGroups) == 0 {
			n.Column(ctx.Key("resource-empty")).FillWidth().Padding(20, 16).Gap(4).Children(func() {
				n.Text(ctx, tr.ResourcesEmptyTitle()).FontWeight(600)
				n.Text(ctx, tr.ResourcesEmptyDescription()).FillWidth().Wrap().TextColor(t.Tokens.Color("muted-foreground"))
			})
			return
		}

		memoryHeading := tr.ResourcesMemory()
		switch snapshot.MemoryMetric {
		case "physical-footprint":
			memoryHeading = tr.ResourcesMemoryFootprint()
		case "rss":
			memoryHeading = tr.ResourcesMemoryRss()
		case "working-set":
			memoryHeading = tr.ResourcesMemoryWorkingSet()
		}
		d.resourceRow(ctx.Key("columns"), 0, nil, tr.ResourcesProcess(), "", "CPU", memoryHeading, nil, true)
		n.Scroll(ctx.Key("resource-list")).FillWidth().MaxHeight(max(64, height)).Children(func() {
			n.Column(ctx).FillWidth().MinWidth(0).Padding(4, 8, 8, 8).Children(func() {
				for _, project := range projects {
					if project.id == c.StandaloneProjectID {
						project.name = tr.NavigationChats()
					}
					branch := resourceBranch(&v.projects, project.id, true)
					d.resourceRow(ctx.Key("project-"+project.id), 0, branch, project.name, "", "", "", nil, false)
					t.SidebarDisclosure(ctx.Key("project-body-"+project.id), &branch.motion, branch.open, func() {
						for _, worktree := range project.worktrees {
							active := worktree.WorktreeID == current
							branch := resourceBranch(&v.worktrees, worktree.WorktreeID, active)
							marker := ""
							if active {
								marker = tr.ResourcesCurrent()
							}
							d.resourceMetricRow(ctx.Key(worktree.WorktreeID), 12, branch, worktree.WorktreeName, marker, worktree.ResourceUsage)
							t.SidebarDisclosure(ctx.Key("worktree-body-"+worktree.WorktreeID), &branch.motion, branch.open, func() {
								for _, source := range worktree.Sources {
									d.resourceMetricRow(ctx.Key(source.ID), 34, nil, resourceSourceLabel(tr, source), "", source.ResourceUsage, v.ports[source.ID]...)
								}
							})
						}
					})
				}
				if len(snapshot.SharedGroups) != 0 {
					branch := &v.application
					d.resourceMetricRow(ctx.Key("application"), 0, branch, "Hearth", "", snapshot.Shared)
					t.SidebarDisclosure(ctx.Key("application-groups"), &branch.motion, branch.open, func() {
						for _, group := range snapshot.SharedGroups {
							d.resourceMetricRow(ctx.Key(group.ID), 24, nil, resourceSourceLabel(tr, group), "", group.ResourceUsage)
						}
					})
				}
			})
		})
	})
}

func resourceSourceLabel(tr i18n.Translator, source c.ResourceUsageGroup) string {
	if source.Kind == "chat" && source.Label == c.DefaultChatTitle {
		return tr.TabsNewChat()
	}
	if source.Label != "" {
		return source.Label
	}
	switch source.Kind {
	case "main":
		return tr.ResourcesKindsMain()
	case "browser":
		return tr.ViewBrowser()
	case "chat":
		return tr.ResourcesKindsChat()
	case "agent":
		return tr.ResourcesKindsAgent()
	case "script":
		return tr.ResourcesKindsScript()
	case "terminal":
		return tr.ResourcesKindsTerminal()
	default:
		return tr.ResourcesKindsOther()
	}
}

func (d *desktop) resourceMetricRow(ctx *n.Context, indent float32, branch *resourceDisclosure, name, marker string, usage c.ResourceUsage, ports ...c.ListeningPort) {
	cpu := d.resourceMetricText(usage.CPU, formatResourceCPU)
	memory := d.resourceMetricText(usage.Memory, formatResourceMemory)
	d.resourceRow(ctx, indent, branch, name, marker, cpu, memory, &usage, false, ports...)
}

// resourceRow renders measured cells from usage when it is set, and the
// cpu and memory strings as plain text otherwise (headings and groups).
func (d *desktop) resourceRow(ctx *n.Context, indent float32, branch *resourceDisclosure, name, marker, cpu, memory string, usage *c.ResourceUsage, header bool, ports ...c.ListeningPort) {
	t := d.theme
	var row n.Element
	if branch != nil {
		row = t.ButtonBase(ctx, false).FillWidth().MinWidth(0).Label(name).Expanded(branch.open).Radius(u.RadiusMD)
		if memory != "" {
			description := "CPU " + cpu + ", " + d.tr.ResourcesMemory() + " " + memory
			if marker != "" {
				description = marker + ", " + description
			}
			row.Description(description)
		}
		row.FocusRingColor(t.Tokens.Color("ring")).FocusRingOffset(-2).FocusRing(row.FocusVisible())
		if row.Hovered() {
			row.Background(t.Tokens.Color("state-hover"))
		}
		if row.Clicked() {
			branch.open = !branch.open
		}
	} else {
		row = n.Row(ctx).FillWidth().MinWidth(0)
	}
	padding := float32(8)
	if header {
		padding += 8
	}
	row.Row().MinHeight(30).Padding(3, padding, 3, padding+indent).Gap(8).AlignItems(n.Center).
		Font(t.UIFont).FontSize(t.UIFontSize).FontFeatures("tnum").Children(func() {
		if branch != nil {
			angle := float32(-90)
			if branch.open {
				angle = 0
			}
			icon := n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(12, 12).Shrink(0).AccessHidden(true)
			icon.Rotate(icon.AnimateTo("angle", angle, t.Tokens.Animation("motion-base", "easing-standard")))
		}
		n.Text(ctx, name).Grow(1).MinWidth(0).SingleLine()
		if marker != "" {
			n.Text(ctx, marker).SingleLine().Shrink(0).TextColor(t.Tokens.Color("faint-foreground"))
		}
		if len(ports) > 0 {
			n.Row(ctx.Key("ports")).Shrink(0).Gap(2).AlignItems(n.Center).Children(func() {
				d.portChips(ctx, ports, maxPortChips, func() { d.resourceUsage.open = false })
			})
		}
		cpuWidth, memoryWidth := t.UIFontSize*4.5, t.UIFontSize*6.2
		if usage == nil {
			n.Text(ctx, cpu).Width(cpuWidth).Shrink(0).SingleLine().TextAlign(n.End)
			n.Text(ctx, memory).Width(memoryWidth).Shrink(0).SingleLine().TextAlign(n.End)
			return
		}
		for _, cell := range []struct {
			key    string
			value  *float64
			format func(*float64) string
			width  float32
		}{{"cpu", usage.CPU, formatResourceCPU, cpuWidth}, {"memory", usage.Memory, formatResourceMemory, memoryWidth}} {
			n.Row(ctx.Key(cell.key)).Width(cell.width).Shrink(0).Justify(n.End).AlignItems(n.Center).Children(func() {
				d.resourceMetricValue(ctx.Key("value"), cell.value, cell.format, cell.width*.6)
			})
		}
	})
	if header {
		row.TextColor(t.Tokens.Color("muted-foreground"))
	}
}
