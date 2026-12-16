package main

import (
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// browserAgentStatusDelay keeps quick reads from flashing a status.
const browserAgentStatusDelay = 250 * time.Millisecond

// browserAgentStatus names a page-level Agent operation that has no element
// for the pointer to mark, such as opening or reading the page.
type browserAgentStatus struct {
	status string
	// ended is set when the operation is over. A status can end while a
	// later one covers it, as a file chooser closing during a read, so the
	// one that ends last skips it.
	shown, ended bool
	timer        *time.Timer
	// outer is the status this one interrupted, such as reading a page
	// around a wait. It shows again when this one ends.
	outer *browserAgentStatus
}

// beginBrowserAgentStatus shows status on the lease's page once the operation
// outlasts browserAgentStatusDelay. The returned func ends it.
func (d *desktop) beginBrowserAgentStatus(lease *browserAgentLease, status string) func() {
	var current *browserAgentStatus
	mygo.RunOnMain(func() {
		page := d.browser.pages[lease.key]
		if page == nil || page.agentOwner != lease.id {
			return
		}
		current = &browserAgentStatus{status: status, outer: page.agentStatus}
		page.agentStatus = current
		current.timer = time.AfterFunc(browserAgentStatusDelay, func() {
			mygo.RunOnMain(func() {
				current.shown = true
				if page.agentStatus == current && d.window != nil && d.browserActive(lease.key) {
					d.window.Invalidate()
				}
			})
		})
	})
	return func() {
		// RunOnMain runs in order, so current is set before this reads it.
		mygo.RunOnMain(func() {
			if current == nil {
				return
			}
			current.timer.Stop()
			page := d.browser.pages[lease.key]
			if page != nil && page.endAgentStatus(current) && d.window != nil && d.browserActive(lease.key) {
				d.window.Invalidate()
			}
		})
	}
}

// endAgentStatus ends a status and reports whether the page shows another
// now. The status that covered it last unwinds past every ended one.
func (page *browserPage) endAgentStatus(current *browserAgentStatus) bool {
	current.ended = true
	if page.agentStatus != current {
		return false
	}
	page.agentStatus = current.outer
	for page.agentStatus != nil && page.agentStatus.ended {
		page.agentStatus = page.agentStatus.outer
	}
	return current.shown || page.agentStatus != nil && page.agentStatus.shown
}

// browserAgentStatusBadge reports the Agent's page-level operation over the
// page. It never takes input, so the user can keep using the page.
func (d *desktop) browserAgentStatusBadge(ctx *n.Context, page *browserPage) {
	t := d.theme
	label := d.tr.BrowserAgentStatus(page.agentStatus.status)
	badge := n.Row(ctx.Key("browser-agent-status")).Absolute().Left(8).Bottom(8).MaxWidthPercent(90).MinWidth(0).ZIndex(30).
		Gap(6).Padding(4, 10, 4, 8).AlignItems(n.Center).Radius(u.RadiusLG).Border(1, t.Tokens.Color("edge-strong")).
		Background(t.Tokens.Color("popover")).TextColor(t.Tokens.Color("popover-foreground")).
		IgnoreInput(true).Role(n.RoleStatus).Label(label)
	t.Tokens.Elevate(badge, "floating")
	badge.Children(func() {
		t.Spinner(ctx, "").AccessHidden(true).Shrink(0)
		n.Text(ctx, label).MinWidth(0).FontSize(t.CaptionFontSize()).AccessHidden(true)
	})
}
