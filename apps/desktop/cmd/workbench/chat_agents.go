package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func (d *desktop) openChatAgent(worktree string, a c.ChatAgent) {
	d.openAgentsTab(worktree, a.ParentThreadID, a.ID, a.Title, a.Profile != nil, "")
}

// openAgentsTab presents one Chat's Agents in its single Tab: the Agent, or
// with no Agent, the list of Hearthmates or of subagents, scrolled to the status group.
func (d *desktop) openAgentsTab(worktree, parent, agent, title string, hearthmates bool, group string) {
	if agent == "" {
		title = d.agentListTitle(hearthmates)
		if d.chat.agentListFocus == nil {
			d.chat.agentListFocus = map[string]string{}
		}
		d.chat.agentListFocus[parent] = group
	}
	d.changeChatView(worktree, func(s *c.ChatView) (*c.ChatView, error) {
		for _, item := range s.Tabs {
			if t, ok := item.(*c.SubagentTab); ok && t.ParentThreadID == parent {
				t.AgentID, t.Title, t.Hearthmates = agent, title, hearthmates
				if !slices.Contains(s.Sidebar.TabIDs, t.ID) {
					return core.MoveViewTab(s, t.ID, core.ViewTabMoveTarget{Kind: "sidebar"})
				}
				return core.ActivateViewTab(s, t.ID)
			}
		}
		tab := &c.SubagentTab{ViewTabBase: c.ViewTabBase{ID: uuid.NewString(), Kind: "subagent", Title: title, Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}, WorktreeID: worktree, ParentThreadID: parent, AgentID: agent, Hearthmates: hearthmates}
		return core.InsertViewSidebarTab(s, tab)
	})
}

// agentListTitle names the list of the Hearthmates the user set up, or of the
// subagents an agent started by itself.
func (d *desktop) agentListTitle(hearthmates bool) string {
	if hearthmates {
		return d.tr.ChatComposerGroupProfiles()
	}
	return d.tr.ChatAgentsSubagents()
}

