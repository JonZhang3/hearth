package ui

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	n "github.com/egoist/mygo/ui"
)

type TodoItemStatus string

const (
	TodoPending    TodoItemStatus = "pending"
	TodoInProgress TodoItemStatus = "in-progress"
	TodoCompleted  TodoItemStatus = "completed"
	TodoCancelled  TodoItemStatus = "cancelled"
)

type TodoItem struct {
	ID, Title, Detail           string
	Status                      TodoItemStatus
	Progress                    *float32
	TitleContent, DetailContent func(*n.Context)
}
type TodoListOptions struct {
	Title, Label, EmptyLabel              string
	TitleContent                          func(*n.Context)
	Open, DefaultOpen, CollapseOnComplete *bool
	OnOpenChange                          func(bool)
	MaxHeight                             float32
	StatusLabels                          map[TodoItemStatus]string
}
type todoRowState struct {
	item               TodoItem
	exiting            time.Time
	enter, initialized bool
	lastY              float32
	hasY               bool
}
type TodoListState struct {
	initialized, open, previousComplete bool
	count                               int
	disclosure                          AgentDisclosureState
	rows                                map[string]*todoRowState
	order                               []string
	scroll                              n.ScrollState
}

// TodoList preserves controlled disclosure ownership and reacts to completion
// edges, not rerenders: new unfinished work reopens a previously completed list.
func (t *Theme) TodoList(ctx *n.Context, state *TodoListState, items []TodoItem, o TodoListOptions) n.Element {
	if o.Title == "" {
		o.Title = "To-dos"
	}
	if o.Label == "" {
		o.Label = "Agent task list"
	}
	if o.EmptyLabel == "" {
		o.EmptyLabel = "No tasks yet"
	}
	if o.MaxHeight == 0 {
		o.MaxHeight = 248
	}
	initial := !state.initialized
	if initial {
		state.open = true
		if o.DefaultOpen != nil {
			state.open = *o.DefaultOpen
		}
		state.rows = map[string]*todoRowState{}
		state.initialized = true
	}
	open := state.open
	if o.Open != nil {
		open = *o.Open
	}
	setOpen := func(next bool) {
		if o.Open == nil {
			state.open = next
			open = next
		}
		if o.OnOpenChange != nil {
			o.OnOpenChange(next)
		}
		if o.Open != nil {
			open = *o.Open
		}
		ctx.AnimationFrame()
	}
	complete := 0
	for _, item := range items {
		if item.Status == TodoCompleted {
			complete++
		}
	}
	all := len(items) > 0 && complete == len(items)
	collapse := o.CollapseOnComplete == nil || *o.CollapseOnComplete
	if state.previousComplete && !all {
		setOpen(true)
	}
	if !state.previousComplete && all && collapse {
		setOpen(false)
	}
	state.previousComplete = all
	for _, row := range state.rows {
		if !slices.ContainsFunc(items, func(item TodoItem) bool { return item.ID == row.item.ID }) && row.exiting.IsZero() {
			row.exiting = ctx.Now()
		}
	}
	order := []string{}
	for _, item := range items {
		row := state.rows[item.ID]
		if row == nil {
			row = &todoRowState{enter: !initial}
			state.rows[item.ID] = row
		}
		row.item, row.exiting = item, time.Time{}
		order = append(order, item.ID)
	}
	for _, id := range state.order {
		row := state.rows[id]
		if row == nil || row.exiting.IsZero() {
			continue
		}
		if ctx.Preferences().ReduceMotion || ctx.Now().Sub(row.exiting) >= 500*time.Millisecond {
			delete(state.rows, id)
		} else {
			order = append(order, id)
		}
	}
	state.order = order
	countChanged := state.count != len(items)
	state.count = len(items)
	root := n.Column(ctx.Key(state)).FillWidth().MinWidth(0).Clip().Radius(Radius2XL).Border(1, t.Tokens.Color("edge")).Role(n.RoleRegion).Label(o.Label)
	root.Children(func() {
		var disclosure n.Element
		header := t.ButtonBase(ctx, false).FillWidth().Height(44).PaddingX(14).Gap(10).Radius(Radius2XL).Label(fmt.Sprintf("%s %d of %d tasks completed", o.Title, complete, len(items))).Expanded(open)
		t.focus(header, false)
		header.Children(func() {
			t.todoHeaderIcon(ctx, all)
			n.Box(ctx).MinWidth(0).Grow(1).Children(func() {
				if o.TitleContent != nil {
					o.TitleContent(ctx)
				} else {
					n.Text(ctx, o.Title).SingleLine().FontSize(t.UIFontSize).FontWeight(500).TextColor(t.Tokens.Color("foreground")).Role(n.RoleHeading).Level(3)
				}
			})
			color := t.Tokens.Color("muted-foreground")
			if all {
				color = t.Tokens.Color("emerald-600")
				if t.Tokens.Dark {
					color = t.Tokens.Color("emerald-400")
				}
			}
			n.Row(ctx).Shrink(0).FontFeatures("tnum").FontSize(t.CaptionFontSize()).FontWeight(500).TextColor(color).Label(fmt.Sprintf("%d of %d tasks completed", complete, len(items))).Children(func() {
				t.ActionSwapTextContent(ctx.Key("count"), ActionSwapOptions{Value: fmt.Sprint(complete), Content: SwapContent{Text: fmt.Sprint(complete)}, Animation: SwapRoll, FontSize: t.UIFontSize - 2})
				n.Text(ctx, fmt.Sprintf("/%d", len(items))).AccessHidden(true)
			})
			angle := float32(0)
			if open {
				angle = 180
			}
			icon := n.Icon(ctx, icons.Get("ChevronDownIcon", false)).Size(14, 14).TextColor(t.Tokens.Color("faint-foreground")).AccessHidden(true)
			icon.Rotate(icon.AnimateTo("angle", angle, swapSpring()))
		})
		if header.Clicked() {
			setOpen(!open)
		}
		disclosure = t.AgentDisclosure(ctx, &state.disclosure, open, func() {
			n.Scroll(ctx).Column().TrackScroll(&state.scroll).Scrollbars(ctx.Preferences().ScrollbarMode != n.ScrollbarDefault).FillWidth().MaxHeight(o.MaxHeight).Padding(0, 8, 8, 8).Children(func() {
				n.Column(ctx).FillWidth().Role(n.RoleList).Children(func() {
					if len(items) == 0 {
						n.Text(ctx, o.EmptyLabel).Padding(8, 6).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground"))
					}
					for _, id := range order {
						t.todoRow(ctx.Key(id), state.rows[id], o)
					}
				})
			})
		})
		header.Controls(disclosure)
	})
	if countChanged && len(items) > 0 {
		state.scroll.ScrollTo(0, math.MaxFloat32, n.Smooth)
	}
	return root
}

