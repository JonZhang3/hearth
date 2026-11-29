package main

import (
	"math"
	"slices"

	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

type sourceGraphLane struct{ id, color string }
type sourceGraphRow struct {
	input, output []sourceGraphLane
	lane          int
	color         string
	item          c.SourceControlCommit
	refColors     map[string]string
	gap           bool
	boundary      bool
	startsGraph   bool
}

// Projects the complete loaded history together so virtual rows and pagination
// never assign a different color to an already visible lane.
func sourceHistoryLanes(items []c.SourceControlCommit, scope *c.SourceControlHistoryScope, filtered bool) []sourceGraphRow {
	byRef, byHead := map[string]string{}, map[string]string{}
	if scope != nil {
		for _, entry := range []struct {
			color string
			ref   *c.SourceControlHistoryReference
		}{{"current", scope.Current}, {"upstream", scope.Upstream}, {"base", scope.Base}, {"comparison", scope.Comparison}} {
			if entry.ref != nil {
				byRef[entry.ref.FullName], byHead[entry.ref.Revision] = entry.color, entry.color
			}
		}
		for _, ref := range scope.Heads {
			if _, ok := byRef[ref.FullName]; !ok {
				byRef[ref.FullName] = ""
			}
		}
	}
	labelColor := func(item c.SourceControlCommit) string {
		for _, ref := range item.Refs {
			if color := byRef[ref.FullName]; color != "" {
				return color
			}
		}
		return byHead[item.ID]
	}
	itemsByID := map[string]c.SourceControlCommit{}
	for _, item := range items {
		itemsByID[item.ID] = item
	}
	palette := []string{"lane-1", "lane-2", "lane-3", "lane-4", "lane-5"}
	colorIndex := -1
	var lanes []sourceGraphLane
	rows := make([]sourceGraphRow, 0, len(items))
	for i, item := range items {
		row := sourceGraphRow{item: item, refColors: map[string]string{}}
		if filtered {
			row.color = labelColor(item)
			if row.color == "" {
				row.color = palette[0]
			}
			if i > 0 {
				row.input = []sourceGraphLane{{item.ID, row.color}}
				row.gap = !slices.Contains(items[i-1].ParentIDs, item.ID)
			}
			if len(item.ParentIDs) > 0 {
				row.output = []sourceGraphLane{{item.ParentIDs[0], row.color}}
			}
		} else {
			row.input = slices.Clone(lanes)
			firstAdded := false
			if len(item.ParentIDs) > 0 {
				for _, lane := range row.input {
					if lane.id == item.ID {
						if !firstAdded {
							color := labelColor(item)
							if color == "" {
								color = lane.color
							}
							row.output = append(row.output, sourceGraphLane{item.ParentIDs[0], color})
							firstAdded = true
						}
					} else {
						row.output = append(row.output, lane)
					}
				}
			}
			start := 0
			if firstAdded {
				start = 1
			}
			for j := start; j < len(item.ParentIDs); j++ {
				parent := item.ParentIDs[j]
				color := ""
				if j == 0 {
					color = labelColor(item)
				} else if branch, ok := itemsByID[parent]; ok {
					color = labelColor(branch)
				}
				if color == "" {
					colorIndex = (colorIndex + 1) % len(palette)
					color = palette[colorIndex]
				}
				row.output = append(row.output, sourceGraphLane{parent, color})
			}
			row.lane = slices.IndexFunc(row.input, func(l sourceGraphLane) bool { return l.id == item.ID })
			if row.lane < 0 {
				row.lane = len(row.input)
			}
			switch {
			case row.lane < len(row.output):
				row.color = row.output[row.lane].color
			case row.lane < len(row.input):
				row.color = row.input[row.lane].color
			default:
				row.color = labelColor(item)
			}
			if row.color == "" {
				row.color = palette[0]
			}
		}
		for _, ref := range item.Refs {
			if color, ok := byRef[ref.FullName]; ok {
				if color == "" {
					color = row.color
				}
				row.refColors[ref.FullName] = color
			}
		}
		lanes = row.output
		rows = append(rows, row)
	}
	return rows
}

func (d *desktop) sourceHistoryGraph(ctx *n.Context, row sourceGraphRow, laneLimit int, laneWidth float32) {
	width := float32(min(laneLimit, max(1, len(row.input), len(row.output)))+1) * laneWidth
	n.Box(ctx).Width(width).Height(32).Shrink(0).AccessHidden(true).Draw(func(p *n.Painter, b n.Rect) {
		t := d.theme
		x := func(lane int) float32 { return b.X + float32(min(lane, laneLimit-1)+1)*laneWidth }
		top, mid, bottom := b.Y, b.Y+b.H/2, b.Y+b.H
		edge := func(from, to, start, bend, end float32, color string) {
			path := new(n.Path).MoveTo(from, start).CubeTo(from, bend, to, bend, to, end)
			p.StrokePath(path, 1.25, t.Tokens.Color("git-graph-"+color))
		}
		node := x(row.lane)
		if row.item.ID == "" {
			if row.gap {
				for y := top; y < bottom; y += 6 {
					p.Fill(n.Rect{X: node - .5, Y: y, W: 1, H: 3}, t.Tokens.Color("git-graph-muted"), 0)
				}
				return
			}
			for i, lane := range row.output {
				start := top
				if row.boundary && row.startsGraph {
					start = mid
				}
				edge(x(i), x(i), start, mid, bottom, lane.color)
			}
			if row.boundary {
				color := t.Tokens.Color("git-graph-" + row.color)
				p.Fill(n.Rect{X: node - 5, Y: mid - 5, W: 10, H: 10}, t.Tokens.Color("background"), 5)
				for i := range 8 {
					angle := float64(i) * math.Pi / 4
					x, y := node+float32(math.Cos(angle))*4.5, mid+float32(math.Sin(angle))*4.5
					p.Fill(n.Rect{X: x - .8, Y: y - .8, W: 1.6, H: 1.6}, color, .8)
				}
			}
			return
		}
		if row.gap {
			color := t.Tokens.Color("git-graph-muted")
			for y := top; y < mid; y += 6 {
				p.Fill(n.Rect{X: node, Y: y, W: 1.25, H: 3}, color, 0)
			}
		}
		for i, lane := range row.input {
			if lane.id == row.item.ID {
				if !row.gap {
					edge(x(i), node, top, (top+mid)/2, mid, lane.color)
				}
				continue
			}
			j := slices.Index(row.output, lane)
			if j < 0 {
				j = slices.IndexFunc(row.output, func(other sourceGraphLane) bool { return other.id == lane.id })
			}
			if j >= 0 {
				edge(x(i), x(j), top, mid, bottom, lane.color)
			}
		}
		for _, parent := range row.item.ParentIDs {
			i := slices.Index(row.output, sourceGraphLane{parent, row.color})
			if i < 0 {
				i = slices.IndexFunc(row.output, func(l sourceGraphLane) bool { return l.id == parent })
			}
			if i >= 0 {
				edge(node, x(i), mid, (mid+bottom)/2, bottom, row.output[i].color)
			}
		}
		color := t.Tokens.Color("git-graph-" + row.color)
		circle := func(radius float32, fill n.Color) {
			p.Fill(n.Rect{X: node - radius, Y: mid - radius, W: 2 * radius, H: 2 * radius}, fill, radius)
		}
		switch {
		case slices.ContainsFunc(row.item.Refs, func(ref c.SourceControlHistoryReference) bool { return ref.IsHead }):
			circle(5.5, color)
			circle(1.75, t.Tokens.Color("background"))
		case len(row.item.ParentIDs) > 1:
			circle(4, color)
			circle(2.7, t.Tokens.Color("background"))
		default:
			circle(3, color)
		}
	})
}