// agentsOfKind keeps the Hearthmates among a Chat's Agents, or the others.
func agentsOfKind(agents []c.ChatAgent, hearthmates bool) []c.ChatAgent {
	var kept []c.ChatAgent
	for _, a := range agents {
		if (a.Profile != nil) == hearthmates {
			kept = append(kept, a)
		}
	}
	return kept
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
	listed := map[string]bool{}
	for _, a := range agents {
		listed[a.ID] = true
	}
	// A parent outside the list, such as a Hearthmate among subagents, does not indent.
	parents := map[string]string{}
	for _, a := range agents {
		if a.ParentAgentID != nil && listed[*a.ParentAgentID] {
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

// chatAgentGroups shows a Chat's Hearthmates or subagents in Chat Info, one row per
// status, and nothing without any.
func (d *desktop) chatAgentGroups(ctx *n.Context, worktree string, view *chatView, hearthmates bool) {
	agents := agentsOfKind(view.snapshot.Agents, hearthmates)
	if len(agents) == 0 {
		return
	}
	t := d.theme
	d.chatDetailsSeparator(ctx)
	// Matches the side-chat group's header so both groups read alike.
	n.Row(ctx).FillWidth().Height(chatDetailsRowHeight).PaddingX(14).AlignItems(n.Center).Children(func() {
		n.Text(ctx, d.agentListTitle(hearthmates)).SingleLine().Grow(1).MinWidth(0).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleHeading)
	})
	parent := view.snapshot.Thread.ID
	for _, g := range groupAgents(agents) {
		label := d.agentGroupLabel(g.key, len(g.agents))
		row := t.Button(ctx.Key(fmt.Sprintf("agents-%t-%s", hearthmates, g.key)), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Children: func() {
			d.agentMarks(ctx, view, g.agents, 16)
			n.Text(ctx, label).SingleLine().Grow(1).MinWidth(0).FontFeatures("tnum")
		}}).FillWidth().Height(chatDetailsRowHeight).Radius(u.RadiusLG).Justify(n.Start).FontWeight(400)
		if row.Clicked() {
			d.openAgentsTab(worktree, parent, "", "", hearthmates, g.key)
		}
	}
}

type agentRowOptions struct {
	depth int
	round int // which of the Agent's tasks this is, from 1
	// timeline draws the pointer's highlight past the row's sides, whose content
	// lines up with the text around it. The row leaves out what a finished Agent
	// reported, as the reply after it tells that.
	timeline bool
	asks     bool // the Agent's request follows below, on the same connecting line
	readOnly bool // a historical record that cannot open or control the Agent
}

// An Agent's row starts with its Provider's avatar. What belongs to the Agent
// lines up with its name and hangs on a line that comes down from the avatar.
const (
	agentRowAvatar  float32 = 24 // the size of u.AvatarSmall
	agentRowGap     float32 = 10
	agentRowBleed   float32 = 8
	agentRowPadding float32 = 6
	agentRowDetail  float32 = 22 // the height of the line below the name
	agentRowActions float32 = 4  // the space between the state and the actions
	agentRowMenu    float32 = 28 // the width of the menu button, an "icon-sm" one
	agentRowChevron float32 = 18 // the chevron and the space before it
	// agentRequestTop is the space above an Agent's request, and
	// agentRequestElbow the middle of the request's first line.
	agentRequestTop     float32 = 6
	agentRequestElbow   float32 = agentRequestTop + 10
	agentConnectorReach float32 = 14
)

// The pictures an Agent made are small in its row and above a reply that leaves
// them out. Opening the Agent shows them whole.
const (
	agentRowPicture   float32 = 56
	agentPictureLimit int     = 4
)

func agentRowInset(depth int) float32 { return 8 + float32(depth)*14 }

// agentProvider names the Provider and model an Agent works with, as far as the
// Chat's host knows them.
func (d *desktop) agentProvider(view *chatView, a c.ChatAgent) (kind, provider, model string) {
	if a.ProviderKind != nil {
		kind = *a.ProviderKind
	}
	if a.ModelID != nil {
		model = *a.ModelID
	}
	if a.ProviderInstanceID == nil {
		return kind, "", model
	}
	// A disabled Provider still has the Agents it ran.
	for _, entry := range d.chat.catalog {
		if entry.InstanceID == *a.ProviderInstanceID {
			kind, provider = entry.Kind, entry.DisplayName
		}
	}
	if entry, found := selectedChatModel(d.chatHostCatalog(view), c.ChatThreadConfigurationInput{ProviderInstanceID: *a.ProviderInstanceID, ModelID: model}); found != nil {
		kind, provider, model = entry.Kind, entry.DisplayName, toolText(found.Name, model)
	}
	return kind, provider, model
}

// agentBranch names the branch of an Agent that has a Worktree of its own, and is
// empty for one that shares its parent's.
func (d *desktop) agentBranch(parentWorktree string, a c.ChatAgent) string {
	if a.Kind != "managed" || a.WorktreeID == parentWorktree {
		return ""
	}
	if a.Run != nil && a.Run.Workspace != nil {
		return a.Run.Workspace.Branch
	}
	if _, worktree := d.worktreeByID(a.WorktreeID); worktree != nil && worktree.Branch != nil {
		return *worktree.Branch
	}
	return ""
}

// agentBranchWork says how much an Agent left in its own Worktree that its
// parent's does not have.
func (d *desktop) agentBranchWork(a c.ChatAgent) string {
	if a.Run == nil || a.Run.Workspace == nil {
		return ""
	}
	commits, uncommitted := "", ""
	count, files := a.Run.Workspace.Work()
	if count > 0 {
		commits = d.tr.ChatAgentsBranchCommits(count)
	}
	if files > 0 {
		uncommitted = d.tr.ChatAgentsBranchUncommitted(files)
	}
	return joinAgentMeta(commits, uncommitted)
}

// agentBranchLabel shows text about an Agent's branch behind a branch mark, and
// nothing without one.
func (d *desktop) agentBranchLabel(ctx *n.Context, text string) {
	if text == "" {
		return
	}
	n.Row(ctx).Shrink(2).MinWidth(0).Gap(3).AlignItems(n.Center).TextColor(d.theme.Tokens.Color("muted-foreground")).Children(func() {
		n.Icon(ctx, icons.Get("GitBranchIcon", false)).Size(12, 12).Shrink(0).AccessHidden(true)
		n.Text(ctx, text).SingleLine().MinWidth(0).FontSize(d.theme.CaptionFontSize())
	})
}

// providerInstanceKind is the kind of a Provider this computer has, also while it
// is turned off, or empty.
func (d *desktop) providerInstanceKind(instance string) string {
	for _, entry := range d.chat.catalog {
		if entry.InstanceID == instance {
			return entry.Kind
		}
	}
	return ""
}

// agentMark shows the icon of the Provider an Agent works with.
func (d *desktop) agentMark(ctx *n.Context, kind string, size float32) {
	if kind == "" {
		n.Icon(ctx, icons.Get("BotIcon", false)).Size(size, size).Shrink(0).AccessHidden(true).TextColor(d.theme.Tokens.Color("icon"))
		return
	}
	assets.ProviderLogo(ctx, kind, d.theme.Tokens.Dark).Size(size, size).Shrink(0)
}

// agentFace is what an Agent is recognized by: the picture of its role, if it works
// as one, and the kind of its Provider.
type agentFace struct{ picture, kind string }

// agentWho gives an Agent's face and name, which are those of its role if it works
// as one and of its Provider otherwise.
func (d *desktop) agentWho(view *chatView, a c.ChatAgent) (face agentFace, name, model string) {
	face.kind, name, model = d.agentProvider(view, a)
	if a.Profile != nil {
		face.picture, name = d.profileAvatar(a.Profile), a.Profile.Name
	}
	return face, name, model
}

// agentAvatar presents an Agent as a participant: the picture of its role or its
// Provider's icon, in a circle.
func (d *desktop) agentAvatar(ctx *n.Context, face agentFace) n.Element {
	kind := face.kind
	if face.picture != "" {
		return d.agentPortrait(ctx, face.picture, kind, agentRowAvatar)
	}
	return d.theme.Avatar(ctx, u.AvatarOptions{Size: u.AvatarSmall, FallbackContent: func() {
		// A logo without colors of its own keeps the strength of the name beside it.
		n.Box(ctx).TextColor(d.theme.Tokens.Color("foreground")).Children(func() { d.agentMark(ctx, kind, 14) })
	}})
}

// agentFaces lists each face among the Agents once.
func (d *desktop) agentFaces(view *chatView, agents []c.ChatAgent) []agentFace {
	var faces []agentFace
	for _, a := range agents {
		if face, _, _ := d.agentWho(view, a); !slices.Contains(faces, face) {
			faces = append(faces, face)
		}
	}
	return faces
}

// agentMarks shows each face among the Agents once.
func (d *desktop) agentMarks(ctx *n.Context, view *chatView, agents []c.ChatAgent, size float32) {
	faces := d.agentFaces(view, agents)
	n.Row(ctx).Shrink(0).Gap(4).AlignItems(n.Center).Children(func() {
		for _, face := range faces {
			if face.picture != "" {
				d.agentPortrait(ctx.Key(face), face.picture, face.kind, size)
				continue
			}
			d.agentMark(ctx.Key(face), face.kind, size)
		}
	})
}

// agentElapsed is how long an Agent's Turn has run or took.
func agentElapsed(run *c.ChatAgentRun, now time.Time) (elapsed time.Duration, known bool) {
	if run == nil || run.StartedAt == nil {
		return 0, false
	}
	start, err := time.Parse(time.RFC3339Nano, *run.StartedAt)
	if err != nil {
		return 0, false
	}
	if run.CompletedAt != nil {
		if now, err = time.Parse(time.RFC3339Nano, *run.CompletedAt); err != nil {
			return 0, false
		}
	}
	return max(0, now.Sub(start)), true
}

// agentState shows at the end of an Agent's row how its work stands: the time a
// finished one took, or a word where that says more.
func (d *desktop) agentState(ctx *n.Context, a c.ChatAgent) {
	t, tr := d.theme, d.tr
	elapsed, timed := agentElapsed(a.Run, time.Now())
	label, color := "", t.Tokens.Color("muted-foreground")
	switch a.Status {
	case "waiting":
		label, color = tr.ChatAgentsStatusWaitingAnswer(), t.Tokens.Color("warning-foreground")
		if a.Request != nil && a.Request.Kind == "approval" {
			label = tr.ChatAgentsStatusWaitingApproval()
		}
	case "failed":
		label, color = tr.ChatAgentsStatusFailed(), t.Tokens.Color("destructive")
	case "running":
		if timed {
			label = tr.Elapsed(elapsed)
			tick := time.Second
			if elapsed >= time.Hour {
				tick = time.Minute
			}
			ctx.After(tick - elapsed%tick)
		}
	case "completed":
		label = tr.ChatAgentsStatusCompleted()
		if timed && elapsed >= time.Second {
			label = tr.Elapsed(elapsed)
		}
	case "", "idle":
		return
	default:
		label = d.agentStatusLabel(a.Status)
	}
	n.Row(ctx).Shrink(0).Gap(6).AlignItems(n.Center).TextColor(color).Children(func() {
		if label != "" {
			n.Text(ctx, label).SingleLine().FontSize(t.UIFontSize).FontFeatures("tnum")
		}
	})
}

// agentDoing names the tool call an Agent is at in plain words. A command shows
// what it reads or searches, never its own text. The icon is the one of the action.
func (d *desktop) agentDoing(a c.ChatActivity) (label, icon string) {
	item := chatToolPayload(a)
	action := chatToolAction(a, item)
	if action == "generate-image" {
		return d.tr.ToolGeneratingImage(), chatToolIcon("view-image")
	}
	steps := chatCommandActions(a, item)
	for _, step := range steps {
		switch step.summaryKind() {
		case "run", "tool":
		default:
			line := toolActionSentence(d.tr, step, "running", step.Path)
			return strings.TrimSpace(line.lead + " " + line.name + " " + line.tail), chatToolIcon(step.Type)
		}
	}
	if len(steps) > 0 || action == "run" {
		return d.tr.ToolRunningCommand(), chatToolIcon("run")
	}
	if changes := chatToolChanges(a); action == "edit" && len(changes) == 1 {
		return chatToolActionLabel(d.tr, action, "running") + " " + c.HostPathName(changes[0].path), chatToolIcon(action)
	}
	return d.runningToolHeader(a)
}

// agentLine says in one line what an Agent does now, why it failed, or, outside
// the timeline, what it came to. Only what it does now has an icon.
func (d *desktop) agentLine(a c.ChatAgent, timeline bool) (line, icon string) {
	run := a.Run
	if run == nil {
		return a.Progress, ""
	}
	switch a.Status {
	case "running":
		if run.Doing == nil {
			return d.tr.ChatThinking(), chatToolIcon("reasoning")
		}
		return d.agentDoing(*run.Doing)
	case "failed":
		if run.Failure == nil {
			return "", ""
		}
		return toolText(chatFailureCause(d.tr, run.Failure.Payload, time.Now()), firstLine(run.Failure.Title)), ""
	case "completed":
		// The images say what an Agent asked for some came to.
		if !timeline && len(run.Images) == 0 {
			return firstLine(notificationMarkdown(run.Report)), ""
		}
	}
	return "", ""
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return line
}

// connector draws the line from something, as an Agent's avatar, to what belongs
// to it. It comes down at x from top and turns at elbow, to end at x+reach. With
// a bottom below that, it also goes on to what follows.
func (d *desktop) connector(p *n.Painter, x, top, elbow, reach, bottom float32) {
	const bend = 6
	color := d.theme.Tokens.Color("icon").Alpha(.6)
	p.StrokePath(new(n.Path).MoveTo(x, top).LineTo(x, elbow-bend).QuadTo(x, elbow, x+bend, elbow).LineTo(x+reach, elbow), 1.25, color)
	if bottom > elbow {
		p.StrokePath(new(n.Path).MoveTo(x, elbow-bend).LineTo(x, bottom), 1.25, color)
	}
}

// agentRow presents an Agent like a colleague at work: who it is, then its task
// and what it does. It opens the Agent; a managed one also offers its actions on
// hover. The whole row is the button. Its menu button is a separate target inside
// it, so opening the menu never opens the Agent.
func (d *desktop) agentRow(ctx *n.Context, view *chatView, a c.ChatAgent, o agentRowOptions) {
	t := d.theme
	muted := t.Tokens.Color("muted-foreground")
	face, name, model := d.agentWho(view, a)
	if model == "" {
		model = a.Subtitle
	}
	// Without a known Provider the task leads the row.
	task := a.Title
	if name == "" {
		name, task = a.Title, ""
	}
	line, icon := d.agentLine(a, o.timeline)
	row := n.Row(ctx.Key(a.ID)).Padding(agentRowPadding, 8, agentRowPadding, agentRowInset(o.depth)).Gap(agentRowGap).AlignItems(n.Start)
	if o.timeline {
		row.MarginX(-agentRowBleed)
	}
	if task != "" || line != "" {
		row.Draw(func(p *n.Painter, r n.Rect) {
			x, top := r.X+agentRowInset(o.depth)+agentRowAvatar/2, r.Y+agentRowPadding+agentRowAvatar+agentRingReach+1
			bottom := float32(0)
			if o.asks {
				bottom = r.Y + r.H
			}
			d.connector(p, x, top, r.Y+agentRowPadding+agentRowAvatar+agentRowDetail/2, agentConnectorReach, bottom)
		})
	}
	if !o.readOnly && d.chatPressableRow(row, joinAgentMeta(name, toolText(a.Description, task))) {
		d.openChatAgent(view.snapshot.Thread.WorktreeID, a)
	}
	row.Children(func() {
		d.agentRingedAvatar(ctx, face, a.Status)
		n.Column(ctx).Grow(1).MinWidth(0).Children(func() {
			n.Row(ctx).FillWidth().Height(agentRowAvatar).Gap(8).AlignItems(n.Center).Children(func() {
				n.Text(ctx, name).SingleLine().Shrink(1).MinWidth(0).FontWeight(600)
				if model != "" {
					if face.picture != "" {
						// The picture is the role's, so the Provider shows here.
						n.Box(ctx).Shrink(0).MarginEnd(-4).Children(func() { d.agentMark(ctx, face.kind, 13) })
					}
					n.Text(ctx, model).SingleLine().Shrink(2).MinWidth(0).FontSize(t.CaptionFontSize()).TextColor(muted)
				}
				d.agentBranchLabel(ctx, d.agentBranch(view.snapshot.Thread.WorktreeID, a))
			})
			if task != "" || line != "" {
				n.Row(ctx).FillWidth().Height(agentRowDetail).Gap(8).AlignItems(n.Center).FontSize(t.UIFontSize).Children(func() {
					if task != "" {
						n.Text(ctx, task).SingleLine().Shrink(1).MinWidth(0).TextColor(t.Tokens.Color("foreground").Alpha(.8))
					}
					if o.round > 1 {
						n.Text(ctx, d.tr.ChatAgentsRound(o.round)).SingleLine().Shrink(0).TextColor(muted)
					}
					if line != "" {
						n.Row(ctx.Key("line")).Shrink(20).MinWidth(0).Gap(5).AlignItems(n.Center).TextColor(muted).Children(func() {
							if icon != "" {
								agentActionIcon(ctx, icon)
							}
							n.Text(ctx, line).SingleLine().Shrink(1).MinWidth(0)
						})
					}
				})
			}
			if a.Run != nil && len(a.Run.Images) > 0 {
				n.Row(ctx).Padding(6, 0, 2, 0).Children(func() { d.agentPictures(ctx, view, a.Run.Images) })
			}
		})
		n.Row(ctx).Height(agentRowAvatar).Shrink(0).AlignItems(n.Center).Children(func() {
			d.agentState(ctx, a)
			if o.readOnly {
				return
			}
			// A click leaves the focus on the row, so only focus from the keyboard
			// shows these without hover.
			shown := !ctx.Preferences().Hover() || row.Hovered() || row.FocusVisible()
			width := agentRowActions + agentRowChevron
			actions := n.Row(ctx.Key("reveal")).Shrink(0).PaddingStart(agentRowActions).AlignItems(n.Center)
			actions.Children(func() {
				if a.Kind == "managed" {
					width += agentRowMenu
					shown = d.agentMenu(ctx, a, shown, nil)
				}
				n.Row(ctx).Width(agentRowChevron).Shrink(0).Justify(n.End).Children(func() {
					n.Icon(ctx, icons.Get("ArrowRight01Icon", false)).Size(14, 14).Shrink(0).AccessHidden(true).TextColor(t.Tokens.Color("icon"))
				})
			})
			// They slide in from the row's end and move the state aside with them.
			target := float32(0)
			if shown {
				target = 1
			}
			animation := t.Tokens.Animation("motion-emphasis", "easing-standard")
			if ctx.Preferences().ReduceMotion {
				animation = n.Animation{Duration: -1}
			}
			if progress := actions.AnimateTo("reveal", target, animation); progress < 1 {
				actions.Width(width * progress).Opacity(progress).Clip()
			}
		})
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
// button is to show, as it also is for its open menu and for keyboard focus.
func (d *desktop) agentMenu(ctx *n.Context, a c.ChatAgent, shown bool, after func()) bool {
	t, tr := d.theme, d.tr
	anchor := n.Box(ctx.Key("actions")).Shrink(0)
	menu := n.Local(anchor, "menu", func() u.ContextMenuState { return u.ContextMenuState{AlignEnd: true} })
	confirm := n.Local(anchor, "confirm", func() agentConfirmation { return agentConfirmation{} })
	busy := d.chat.agentBusy[a.ID]
	anchor.Children(func() {
		more := t.Button(ctx.Key("more"), u.ButtonOptions{Label: tr.ChatAgentsActions(agentKind(a.Profile != nil)), Variant: u.ButtonGhost, Size: "icon-sm", Popup: n.PopupMenu, Expanded: menu.Open, Disabled: busy, Children: func() {
			n.Icon(ctx, icons.Get("MoreHorizontalIcon", false)).Size(16, 16).AccessHidden(true)
		}})
		shown = shown || menu.Open || more.FocusVisible()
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
	kind := agentKind(a.Profile != nil)
	options := u.AlertDialogOptions{Title: tr.ChatAgentsDetachTitle(kind), Description: tr.ChatAgentsDetachDescription(a.Title)}
	label, variant := tr.ChatAgentsDetach(), u.ButtonDefault
	if confirm.action == "archive" {
		label, variant = tr.ChatAgentsArchive(), u.ButtonDestructive
		options.Title, options.Description = tr.ChatAgentsArchiveTitle(kind), tr.ChatAgentsArchiveDescription(a.Title)
		if running {
			options.Title, options.Description = tr.ChatAgentsArchiveRunningTitle(kind), tr.ChatAgentsArchiveRunningDescription(a.Title)
		}
		if session := d.data.Session; session != nil && d.agentBranch(session.WorktreeID, a) != "" {
			options.Description += "\n\n" + tr.ChatAgentsArchiveWorktree()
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
				d.showChatError(d.tr.ErrorTitlesAgentAction(agentKind(a.Profile != nil)), err)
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
		agents := agentsOfKind(parent.snapshot.Agents, tab.Hearthmates)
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
					d.agentRow(row.Context, parent, *r.agent, agentRowOptions{depth: r.depth})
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
				d.showChatError(d.tr.ErrorTitlesLoadAgent(agentKind(p.tab.Hearthmates)), err)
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
	// The Turn at work tells live tool calls from those of an earlier Turn. An
	// agent that only has a message queued has none.
	status := "idle"
	var turn *c.ChatLatestTurn
	if a.Status == "running" || a.Status == "pending" || a.Status == "waiting" {
		if a.Run != nil && a.Run.CompletedAt == nil {
			turn = &c.ChatLatestTurn{TurnID: a.Run.TurnID, StartedAt: a.Run.StartedAt}
		} else if a.Kind == "provider" && a.OriginTurnID != nil {
			turn = &c.ChatLatestTurn{TurnID: *a.OriginTurnID, StartedAt: &a.CreatedAt}
		}
	}
	if turn != nil {
		status, turn.State = "running", "running"
	}
	worktree := a.WorktreeID
	if worktree == "" {
		worktree = p.tab.WorktreeID
	}
	snapshot := &c.ChatThreadSnapshot{
		Thread:           c.ChatThread{ID: "agent:" + p.tab.ParentThreadID + ":" + a.ID, WorktreeID: worktree, Title: a.Title, Status: status},
		Execution:        c.ChatExecutionAgent,
		Messages:         []c.ChatMessage{},
		Activities:       []c.ChatActivity{},
		Agents:           p.detail.Children,
		SnapshotSequence: p.detail.SnapshotSequence,
	}
	if turn != nil {
		snapshot.Thread.ActiveTurnID, snapshot.Thread.LatestTurn = &turn.TurnID, turn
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
			if tab.Hearthmates {
				label = tr.ChatAgentsAllHearthmates()
			}
			if p.detail != nil && p.detail.ParentAgent != nil {
				label = tr.ChatAgentsBackToParent(agentKind(p.detail.ParentAgent.Profile != nil))
			}
			back := t.Button(ctx.Key("back"), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-sm", Children: func() {
				n.Icon(ctx, icons.Get("ArrowLeft01Icon", false)).Size(16, 16).AccessHidden(true)
			}})
			t.Tooltip(ctx, back, label)
			if back.Clicked() {
				if p.detail != nil && p.detail.ParentAgent != nil {
					d.openChatAgent(tab.WorktreeID, *p.detail.ParentAgent)
				} else {
					d.openAgentsTab(tab.WorktreeID, tab.ParentThreadID, "", "", tab.Hearthmates, "")
				}
			}
			if p.detail == nil {
				n.Text(ctx, tab.Title).Grow(1).MinWidth(0).SingleLine()
				return
			}
			a := p.detail.Agent
			face, who, model := d.agentWho(p.view, a)
			if face.picture != "" {
				d.agentPortrait(ctx, face.picture, face.kind, 28)
			} else {
				d.agentMark(ctx, face.kind, 22)
			}
			n.Column(ctx).Grow(1).MinWidth(0).Children(func() {
				n.Text(ctx, agentTitle(a)).SingleLine().FillWidth().FontWeight(600).Role(n.RoleHeading)
				if meta := joinAgentMeta(who, model, a.Subtitle); meta != "" {
					n.Text(ctx, meta).SingleLine().FillWidth().FontSize(t.CaptionFontSize()).TextColor(muted)
				}
				d.agentBranchLabel(ctx, joinAgentMeta(d.agentBranch(tab.WorktreeID, a), d.agentBranchWork(a)))
			})
			n.Row(ctx).Shrink(0).Gap(6).AlignItems(n.Center).Role(n.RoleStatus).Children(func() {
				if a.Status == "running" {
					t.Spinner(ctx, d.agentStatusLabel(a.Status)).Size(14, 14)
				}
				d.agentState(ctx, a)
			})
			if a.Kind == "managed" {
				d.agentMenu(ctx, a, true, func() { d.openAgentsTab(tab.WorktreeID, tab.ParentThreadID, "", "", tab.Hearthmates, "") })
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
				t.Spinner(ctx, tr.ChatAgentsLoadingDetails(agentKind(tab.Hearthmates)))
			})
			return
		}
		if children := p.detail.Children; len(children) > 0 {
			n.Column(ctx).FillWidth().Padding(4, 8).Children(func() {
				for _, child := range children {
					d.agentRow(ctx, p.view, child, agentRowOptions{})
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
					d.showChatError(d.tr.ErrorTitlesLoadAgent(agentKind(p.tab.Hearthmates)), err)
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

// agentAsks reports whether a child still waits for an answer, and prepares the
// view that takes it. The answers being typed belong to that view, not to the
// parent's draft.
func (parent *chatView) agentAsks(a c.ChatAgent) bool {
	if a.Request == nil {
		return false
	}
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
	return activity != nil
}

// agentRequest shows what a child asks under its row, for which agentAsks
// reports true, and sends the answer to the child's own Chat.
func (d *desktop) agentRequest(ctx *n.Context, parent *chatView, a c.ChatAgent) {
	view := parent.agentRequests[a.ID]
	activity, _ := pendingChatInteraction(view)
	request := n.Column(ctx).FillWidth().Padding(agentRequestTop, 0, 8, agentRowAvatar+agentRowGap)
	request.Draw(func(p *n.Painter, r n.Rect) {
		d.connector(p, r.X+agentRowAvatar/2, r.Y, r.Y+agentRequestElbow, agentConnectorReach, 0)
	})
	request.Children(func() { d.chatInteraction(ctx, view, activity, a.Requests, true, false) })
}

// agentRecord is what a Turn's record keeps of a task it gave an Agent.
type agentRecord struct {
	Agent     c.ChatAgent
	RunID     string
	Round     int
	Continued bool
}

// current returns the Agent as the record's row shows it, and whether the row
// is the Agent's own: the one that shows its live state and what it asks. An
// Agent that went on with another task leaves the result the record keeps.
func (r agentRecord) current(agents []c.ChatAgent) (c.ChatAgent, bool) {
	index := slices.IndexFunc(agents, func(a c.ChatAgent) bool { return a.ID == r.Agent.ID })
	if r.Agent.Run != nil && r.Agent.Run.CompletedAt != nil {
		if index >= 0 {
			r.Agent.Title = agents[index].Title
		}
		return r.Agent, false
	}
	if index >= 0 {
		if a := agents[index]; a.AgentRunID == "" || a.AgentRunID == r.RunID || a.ID == r.RunID {
			return a, true
		}
	}
	// Nothing tells how this task ended or that it began.
	r.Agent.Run = nil
	switch r.Agent.Status {
	case "pending", "running", "waiting":
		r.Agent.Status = ""
	}
	return r.Agent, false
}

// agentRecordOf reads the record of one task, or false for any other activity.
func agentRecordOf(activity c.ChatActivity) (agentRecord, bool) {
	var record agentRecord
	if activity.EventType != "chat.agent.execution" {
		return record, false
	}
	raw, _ := json.Marshal(activity.Payload)
	return record, json.Unmarshal(raw, &record) == nil && record.Agent.ID != ""
}

// chatAgentActivity shows a task a Turn gave an Agent, or for a finished Turn's
// summary, the pictures that its replies leave out.
func (d *desktop) chatAgentActivity(ctx *n.Context, view *chatView, activity c.ChatActivity) {
	if view.snapshot == nil {
		return
	}
	historical := activity.Payload["historical"] == true
	root := n.Column(ctx.Key(activity.ID)).FillWidth()
	if record, ok := agentRecordOf(activity); ok {
		root.Children(func() {
			a, own := record.current(view.snapshot.Agents)
			asks := own && !historical && view.agentAsks(a)
			d.agentRow(ctx, view, a, agentRowOptions{round: record.Round, timeline: true, asks: asks, readOnly: historical})
			if asks {
				d.agentRequest(ctx.Key("request"), view, a)
			}
		})
		return
	}
	// The unfolded rows of the Agents show their pictures themselves.
	if view.expanded["turn:"+(chatTimelineEntry{activity: &activity}).turnID()] {
		return
	}
	root.Children(func() {
		n.Row(ctx).FillWidth().Wrap().Gap(6).Children(func() {
			for _, a := range agentSummary(activity) {
				if a.Run == nil || len(a.Run.Images) == 0 {
					continue
				}
				row := n.Row(ctx.Key(a.ID)).Radius(u.RadiusMD)
				_, name, _ := d.agentWho(view, a)
				if !historical && d.chatPressableRow(row, joinAgentMeta(name, agentTitle(a))) {
					d.openChatAgent(view.snapshot.Thread.WorktreeID, a)
				}
				row.Children(func() { d.agentPictures(ctx, view, a.Run.Images) })
			}
		})
	})
}

// agentSummary lists the Agents of a finished Turn's summary whose rows its header
// hides, as the Turn left them. Failed ones stay in view.
func agentSummary(activity c.ChatActivity) []c.ChatAgent {
	var summary struct{ Executions []agentRecord }
	raw, _ := json.Marshal(activity.Payload)
	if json.Unmarshal(raw, &summary) != nil {
		return nil
	}
	var agents []c.ChatAgent
	for _, record := range summary.Executions {
		if record.Agent.ID != "" && agentGroupKey(record.Agent.Status) != "failed" {
			agents = append(agents, record.Agent)
		}
	}
	return agents
}

// foldedAgents lists the Agents whose rows a Turn's header hides.
func (view *chatView) foldedAgents(members []chatTurnRow) []c.ChatAgent {
	var agents []c.ChatAgent
	for _, member := range members {
		if member.entry == nil || member.entry.activity == nil {
			continue
		}
		if record, ok := agentRecordOf(*member.entry.activity); ok {
			a, _ := record.current(view.snapshot.Agents)
			agents = append(agents, a)
		}
	}
	return agents
}

// agentPicturesUnseen reports whether the Agents of a Turn's summary made more
// images than the Turn's replies show. A reply can show a copy at another path, so
// their paths do not tell.
func agentPicturesUnseen(messages []c.ChatMessage, summary c.ChatActivity) bool {
	made := 0
	for _, a := range agentSummary(summary) {
		if a.Run != nil {
			made += len(a.Run.Images)
		}
	}
	if made == 0 {
		return false
	}
	shown, turn := 0, (chatTimelineEntry{activity: &summary}).turnID()
	for i := range messages {
		entry := chatTimelineEntry{message: &messages[i]}
		if entry.message.Role == "assistant" && !entry.reasoning() && entry.turnID() == turn {
			shown += strings.Count(entry.message.Content, "![")
		}
	}
	return shown < made
}

// agentKind picks the word for an agent in a text: Hearthmates are called what the user
// calls them.
func agentKind(hearthmate bool) string {
	if hearthmate {
		return "hearthmate"
	}
	return "agent"
}

// waitingLabel tells whom a Chat waits for itself, not its Agents' Agents. Hearthmates
// are called what the user calls them.
func waitingLabel(tr i18n.Translator, agents []c.ChatAgent) string {
	hearthmates, others := 0, 0
	for _, a := range agents {
		if a.ParentAgentID != nil || a.Status != "pending" && a.Status != "running" && a.Status != "waiting" {
			continue
		}
		if a.Profile != nil {
			hearthmates++
		} else {
			others++
		}
	}
	switch {
	case hearthmates == 0:
		return tr.ChatWaitingForAgents(others)
	case others == 0:
		return tr.ChatWaitingForHearthmates(hearthmates)
	}
	return tr.ChatWaitingForBoth(hearthmates, others)
}

// agentAttention is what a Chat's Agents need the user for.
type agentAttention struct {
	count  int
	hidden bool        // the reader does not see all of it
	below  bool        // that row comes after what the reader sees
	row    string      // the first row with a request out of view
	fold   string      // the Turn whose fold holds that row
	agent  c.ChatAgent // the first Agent whose request is out of view
}

// agentAttention finds what the Chat's Agents ask and whether the timeline shows
// it where the reader is.
func (view *chatView) agentAttention(p *chatTimelineProjection, g chatTimelineGeometry) agentAttention {
	var result agentAttention
	if view.snapshot == nil {
		return result
	}
	agents := view.snapshot.Agents
	missing := map[string]c.ChatAgent{}
	for _, a := range agents {
		if a.Request != nil {
			missing[a.ID] = a
			result.count++
		}
	}
	if result.count == 0 {
		return result
	}
	asking := func(rows ...chatTurnRow) (first c.ChatAgent, found bool) {
		for _, row := range rows {
			if row.entry == nil || row.entry.activity == nil {
				continue
			}
			record, ok := agentRecordOf(*row.entry.activity)
			if !ok {
				continue
			}
			if a, own := record.current(agents); own && a.Request != nil {
				delete(missing, a.ID)
				if !found {
					first, found = a, true
				}
			}
		}
		return first, found
	}
	for i, row := range p.rows {
		folded, members := row.kind == "folded", []chatTurnRow{row}
		if folded {
			members = row.members
		}
		a, found := asking(members...)
		if !found {
			continue
		}
		top, bottom := g.rowTop(i+p.historyRows), g.rowTop(i+1+p.historyRows)
		// A request can be answered while the end of its row, where its buttons
		// are, is in view.
		if bottom-agentRequestButtons >= g.offset && bottom-agentRequestGap <= g.offset+g.height && (!folded || view.expanded["turn:"+row.foldTurn]) {
			continue
		}
		if result.hidden = true; result.row == "" {
			result.row, result.fold, result.below, result.agent = row.id, row.foldTurn, top > g.offset, a
		}
	}
	for _, a := range agents {
		if _, elsewhere := missing[a.ID]; elsewhere {
			if result.hidden = true; result.agent.ID == "" {
				result.agent = a
			}
		}
	}
	return result
}

// The space at the end of a row with a request: its buttons, and the distance to
// the next row.
const (
	agentRequestButtons = 64
	agentRequestGap     = 32
)

// showAgentRequest takes the reader to the first request out of view: its row
// here, or the Agent that a deeper one works for, whose own rows hold it.
func (d *desktop) showAgentRequest(ctx *n.Context, view *chatView, attention agentAttention) {
	if attention.row != "" {
		if attention.fold != "" {
			view.expanded["turn:"+attention.fold] = true
		}
		view.navigateChatQuestion(attention.row, true, ctx.Now())
		ctx.Invalidate()
		return
	}
	a, thread := attention.agent, view.snapshot.Thread
	if a.ParentAgentID != nil {
		if index := slices.IndexFunc(view.snapshot.Agents, func(parent c.ChatAgent) bool { return parent.ID == *a.ParentAgentID }); index >= 0 {
			d.openChatAgent(thread.WorktreeID, view.snapshot.Agents[index])
			return
		}
	}
	// The row is in a part of the history that is not loaded.
	view.returnToLatest()
	d.openAgentsTab(thread.WorktreeID, thread.ID, "", "", attention.agent.Profile != nil, "waiting")
}

// agentRequestText puts what an Agent asks the user in one line.
func (d *desktop) agentRequestText(a c.ChatAgent) string {
	if a.Request.Kind != "approval" {
		for _, question := range chatActivityQuestions(*a.Request) {
			if text := cmp.Or(question.Question, question.Header); text != "" {
				return strings.Join(strings.Fields(text), " ")
			}
		}
		return d.tr.ChatAgentsStatusWaitingAnswer()
	}
	if command, _ := a.Request.Payload["command"].(string); command != "" {
		return d.tr.ChatAgentsAttentionCommand(strings.Join(strings.Fields(command), " "))
	}
	request, details := chatApprovalText(d.tr, *a.Request)
	return cmp.Or(strings.Join(strings.Fields(cmp.Or(request, details)), " "), d.tr.ChatAgentsStatusWaitingApproval())
}

// chatAttentionWidth is the most room the button of a request takes. Its tooltip
// has the whole question.
const chatAttentionWidth = 520

// chatAttentionButton shows above the Composer what an Agent out of view asks the
// user, and how many more there are.
func (d *desktop) chatAttentionButton(ctx *n.Context, view *chatView, attention agentAttention) n.Element {
	t := d.theme
	muted := t.Tokens.Color("muted-foreground")
	face, name, _ := d.agentWho(view, attention.agent)
	name = cmp.Or(name, attention.agent.Title)
	question, more, arrow := d.agentRequestText(attention.agent), "", "ArrowUp01Icon"
	if attention.count > 1 {
		more = d.tr.ChatAgentsAttentionMore(attention.count - 1)
	}
	if attention.below {
		arrow = "ArrowDown01Icon"
	}
	button := t.ButtonBase(ctx, false).Row().Height(32).MinWidth(0).MaxWidth(chatAttentionWidth).Padding(0, 12, 0, 7).Gap(8).AlignItems(n.Center).Radius(32 / 2.0).
		Label(joinAgentMeta(name, question, more)).TextColor(t.Tokens.Color("foreground")).FontSize(t.UIFontSize).FontWeight(400)
	d.chatFloatingGlass(button)
	t.Tooltip(ctx, button, question)
	return button.Children(func() {
		if face.picture != "" {
			d.agentPortrait(ctx, face.picture, face.kind, 20)
		} else {
			n.Box(ctx).Size(20, 20).Shrink(0).Center().Children(func() { d.agentMark(ctx, face.kind, 15) })
		}
		n.Text(ctx, name).SingleLine().Shrink(0).MaxWidthPercent(35).FontWeight(600)
		n.Text(ctx, question).SingleLine().Shrink(1).MinWidth(0)
		if more != "" {
			n.Text(ctx, more).SingleLine().Shrink(0).FontFeatures("tnum").TextColor(muted)
		}
		n.Icon(ctx, icons.Get(arrow, false)).Size(14, 14).Shrink(0).TextColor(t.Tokens.Color("icon")).AccessHidden(true)
	})
}

// agentPictures shows the first images an Agent made as small squares. They are
// part of the row they are in, which opens the Agent.
func (d *desktop) agentPictures(ctx *n.Context, view *chatView, images []c.ChatActivity) {
	if len(images) == 0 {
		return
	}
	t := d.theme
	radius := float32(u.RadiusMD)
	row := n.Row(ctx.Key("pictures")).Shrink(0).Gap(6)
	states := *n.Local(row, "images", func() map[string]*chatGeneratedImageState { return map[string]*chatGeneratedImageState{} })
	row.Children(func() {
		for _, image := range images[:min(len(images), agentPictureLimit)] {
			state := states[image.ID]
			if state == nil {
				state = &chatGeneratedImageState{}
				states[image.ID] = state
			}
			if source, cache := d.chatGeneratedImageSource(view, image, state); source.load != nil {
				d.loadChatGeneratedImage(state, source.load, cache)
			}
			if state.failed {
				continue
			}
			n.Box(ctx.Key(image.ID)).Size(agentRowPicture, agentRowPicture).Shrink(0).Radius(radius).Clip().Background(t.Tokens.Color("sunken")).AccessHidden(true).Children(func() {
				if state.image != nil {
					n.Image(ctx, state.image).Fill().Fit(n.Cover)
				}
				n.Box(ctx).Absolute().Top(0).Right(0).Bottom(0).Left(0).Radius(radius).Border(1, t.Tokens.Color("edge")).PassThrough()
			})
		}
	})
}