func (t *Theme) todoRow(ctx *n.Context, state *todoRowState, o TodoListOptions) {
	item := state.item
	status := item.Status
	if status == "" {
		status = TodoPending
	}
	labels := map[TodoItemStatus]string{TodoPending: "Pending", TodoInProgress: "In progress", TodoCompleted: "Completed", TodoCancelled: "Cancelled"}
	for status, label := range o.StatusLabels {
		labels[status] = label
	}
	leaving := !state.exiting.IsZero()
	row := n.Row(ctx).FillWidth().MinHeight(36).Gap(10).Padding(4, 6).Radius(RadiusXL).AlignItems(n.Center).Role(n.RoleListItem).Label(labels[status] + ": " + item.Title)
	if leaving {
		row.Absolute().Top(state.lastY).Left(0).Right(0).IgnoreInput(true).AccessHidden(true)
	}
	if !state.initialized {
		if state.enter && !ctx.Preferences().ReduceMotion {
			row.Jump("alpha", 0)
			row.Jump("y", 6)
		}
		state.initialized = true
	}
	alpha, y := float32(1), float32(0)
	if leaving {
		alpha, y = 0, -3
		ctx.AnimationFrame()
	}
	row.Opacity(row.AnimateTo("alpha", alpha, n.Animation{Duration: 180 * time.Millisecond, Ease: n.CubicBezier(.16, 1, .3, 1)}))
	layout := n.Animation{Spring: n.SpringOptions{Stiffness: 360, Damping: 32, Mass: .6}}
	if !ctx.Preferences().ReduceMotion {
		if !leaving {
			bounds := row.LayoutBounds()
			if bounds.H > 0 {
				if !state.hasY {
					row.Jump("layout-y", bounds.Y)
					state.hasY = true
				}
				row.Translate(0, row.AnimateTo("layout-y", bounds.Y, layout)-bounds.Y)
				state.lastY = bounds.Y
			}
		}
		row.Translate(0, row.AnimateTo("y", y, layout))
	}
	row.Children(func() {
		t.todoStatusIcon(ctx, status, item.Progress)
		color := t.Tokens.Color("faint-foreground")
		if status == TodoInProgress {
			color = t.Tokens.Color("foreground")
		}
		n.Box(ctx).Grow(1).MinWidth(0).TextColor(color).Children(func() {
			label := n.Box(ctx).AlignSelf(n.Start).MaxWidthPercent(100).Children(func() {
				if item.TitleContent != nil {
					item.TitleContent(ctx)
				} else {
					n.Text(ctx, item.Title).SingleLine().FontSize(t.UIFontSize).FixedLineHeight(20)
				}
			})
			complete := float32(0)
			if status == TodoCompleted {
				complete = 1
			}
			strike := label.AnimateTo("strike", complete, n.Animation{Duration: 280 * time.Millisecond, Delay: 60 * time.Millisecond, Ease: n.CubicBezier(.16, 1, .3, 1)})
			label.Children(func() {
				n.Box(ctx).Absolute().Left(0).Right(0).TopPercent(50).Height(1).Background(color).Opacity(strike).Scale(strike, 1).TransformOrigin(0, .5).IgnoreInput(true).AccessHidden(true)
			})
		})
		if item.Detail != "" || item.DetailContent != nil {
			n.Box(ctx).Shrink(0).TextColor(t.Tokens.Color("faint-foreground")).FontSize(t.UIFontSize).Children(func() {
				if item.DetailContent != nil {
					item.DetailContent(ctx)
				} else {
					n.Text(ctx, item.Detail)
				}
			})
		}
	})
}

