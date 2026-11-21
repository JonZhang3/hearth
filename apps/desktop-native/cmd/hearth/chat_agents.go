package main

import (
	"cmp"
	"context"
	"slices"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func (d *desktop) openChatAgent(workspace string, a c.ChatAgent) {
	d.changeWorkspaceSession(workspace, func(s *c.WorkspaceSession) (*c.WorkspaceSession, error) {
		for _, item := range s.Tabs {
			if t, ok := item.(*c.SubagentTab); ok && t.ParentThreadID == a.ParentThreadID && t.AgentID == a.ID {
				if !slices.Contains(s.Sidebar.TabIDs, t.ID) {
					return core.MoveWorkspaceTab(s, t.ID, core.WorkspaceTabMoveTarget{Kind: "sidebar"})
				}
				return core.ActivateWorkspaceTab(s, t.ID)
			}
		}
		tab := &c.SubagentTab{WorkspaceTabBase: c.WorkspaceTabBase{ID: uuid.NewString(), Kind: "subagent", Title: a.Title, Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}, WorkspaceID: workspace, ParentThreadID: a.ParentThreadID, AgentID: a.ID}
		return core.InsertWorkspaceSidebarTab(s, tab)
	})
}

type agentRow struct {
	id      string
	ordinal int
	text    string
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
	list           n.ListState
	loading, again bool
	confirm        string
	busy           bool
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
	go func() {
		var v c.ChatAgentDetail
		err := d.client.Request(context.Background(), "chat.agents.read", params, &v)
		var rows []agentRow
		for _, m := range v.Messages {
			rows = append(rows, agentRow{"m" + m.ID, m.Ordinal, m.Content})
		}
		for _, a := range v.Activities {
			rows = append(rows, agentRow{"a" + a.ID, a.Ordinal, a.Title + " " + a.Detail})
		}
		slices.SortFunc(rows, compareAgentRows)
		mygo.RunOnMain(func() {
			if d.chat.agentPanes[p.tab.ID] != p {
				return
			}
			p.loading = false
			p.failure = err
			if err == nil {
				p.applyPage(&v, rows, cursor != "")
			} else {
				d.showChatError(err)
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
}

func (d *desktop) agentContent(ctx *n.Context, tab *c.SubagentTab) {
	if d.chat.agentPanes == nil {
		d.chat.agentPanes = map[string]*agentPane{}
	}
	p := d.chat.agentPanes[tab.ID]
	if p == nil {
		p = &agentPane{tab: *tab, subscription: uuid.NewString()}
		d.chat.agentPanes[tab.ID] = p
		d.startAgentWatch(p)
	}
	n.Column(ctx).Key(tab.ID).Fill().Padding(16).Gap(8).OnUnmount(func() {
		if d.chat.agentPanes[tab.ID] == p {
			p.cancel()
			delete(d.chat.agentPanes, tab.ID)
		}
	}).Children(func() {
		if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.ChatAgentsBackToParent(), Variant: u.ButtonGhost}).Clicked() {
			if p.detail != nil && p.detail.ParentAgent != nil {
				d.openChatAgent(tab.WorkspaceID, *p.detail.ParentAgent)
			} else {
				d.openExistingChat(tab.ParentThreadID, tab.WorkspaceID, "pinned")
			}
		}
		if p.detail == nil {
			if p.failure != nil {
				if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.ProviderHistoryRetry()}).Clicked() {
					d.refreshAgentPane(p)
				}
			} else {
				n.Text(ctx, d.tr.ChatAgentsLoadingDetails())
			}
			return
		}
		a := p.detail.Agent
		n.Text(ctx, a.Title).FontWeight(600)
		n.Text(ctx, d.tr.ChatAgentsReadOnly()+" · "+d.agentStatusLabel(a.Status)).TextColor(d.theme.Tokens.Color("muted-foreground"))
		if a.Kind == "managed" && a.ThreadID != nil {
			if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.ChatFileLinkOpen(), Variant: u.ButtonGhost}).Clicked() {
				d.openExistingChat(*a.ThreadID, a.WorkspaceID, "pinned")
			}
			d.agentActions(ctx, p, a)
		}
		if a.Description != "" {
			n.Text(ctx, a.Description).Wrap()
		}
		if a.Progress != "" {
			n.Text(ctx, a.Progress).Wrap()
		}
		for _, child := range p.detail.Children {
			if d.theme.Button(ctx, u.ButtonOptions{Label: child.Title, Variant: u.ButtonGhost}).Clicked() {
				d.openChatAgent(tab.WorkspaceID, child)
			}
		}
		if p.detail.Page.HasOlder && p.detail.Page.StartCursor != nil {
			if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.ChatAgentsLoadOlder(), Disabled: p.loading, Variant: u.ButtonGhost}).Clicked() {
				p.older = *p.detail.Page.StartCursor
				d.refreshAgentPane(p)
			}
		}
		if len(p.rows) == 0 {
			n.Text(ctx, d.tr.ChatAgentsNoDetails())
			return
		}
		n.List(ctx, &p.list, len(p.rows)).Fill().ItemKey(func(i int) any { return p.rows[i].id }).Rows(func(row n.ListRow) { n.Text(row.Context, p.rows[row.Index].text).Padding(6).Wrap() })
	})
}

func (d *desktop) agentActions(ctx *n.Context, p *agentPane, a c.ChatAgent) {
	tr := d.tr
	invoke := func(action string) {
		p.busy = true
		p.confirm = ""
		go func() {
			err := d.client.Request(context.Background(), "chat.agents.action", map[string]string{"parentThreadId": a.ParentThreadID, "threadId": a.ID, "action": action}, nil)
			mygo.RunOnMain(func() {
				p.busy = false
				if err != nil {
					d.showChatError(err)
				} else if action != "cancel" {
					d.changeWorkspaceSession(p.tab.WorkspaceID, func(s *c.WorkspaceSession) (*c.WorkspaceSession, error) {
						return core.RemoveWorkspaceTabFromSession(s, p.tab.ID)
					})
				}
				if d.window != nil {
					d.window.Invalidate()
				}
			})
		}()
	}
	button := func(label string) bool {
		return d.theme.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "sm", Disabled: p.busy}).Clicked()
	}
	if p.confirm != "" {
		message := tr.ChatAgentsDetachDescription(a.Title)
		if p.confirm == "archive" {
			message = tr.ChatAgentsArchiveDescription(a.Title)
		}
		n.Text(ctx, message).Wrap()
		n.Row(ctx).Children(func() {
			if button(tr.CommonConfirm()) {
				invoke(p.confirm)
			}
			if button(tr.CommonCancel()) {
				p.confirm = ""
			}
		})
		return
	}
	n.Row(ctx).Children(func() {
		if a.Status == "running" && button(tr.ChatAgentsCancel()) {
			invoke("cancel")
		}
		if button(tr.ChatAgentsDetach()) {
			p.confirm = "detach"
		}
		if button(tr.ChatAgentsArchive()) {
			p.confirm = "archive"
		}
	})
}

// Subscribe before reading the first page so events during the read schedule a refresh.
func (d *desktop) startAgentWatch(p *agentPane) {
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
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
				if d.chat.agentPanes[p.tab.ID] != p {
					return
				}
				if err != nil {
					d.showChatError(err)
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
