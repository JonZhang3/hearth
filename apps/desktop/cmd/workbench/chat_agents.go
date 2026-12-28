package main

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func (d *desktop) openChatAgent(worktree string, a c.ChatAgent) {
	d.openAgentsTab(worktree, a.ParentThreadID, a.ID, a.Title, "")
}

// openAgentsTab presents one Chat's Agents in its single Tab: the Agent, or
// with no Agent, the list scrolled to the status group.
func (d *desktop) openAgentsTab(worktree, parent, agent, title, group string) {
	if agent == "" {
		title = d.tr.ChatAgentsTitle()
		if d.chat.agentListFocus == nil {
			d.chat.agentListFocus = map[string]string{}
		}
		d.chat.agentListFocus[parent] = group
	}
	d.changeChatView(worktree, func(s *c.ChatView) (*c.ChatView, error) {
		for _, item := range s.Tabs {
			if t, ok := item.(*c.SubagentTab); ok && t.ParentThreadID == parent {
				t.AgentID, t.Title = agent, title
				if !slices.Contains(s.Sidebar.TabIDs, t.ID) {
					return core.MoveViewTab(s, t.ID, core.ViewTabMoveTarget{Kind: "sidebar"})
				}
				return core.ActivateViewTab(s, t.ID)
			}
		}
		tab := &c.SubagentTab{ViewTabBase: c.ViewTabBase{ID: uuid.NewString(), Kind: "subagent", Title: title, Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}, WorktreeID: worktree, ParentThreadID: parent, AgentID: agent}
		return core.InsertViewSidebarTab(s, tab)
	})
}

// agentGroupOrder puts the Agents that need attention first.
var agentGroupOrder = []string{"waiting", "running", "failed", "completed", "canceled"}

func agentGroupKey(status string) string {
	switch status {
	case "waiting", "failed":
		return status
	case "running", "pending":
		return "running"
	case "completed", "idle":
		return "completed"
	}
	return "canceled"
}

type agentGroup struct {
	key    string
	agents []c.ChatAgent
}

func groupAgents(agents []c.ChatAgent) []agentGroup {
	var groups []agentGroup
	for _, key := range agentGroupOrder {
		g := agentGroup{key: key}
		for _, a := range agents {
			if agentGroupKey(a.Status) == key {
				g.agents = append(g.agents, a)
			}
		}
		if len(g.agents) > 0 {
			groups = append(groups, g)
		}
	}
	return groups
}

func (d *desktop) agentGroupLabel(key string, count int) string {
	switch key {
	case "waiting":
		return d.tr.ChatAgentsGroupWaiting(count)
	case "running":
		return d.tr.ChatAgentsGroupRunning(count)
	case "failed":
		return d.tr.ChatAgentsGroupFailed(count)
	case "completed":
		return d.tr.ChatAgentsGroupCompleted(count)
	}
	return d.tr.ChatAgentsGroupCanceled(count)
}

// agentDepths indents nested Agents by their parent links within the list.
func agentDepths(agents []c.ChatAgent) map[string]int {
	parents := map[string]string{}
	for _, a := range agents {
		if a.ParentAgentID != nil {
			parents[a.ID] = *a.ParentAgentID
		}
	}
	depths := map[string]int{}
	for _, a := range agents {
		depth, seen := 0, map[string]bool{}
		for id := parents[a.ID]; id != "" && !seen[id] && depth < 8; id = parents[id] {
			seen[id] = true
			depth++
		}
		depths[a.ID] = depth
	}
	return depths
}

func agentTitle(a c.ChatAgent) string {
	if a.Description != "" {
		return a.Description
	}
	return a.Title
}

func joinAgentMeta(parts ...string) string {
	out := ""
	for _, part := range parts {
		if part == "" {
			continue
		}
		if out != "" {
			out += " · "
		}
		out += part
	}
	return out
}