func (t *Theme) todoStatusIcon(ctx *n.Context, status TodoItemStatus, progress *float32) n.Element {
	e := n.Box(ctx).Size(20, 20).MarginX(2).Shrink(0).AccessHidden(true)
	color := t.Tokens.Color("muted-foreground")
	if status == TodoInProgress {
		color = t.Tokens.Color("foreground")
	}
	if status == TodoCancelled {
		color = n.Oklch(.586, .253, 17.585)
		if t.Tokens.Dark {
			color = n.Oklch(.712, .194, 13.428)
		}
	}
	fill, arc, check, cancel := float32(0), float32(0), float32(0), float32(0)
	if status == TodoCompleted {
		fill, check = .06, 1
	}
	if status == TodoCancelled {
		cancel = 1
	}
	if status == TodoInProgress {
		arc = .68
		if progress != nil {
			arc = max(0, min(100, *progress)) / 100
		}
	}
	first := n.Local(e, "initial", func() bool { return false })
	if !*first {
		e.Jump("fill", fill)
		e.Jump("arc", arc)
		e.Jump("check", check)
		e.Jump("cancel", cancel)
		*first = true
	}
	fill = e.AnimateTo("fill", fill, n.Animation{Duration: 180 * time.Millisecond, Ease: n.CubicBezier(.16, 1, .3, 1)})
	arc = e.AnimateTo("arc", arc, n.Animation{Spring: n.SpringOptions{Stiffness: 360, Damping: 32, Mass: .6}})
	check = e.AnimateTo("check", check, n.Animation{Duration: 240 * time.Millisecond, Ease: n.CubicBezier(.16, 1, .3, 1)})
	cancel = e.AnimateTo("cancel", cancel, n.Animation{Duration: 200 * time.Millisecond, Ease: n.CubicBezier(.16, 1, .3, 1)})
	var born *time.Time
	if status == TodoInProgress && progress == nil && !ctx.Preferences().ReduceMotion {
		born = n.Local(e, "spin", func() time.Time { return ctx.Now() })
	}
	e.Draw(func(p *n.Painter, r n.Rect) {
		// The indeterminate arc turns in paint, without rebuilding the view.
		angle := float32(-90)
		if born != nil {
			angle = float32(p.Now().Sub(*born)%(1100*time.Millisecond)) / float32(1100*time.Millisecond) * 360
			p.AnimationFrameRate(60)
		}
		s := r.W / 24
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		circle := new(n.Path).Circle(cx, cy, 9*s).Cap(n.RoundCap)
		p.FillPath(circle, color.Alpha(fill))
		base := color
		if status == TodoInProgress {
			base = base.Alpha(.2)
		}
		if status == TodoPending {
			circle.Dash(0, 2*s, 3*s)
		}
		p.StrokePath(circle, 1.5*s, base)
		if arc > 0 {
			path := new(n.Path).Circle(cx, cy, 9*s).Cap(n.RoundCap).Trim(0, arc)
			p.Transform(n.Rotation(angle), cx, cy, func() { p.StrokePath(path, 2*s, color) })
		}
		if check > 0 {
			path := new(n.Path).MoveTo(r.X+7.5*s, r.Y+12.25*s).LineTo(r.X+10.5*s, r.Y+15.25*s).LineTo(r.X+16.75*s, r.Y+8.75*s).Cap(n.RoundCap).Join(n.RoundJoin).Trim(0, check)
			p.StrokePath(path, 2*s, color.Alpha(check))
		}
		if cancel > 0 {
			path := new(n.Path).MoveTo(r.X+8.5*s, r.Y+8.5*s).LineTo(r.X+15.5*s, r.Y+15.5*s).MoveTo(r.X+15.5*s, r.Y+8.5*s).LineTo(r.X+8.5*s, r.Y+15.5*s).Cap(n.RoundCap).Trim(0, cancel)
			p.StrokePath(path, 2*s, color.Alpha(cancel))
		}
	})
	return e
}