// chatAgentGroups shows a Chat's Agents in Chat Info, one row per status.
func (d *desktop) chatAgentGroups(ctx *n.Context, worktree, parent string, agents []c.ChatAgent) {
	t := d.theme
	muted := t.Tokens.Color("muted-foreground")
	for _, g := range groupAgents(agents) {
		label := d.agentGroupLabel(g.key, len(g.agents))
		seeds := make([]string, len(g.agents))
		for i, a := range g.agents {
			seeds[i] = u.AgentAvatarSeed(a.ParentThreadID, a.ID)
		}
		row := t.Button(ctx.Key("agents-"+g.key), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Children: func() {
			t.AgentAvatarStack(ctx, seeds, 18)
			if extra := len(g.agents) - 3; extra > 0 {
				n.Text(ctx, "+"+strconv.Itoa(extra)).SingleLine().Shrink(0).FontSize(t.CaptionFontSize()).FontFeatures("tnum").TextColor(muted)
			}
			n.Text(ctx, label).SingleLine().Grow(1).MinWidth(0).FontFeatures("tnum")
		}}).FillWidth().Height(chatDetailsRowHeight).Radius(u.RadiusLG).Justify(n.Start).FontWeight(400)
		if row.Clicked() {
			d.openAgentsTab(worktree, parent, "", "", g.key)
		}
	}
}

type agentRowOptions struct {
	prefix   string // what the Turn did with the Agent
	depth    int
	status   bool // show the status, which a status group already shows
	readOnly bool // a historical record that cannot open or control the Agent
}

// An Agent's row starts with its avatar; what belongs to it lines up with the
// title after that.
const (
	agentRowAvatar float32 = 22
	agentRowGap    float32 = 8
)

func agentRowInset(depth int) float32 { return 8 + float32(depth)*14 }

// agentRow opens an Agent; a managed Agent also offers its actions on hover.
// The whole row is the button. Its menu button is a separate target inside
// it, so opening the menu never opens the Agent.
func (d *desktop) agentRow(ctx *n.Context, worktree string, a c.ChatAgent, o agentRowOptions) {
	t := d.theme
	muted := t.Tokens.Color("muted-foreground")
	status := ""
	if o.status {
		status = d.agentStatusLabel(a.Status)
		if a.Request != nil {
			status = d.tr.NavigationAgentActivityWaitingInput()
			if a.Request.Kind == "approval" {
				status = d.tr.NavigationAgentActivityWaitingPermission()
			}
		}
	}
	meta := joinAgentMeta(a.Subtitle, status, a.Progress)
	row := n.Row(ctx.Key(a.ID)).FillWidth().MinHeight(44).Padding(6, 4, 6, agentRowInset(o.depth)).Gap(agentRowGap).AlignItems(n.Center)
	if !o.readOnly && d.chatPressableRow(row, agentTitle(a)) {
		d.openChatAgent(worktree, a)
	}
	row.Children(func() {
		t.AgentAvatar(ctx, u.AgentAvatarSeed(a.ParentThreadID, a.ID), agentRowAvatar, a.Status)
		n.Column(ctx).Grow(1).MinWidth(0).Children(func() {
			n.Row(ctx).FillWidth().Gap(6).Children(func() {
				if o.prefix != "" {
					n.Text(ctx, o.prefix).SingleLine().Shrink(0).TextColor(muted)
				}
				n.Text(ctx, a.Title).SingleLine().Grow(1).MinWidth(0)
			})
			if meta != "" {
				n.Text(ctx, meta).SingleLine().FillWidth().FontSize(t.CaptionFontSize()).TextColor(muted)
			}
		})
		if o.readOnly {
			return
		}
		// A click leaves the focus on the row, so only focus from the keyboard
		// shows these without hover.
		shown := !ctx.Preferences().Hover() || row.Hovered() || row.FocusVisible()
		arrow := n.Icon(ctx, icons.Get("ArrowRight01Icon", false)).Size(14, 14).Shrink(0).AccessHidden(true).TextColor(t.Tokens.Color("icon"))
		if a.Kind == "managed" {
			shown = d.agentMenu(ctx, a, shown, nil)
		}
		if !shown {
			arrow.Opacity(0)
		}
	})
}

// agentConfirmation asks before an action that ends the parent's control.
type agentConfirmation struct {
	dialog u.DialogState
	open   bool
	action string
}

// agentMenu offers a managed Agent's actions; after leaves its open view. A
// row shows the button on hover but keeps building it, so an open menu or
// confirmation survives the pointer leaving the row. It reports whether the
// button shows, as it also does for its open menu and for keyboard focus.
func (d *desktop) agentMenu(ctx *n.Context, a c.ChatAgent, shown bool, after func()) bool {
	t, tr := d.theme, d.tr
	anchor := n.Box(ctx.Key("actions")).Shrink(0)
	menu := n.Local(anchor, "menu", func() u.ContextMenuState { return u.ContextMenuState{AlignEnd: true} })
	confirm := n.Local(anchor, "confirm", func() agentConfirmation { return agentConfirmation{} })
	busy := d.chat.agentBusy[a.ID]
	anchor.Children(func() {
		more := t.Button(ctx.Key("more"), u.ButtonOptions{Label: tr.ChatAgentsActions(), Variant: u.ButtonGhost, Size: "icon-sm", Popup: n.PopupMenu, Expanded: menu.Open, Disabled: busy, Children: func() {
			n.Icon(ctx, icons.Get("MoreHorizontalIcon", false)).Size(16, 16).AccessHidden(true)
		}})
		shown = shown || menu.Open || more.FocusVisible()
		if !shown {
			more.Opacity(0)
		}
		action := t.ContextMenuDynamic(ctx, menu, more, func(bool) []u.ContextMenuAction {
			// The child stays the parent's: its detail is read-only, and
			// taking it over to talk to it is what Detach does.
			var actions []u.ContextMenuAction
			if a.Status == "running" || a.Status == "pending" || a.Status == "waiting" {
				actions = append(actions, u.ContextMenuAction{ID: "cancel", Label: tr.ChatAgentsCancel(), Icon: "StopIcon", Destructive: true})
			}
			return append(actions,
				u.ContextMenuAction{ID: "detach", Label: tr.ChatAgentsDetach(), Icon: "Unlink02Icon"},
				u.ContextMenuAction{ID: "archive", Label: tr.ChatAgentsArchive(), Icon: "Archive02Icon"})
		})
		switch action {
		case "cancel":
			d.agentAction(a, "cancel", nil)
		case "detach", "archive":
			confirm.action, confirm.open = action, true
		}
	})
	if confirm.action == "" {
		return shown
	}
	running := a.Status == "running" || a.Status == "pending" || a.Status == "waiting"
	options := u.AlertDialogOptions{Title: tr.ChatAgentsDetachTitle(), Description: tr.ChatAgentsDetachDescription(a.Title)}
	label, variant := tr.ChatAgentsDetach(), u.ButtonDefault
	if confirm.action == "archive" {
		label, variant = tr.ChatAgentsArchive(), u.ButtonDestructive
		options.Title, options.Description = tr.ChatAgentsArchiveTitle(), tr.ChatAgentsArchiveDescription(a.Title)
		if running {
			options.Title, options.Description = tr.ChatAgentsArchiveRunningTitle(), tr.ChatAgentsArchiveRunningDescription(a.Title)
		}
	}
	t.AlertDialogContent(ctx.Key("confirm"), &confirm.dialog, &confirm.open, options, func(n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() {
			t.AlertDialogTitle(ctx, options.Title)
			t.AlertDialogDescription(ctx, options.Description)
		})
		t.AlertDialogFooter(ctx, options).Children(func() {
			t.AlertDialogCancel(ctx, &confirm.open, options, u.ButtonOptions{Label: tr.CommonCancel()})
			if t.AlertDialogAction(ctx, &confirm.open, options, u.ButtonOptions{Label: label, Variant: variant, Disabled: busy}, false).Clicked() {
				d.agentAction(a, confirm.action, after)
			}
		})
	})
	return shown
}