func (t *Theme) todoHeaderIcon(ctx *n.Context, complete bool) {
	root := n.Box(ctx).Size(24, 24).Shrink(0).AccessHidden(true)
	target := float32(0)
	if complete {
		target = 1
	}
	first := n.Local(root, "initial", func() bool { return false })
	if !*first {
		root.Jump("complete", target)
		root.Jump("check", target)
		*first = true
	}
	amount := root.AnimateTo("complete", target, swapSpring())
	check := root.AnimateTo("check", target, n.Animation{Duration: 240 * time.Millisecond, Ease: n.CubicBezier(.16, 1, .3, 1)})
	root.Children(func() {
		n.Box(ctx).Absolute().Size(24, 24).Center().Opacity(1-amount).Scale(1-.28*amount, 1-.28*amount).Children(func() {
			n.Icon(ctx, icons.Get("ListViewIcon", false)).Size(16, 16).TextColor(t.Tokens.Color("muted-foreground"))
		})
		n.Box(ctx).Absolute().Size(24, 24).Center().Opacity(amount).Scale(.8+.2*amount, .8+.2*amount).Children(func() {
			n.Box(ctx).Size(22, 22).Draw(func(p *n.Painter, r n.Rect) {
				s := r.W / 24
				circle := new(n.Path).Circle(r.X+r.W/2, r.Y+r.H/2, 9*s)
				p.FillPath(circle, n.Oklch(.696, .17, 162.48))
				path := new(n.Path).MoveTo(r.X+7.5*s, r.Y+12.25*s).LineTo(r.X+10.5*s, r.Y+15.25*s).LineTo(r.X+16.75*s, r.Y+8.75*s).Cap(n.RoundCap).Join(n.RoundJoin).Trim(0, check)
				p.StrokePath(path, 2.25*s, n.RGB(255, 255, 255))
			})
		})
	})
}