func (d *desktop) agentAction(a c.ChatAgent, action string, after func()) {
	if d.chat.agentBusy == nil {
		d.chat.agentBusy = map[string]bool{}
	}
	d.chat.agentBusy[a.ID] = true
	go func() {
		err := d.client.Request(context.Background(), "chat.agents.action", map[string]string{"parentThreadId": a.ParentThreadID, "threadId": a.ID, "action": action}, nil)
		mygo.RunOnMain(func() {
			delete(d.chat.agentBusy, a.ID)
			if err != nil {
				d.showChatError(d.tr.ErrorTitlesAgentAction(), err)
			} else if action != "cancel" && after != nil {
				after()
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}

// agentListRow is a status heading or one Agent in the Agents list.
type agentListRow struct {
	group string
	agent *c.ChatAgent
	depth int
}

// agentContent presents the Agents list or one Agent. Going deeper slides the
// new page in from the right; going back brings it in from the left.
func (d *desktop) agentContent(ctx *n.Context, tab *c.SubagentTab) {
	t := d.theme
	frame := n.Column(ctx.Key("agent-screen:" + tab.ID)).Fill().MinHeight(0).Clip()
	type agentMotion struct {
		path   []string // the pages that lead to the one shown, the list first
		offset float32
	}
	motion := n.Local(frame, "agent-motion", func() agentMotion {
		if tab.AgentID == "" {
			return agentMotion{path: []string{""}}
		}
		return agentMotion{path: []string{"", tab.AgentID}}
	})
	if current := motion.path[len(motion.path)-1]; tab.AgentID != current {
		motion.offset = 24
		if back := slices.Index(motion.path, tab.AgentID); back >= 0 {
			motion.path, motion.offset = motion.path[:back+1], -motion.offset
		} else {
			motion.path = append(motion.path, tab.AgentID)
		}
		frame.Jump("agent-progress", 0)
	}
	animation := t.Tokens.Animation("motion-slow", "easing-emphasized")
	if ctx.Preferences().ReduceMotion {
		animation = n.Animation{Duration: -1}
	}
	progress := frame.AnimateTo("agent-progress", 1, animation)
	frame.Children(func() {
		page := n.Column(ctx.Key("agent-page:"+tab.AgentID)).Fill().MinHeight(0).Translate(motion.offset*(1-progress), 0).Opacity(.3 + .7*progress)
		page.Children(func() {
			if tab.AgentID == "" {
				d.agentList(ctx, tab)
				return
			}
			d.agentDetail(ctx, tab)
		})
	})
}

func (d *desktop) agentList(ctx *n.Context, tab *c.SubagentTab) {
	t := d.theme
	parent := d.chat.views[tab.ParentThreadID]
	if parent == nil {
		parent = &chatView{worktreeID: tab.WorktreeID}
		d.chat.views[tab.ParentThreadID] = parent
		d.loadChat(tab.ParentThreadID, parent)
	}
	n.Column(ctx.Key(tab.ID)).Fill().MinHeight(0).Children(func() {
		if parent.snapshot == nil {
			n.Column(ctx).Fill().Center().Children(func() {
				if parent.loadFailed && !parent.loading {
					if t.Button(ctx, u.ButtonOptions{Label: d.tr.ProviderHistoryRetry(), Variant: u.ButtonGhost}).Clicked() {
						d.loadChat(tab.ParentThreadID, parent)
					}
					return
				}
				t.Spinner(ctx, d.tr.ChatLoading())
			})
			return
		}
		agents := parent.snapshot.Agents
		if len(agents) == 0 {
			n.Column(ctx).Fill().Center().Padding(24).Children(func() {
				n.Text(ctx, d.tr.ChatAgentsNoDetails()).TextAlign(n.Center).TextColor(t.Tokens.Color("muted-foreground"))
			})
			return
		}
		depths := agentDepths(agents)
		var rows []agentListRow
		focus := -1
		for _, g := range groupAgents(agents) {
			if g.key == d.chat.agentListFocus[tab.ParentThreadID] {
				focus = len(rows)
			}
			rows = append(rows, agentListRow{group: g.key})
			for i := range g.agents {
				rows = append(rows, agentListRow{group: g.key, agent: &g.agents[i], depth: depths[g.agents[i].ID]})
			}
		}
		const listWidth, listGutter = 640, 12
		list := n.List(ctx.Key("agents"), &parent.agentsListState, len(rows)).Fill().PaddingY(6).ItemKey(func(i int) any {
			if rows[i].agent == nil {
				return "group:" + rows[i].group
			}
			return rows[i].agent.ID
		})
		if focus >= 0 {
			delete(d.chat.agentListFocus, tab.ParentThreadID)
			parent.agentsListState.ScrollTo(focus, n.Start)
		}
		list.Rows(func(row n.ListRow) {
			r := rows[row.Index]
			n.Column(row.Context).FillWidth().AlignItems(n.Center).Children(func() {
				n.Column(row.Context).FillWidth().MaxWidth(listWidth).PaddingX(listGutter).Children(func() {
					if r.agent == nil {
						count := 0
						for _, a := range agents {
							if agentGroupKey(a.Status) == r.group {
								count++
							}
						}
						n.Text(row.Context, d.agentGroupLabel(r.group, count)).Padding(12, 8, 4, 8).FontSize(t.CaptionFontSize()).FontFeatures("tnum").
							TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleHeading)
						return
					}
					d.agentRow(row.Context, tab.WorktreeID, *r.agent, agentRowOptions{depth: r.depth})
				})
			})
		})
	})
}

// agentRow holds one entry of a child transcript in Runtime cursor order.
type agentRow struct {
	id       string
	ordinal  int
	message  *c.ChatMessage
	activity *c.ChatActivity
}

// Match the Runtime cursor ordering, including ties between messages and activities.
func compareAgentRows(a, b agentRow) int {
	if order := cmp.Compare(a.ordinal, b.ordinal); order != 0 {
		return order
	}
	return cmp.Compare(a.id, b.id)
}

type agentPane struct {
	subscription   string
	cancel         context.CancelFunc
	tab            c.SubagentTab
	detail         *c.ChatAgentDetail
	rows           []agentRow
	older          string
	view           *chatView
	loading, again bool
	failure        error
}

func (d *desktop) refreshAgentPane(p *agentPane) {
	if p.loading {
		p.again = true
		return
	}
	p.loading = true
	cursor := p.older
	p.older = ""
	params := map[string]string{"parentThreadId": p.tab.ParentThreadID, "agentId": p.tab.AgentID}
	if cursor != "" {
		params["direction"] = "before"
		params["cursor"] = cursor
	}
	key := agentPaneKey(&p.tab)
	go func() {
		var v c.ChatAgentDetail
		err := d.client.Request(context.Background(), "chat.agents.read", params, &v)
		var rows []agentRow
		for i := range v.Messages {
			m := &v.Messages[i]
			rows = append(rows, agentRow{id: "m" + m.ID, ordinal: m.Ordinal, message: m})
		}
		for i := range v.Activities {
			a := &v.Activities[i]
			rows = append(rows, agentRow{id: "a" + a.ID, ordinal: a.Ordinal, activity: a})
		}
		slices.SortFunc(rows, compareAgentRows)
		mygo.RunOnMain(func() {
			if d.chat.agentPanes[key] != p {
				return
			}
			p.loading = false
			p.failure = err
			if err == nil {
				p.applyPage(&v, rows, cursor != "")
			} else {
				d.showChatError(d.tr.ErrorTitlesLoadAgent(), err)
			}
			if p.again {
				p.again = false
				d.refreshAgentPane(p)
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}

// Keep one contiguous loaded range so Load Older can always reach every row.
func (p *agentPane) applyPage(v *c.ChatAgentDetail, rows []agentRow, older bool) {
	if v.Agent.DetailMode == "provider-summary" {
		p.detail, p.rows = v, rows
		p.present()
		return
	}
	if p.detail != nil && older {
		rows = append(rows, p.rows...)
		v.Page.EndCursor, v.Page.HasNewer = p.detail.Page.EndCursor, p.detail.Page.HasNewer
	} else if p.detail != nil && len(rows) > 0 {
		// The runtime orders by (ordinal, id); only a shared row proves overlap.
		pos, overlaps := slices.BinarySearchFunc(p.rows, rows[0], compareAgentRows)
		if overlaps && pos > 0 {
			rows = append(slices.Clone(p.rows[:pos]), rows...)
			v.Page.StartCursor, v.Page.HasOlder = p.detail.Page.StartCursor, p.detail.Page.HasOlder
		}
	}
	p.detail, p.rows = v, rows
	p.present()
}

// present gives the Chat timeline a read-only transcript of the loaded rows,
// so a child's work reads as its parent's does.
func (p *agentPane) present() {
	a := p.detail.Agent
	status := "idle"
	if a.Status == "running" || a.Status == "pending" || a.Status == "waiting" {
		status = "running"
	}
	worktree := a.WorktreeID
	if worktree == "" {
		worktree = p.tab.WorktreeID
	}
	snapshot := &c.ChatThreadSnapshot{
		Thread:           c.ChatThread{ID: "agent:" + p.tab.ParentThreadID + ":" + a.ID, WorktreeID: worktree, Title: a.Title, Status: status},
		Execution:        c.ChatExecutionHostHistory,
		Messages:         []c.ChatMessage{},
		Activities:       []c.ChatActivity{},
		Agents:           p.detail.Children,
		SnapshotSequence: p.detail.SnapshotSequence,
	}
	for _, row := range p.rows {
		if row.message != nil {
			snapshot.Messages = append(snapshot.Messages, *row.message)
		} else {
			snapshot.Activities = append(snapshot.Activities, *row.activity)
		}
	}
	if p.view == nil {
		p.view = &chatView{agentTranscript: true, composerGutter: 12}
	}
	p.view.worktreeID = worktree
	p.view.snapshot = snapshot
}

func agentPaneKey(tab *c.SubagentTab) string { return tab.ID + "/" + tab.AgentID }

func (d *desktop) agentDetail(ctx *n.Context, tab *c.SubagentTab) {
	if d.chat.agentPanes == nil {
		d.chat.agentPanes = map[string]*agentPane{}
	}
	key := agentPaneKey(tab)
	p := d.chat.agentPanes[key]
	if p == nil {
		p = &agentPane{tab: *tab, subscription: uuid.NewString()}
		d.chat.agentPanes[key] = p
		d.startAgentWatch(p)
	}
	t, tr := d.theme, d.tr
	muted := t.Tokens.Color("muted-foreground")
	n.Column(ctx).Key(key).Fill().MinHeight(0).OnUnmount(func() {
		if d.chat.agentPanes[key] == p {
			p.cancel()
			delete(d.chat.agentPanes, key)
		}
	}).Children(func() {
		header := n.Row(ctx).FillWidth().AlignItems(n.Center).Padding(8, 8, 8, 4).Gap(8)
		header.Children(func() {
			label := tr.ChatAgentsAll()
			if p.detail != nil && p.detail.ParentAgent != nil {
				label = tr.ChatAgentsBackToParent()
			}
			back := t.Button(ctx.Key("back"), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-sm", Children: func() {
				n.Icon(ctx, icons.Get("ArrowLeft01Icon", false)).Size(16, 16).AccessHidden(true)
			}})
			t.Tooltip(ctx, back, label)
			if back.Clicked() {
				if p.detail != nil && p.detail.ParentAgent != nil {
					d.openChatAgent(tab.WorktreeID, *p.detail.ParentAgent)
				} else {
					d.openAgentsTab(tab.WorktreeID, tab.ParentThreadID, "", "", "")
				}
			}
			if p.detail == nil {
				n.Text(ctx, tab.Title).Grow(1).MinWidth(0).SingleLine()
				return
			}
			a := p.detail.Agent
			t.AgentAvatar(ctx, u.AgentAvatarSeed(a.ParentThreadID, a.ID), 32, a.Status)
			n.Column(ctx).Grow(1).MinWidth(0).Children(func() {
				n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
					n.Text(ctx, agentTitle(a)).SingleLine().Shrink(1).MinWidth(0).FontWeight(600).Role(n.RoleHeading)
					n.Text(ctx, d.agentStatusLabel(a.Status)).SingleLine().Shrink(0).FontSize(t.CaptionFontSize()).TextColor(muted).Role(n.RoleStatus)
				})
				if a.Subtitle != "" {
					n.Text(ctx, a.Subtitle).SingleLine().FillWidth().FontSize(t.CaptionFontSize()).TextColor(muted)
				}
			})
			if a.Kind == "managed" {
				d.agentMenu(ctx, a, true, func() { d.openAgentsTab(tab.WorktreeID, tab.ParentThreadID, "", "", "") })
			}
		})
		t.Separator(ctx, false, true)
		if p.detail == nil {
			n.Column(ctx).Fill().Center().Children(func() {
				if p.failure != nil {
					if t.Button(ctx, u.ButtonOptions{Label: tr.ProviderHistoryRetry(), Variant: u.ButtonGhost}).Clicked() {
						d.refreshAgentPane(p)
					}
					return
				}
				t.Spinner(ctx, tr.ChatAgentsLoadingDetails())
			})
			return
		}
		if children := p.detail.Children; len(children) > 0 {
			n.Column(ctx).FillWidth().Padding(4, 8).Children(func() {
				for _, child := range children {
					d.agentRow(ctx, tab.WorktreeID, child, agentRowOptions{status: true})
				}
			})
			t.Separator(ctx, false, true)
		}
		if p.detail.Page.HasOlder && p.detail.Page.StartCursor != nil {
			if t.Button(ctx, u.ButtonOptions{Label: tr.ChatAgentsLoadOlder(), Disabled: p.loading, Variant: u.ButtonGhost}).FillWidth().Clicked() {
				p.older = *p.detail.Page.StartCursor
				d.refreshAgentPane(p)
			}
		}
		if len(p.rows) == 0 {
			message := tr.ChatAgentsNoDetails()
			if p.detail.Agent.DetailMode == "provider-summary" {
				message = tr.ChatAgentsSummaryOnly()
			}
			n.Column(ctx).Fill().Center().Padding(24).Gap(8).Children(func() {
				if progress := p.detail.Agent.Progress; progress != "" {
					n.Text(ctx, progress).Wrap().TextAlign(n.Center)
				}
				n.Text(ctx, message).Wrap().TextAlign(n.Center).TextColor(muted)
			})
			return
		}
		n.Box(ctx).Key("agent-transcript").FillWidth().Grow(1).MinHeight(0).Children(func() {
			d.chatTimeline(ctx, p.view, 0, 0, p.view.composerGutter)
		})
	})
}

// Subscribe before reading the first page so events during the read schedule a refresh.
func (d *desktop) startAgentWatch(p *agentPane) {
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	key := agentPaneKey(&p.tab)
	q := map[string]string{"parentThreadId": p.tab.ParentThreadID, "agentId": p.tab.AgentID, "subscriptionId": p.subscription}
	go func() {
		defer func() {
			cleanup, stop := context.WithTimeout(context.Background(), 3*time.Second)
			defer stop()
			_ = d.client.Request(cleanup, "chat.agents.unwatch", q, nil)
		}()
		ticker := time.NewTicker(45 * time.Second)
		defer ticker.Stop()
		for {
			if ctx.Err() != nil {
				return
			}
			var watching bool
			err := d.client.Request(ctx, "chat.agents.watch", q, &watching)
			mygo.RunOnMain(func() {
				if d.chat.agentPanes[key] != p {
					return
				}
				if err != nil {
					d.showChatError(d.tr.ErrorTitlesLoadAgent(), err)
				}
				d.refreshAgentPane(p)
			})
			if err == nil && !watching {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (d *desktop) agentStatusLabel(status string) string {
	switch status {
	case "running":
		return d.tr.ChatAgentsStatusRunning()
	case "pending":
		return d.tr.ChatAgentsStatusPending()
	case "waiting":
		return d.tr.ChatAgentsStatusWaiting()
	case "completed":
		return d.tr.ChatAgentsStatusCompleted()
	case "failed":
		return d.tr.ChatAgentsStatusFailed()
	case "canceled":
		return d.tr.ChatAgentsStatusCanceled()
	case "interrupted":
		return d.tr.ChatAgentsStatusInterrupted()
	default:
		return d.tr.ChatAgentsStatusIdle()
	}
}

// agentRequestActivity is the latest record of an Agent in the timeline, whose
// row is the one that shows what the Agent asks.
func agentRequestActivity(snapshot *c.ChatThreadSnapshot, agent string) string {
	for _, activity := range slices.Backward(snapshot.Activities) {
		var ids []any
		switch activity.EventType {
		case "chat.agent.execution":
			ids = []any{activity.Payload["agent"]}
		case "chat.agent.summary":
			executions, _ := activity.Payload["executions"].([]any)
			for _, execution := range executions {
				record, _ := execution.(map[string]any)
				ids = append(ids, record["agent"])
			}
		}
		if slices.ContainsFunc(ids, func(value any) bool {
			record, _ := value.(map[string]any)
			return record["id"] == agent
		}) {
			return activity.ID
		}
	}
	return ""
}

// agentRequest shows what a child asks under its row and sends the answer to
// the child's own Chat. The answers being typed belong to a view of their own,
// not to the parent's draft.
func (d *desktop) agentRequest(ctx *n.Context, parent *chatView, a c.ChatAgent, inset float32) {
	key := a.Request.ThreadID + "\x00" + a.Request.ID + "\x00" + a.Request.RequestID
	view := parent.agentRequests[a.ID]
	if view == nil || view.agentRequest != key {
		view = &chatView{agentRequest: key, worktreeID: parent.worktreeID, snapshot: &c.ChatThreadSnapshot{
			Thread:              c.ChatThread{ID: a.Request.ThreadID, Status: "running"},
			PendingInteractions: []c.ChatActivity{*a.Request},
		}}
		if parent.agentRequests == nil {
			parent.agentRequests = map[string]*chatView{}
		}
		parent.agentRequests[a.ID] = view
	}
	// An answered request stays away until the parent lists the next one.
	activity, _ := pendingChatInteraction(view)
	if activity == nil {
		return
	}
	n.Column(ctx).FillWidth().Padding(0, 4, 8, inset).Children(func() {
		d.chatInteraction(ctx, view, activity, a.Requests, true, false)
	})
}

// chatAgentActivity lists the Agents a Turn created or continued; a Turn's
// summary folds them, open while any of them still works.
func (d *desktop) chatAgentActivity(ctx *n.Context, view *chatView, activity c.ChatActivity) {
	t, tr := d.theme, d.tr
	var payload struct {
		Agent      c.ChatAgent
		Continued  bool
		Historical bool
		Executions []struct {
			Agent     c.ChatAgent
			Continued bool
		}
	}
	raw, _ := json.Marshal(activity.Payload)
	if json.Unmarshal(raw, &payload) != nil {
		return
	}
	type entry struct {
		agent     c.ChatAgent
		continued bool
	}
	var entries []entry
	summary := activity.EventType == "chat.agent.summary"
	if summary {
		for _, e := range payload.Executions {
			entries = append(entries, entry{e.Agent, e.Continued})
		}
	} else {
		entries = append(entries, entry{payload.Agent, payload.Continued})
	}
	entries = slices.DeleteFunc(entries, func(e entry) bool { return e.agent.ID == "" })
	if len(entries) == 0 || view.snapshot == nil {
		return
	}
	// The record keeps the Agent as the Turn left it; show its current state.
	agents := make([]c.ChatAgent, len(entries))
	active := false
	for i, e := range entries {
		agents[i] = e.agent
		if idx := slices.IndexFunc(view.snapshot.Agents, func(a c.ChatAgent) bool { return a.ID == e.agent.ID }); idx >= 0 {
			agents[i] = view.snapshot.Agents[idx]
		}
		active = active || agentGroupKey(agents[i].Status) == "running" || agents[i].Status == "waiting"
	}
	depths := agentDepths(agents)
	worktree := view.snapshot.Thread.WorktreeID
	rows := func() {
		for i, a := range agents {
			prefix := ""
			if !summary {
				prefix = tr.ChatAgentsCreated()
				if entries[i].continued {
					prefix = tr.ChatAgentsContinued()
				}
			}
			d.agentRow(ctx, worktree, a, agentRowOptions{prefix: prefix, depth: depths[a.ID], status: true, readOnly: payload.Historical})
			if a.Request != nil && !payload.Historical && agentRequestActivity(view.snapshot, a.ID) == activity.ID {
				d.agentRequest(ctx.Key("request:"+a.ID), view, a, agentRowInset(depths[a.ID])+agentRowAvatar+agentRowGap)
			}
		}
	}
	if !summary {
		n.Column(ctx.Key(activity.ID)).FillWidth().Children(rows)
		return
	}
	open := active
	if v, ok := view.agentListOpen[activity.ID]; ok {
		open = v
	}
	muted := t.Tokens.Color("muted-foreground")
	n.Column(ctx.Key(activity.ID)).FillWidth().Children(func() {
		label := tr.ChatAgentsTitle() + " · " + strconv.Itoa(len(agents))
		header := t.Button(ctx.Key("toggle"), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Expanded: open, Children: func() {
			icon := "ArrowRight01Icon"
			if open {
				icon = "ArrowDown01Icon"
			}
			n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).AccessHidden(true)
			n.Text(ctx, label).SingleLine().FontFeatures("tnum")
		}}).Justify(n.Start).FontWeight(400).TextColor(muted)
		if !header.Pressed() {
			header.Background(n.Transparent)
		}
		if header.Clicked() {
			if view.agentListOpen == nil {
				view.agentListOpen = map[string]bool{}
			}
			view.agentListOpen[activity.ID] = !open
			ctx.Invalidate()
		}
		if open {
			rows()
		}
	})
}
