package main

import (
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

// composerPlace is one computer the Chat's Project is on.
type composerPlace struct {
	id     string // The Project's binding to it.
	label  string
	host   string // The SSH host, or empty for this computer.
	status string // The host's connection.
}

// reachable reports whether the place can be asked without connecting to it.
func (p composerPlace) reachable() bool { return p.host == "" || p.status == "connected" }

// The lists of the Worktree popup, each beside its row.
const (
	composerPlacePanel  = "place"
	composerBranchPanel = "branch"
)

// composerWorktreePicker is what the popup under the Worktree chip shows. The
// exiting popup keeps showing it, so it holds data only.
type composerWorktreePicker struct {
	ready bool
	// flyout is the list open beside its row. A window without room for one
	// shows it as a page of the popup instead.
	flyout u.FlyoutState
	page   string
	listed string // The list the query and the highlight belong to.
	// fresh has the Chat start in a new Worktree.
	fresh bool
	// bound keeps a draft that names files of its Worktree where they are.
	bound           bool
	git             bool
	places          []composerPlace
	place, current  string
	worktrees       []composerWorktreeOption
	worktreeID      string
	anchor          *c.Worktree // The Worktree a branch is chosen for.
	repository      composerRepository
	branches        *composerBranchList
	target          string // The branch to switch to, or empty to stay.
	base            string // The chosen base, or empty for the default.
	highlighted     string // The choice in effect the list began at.
	defaultBase     string
	defaultAsked    composerRepository
	defaultLoading  bool
	measured        *composerBranchList
	measuredWidth   float32
	measuredFont    string
	measuredFontPix float32
}

// show opens the list of a row, or none, where there is room for it.
func (p *composerWorktreePicker) show(list string, fits bool) {
	if p.page = ""; !fits {
		p.page, list = list, ""
	}
	p.flyout.Show(list)
}

// chosenBase is the base in effect: the default until another is chosen.
func (p *composerWorktreePicker) chosenBase() string {
	if p.base != "" {
		return p.base
	}
	return p.defaultBase
}

func (p *composerWorktreePicker) shown() composerPlace {
	for _, place := range p.places {
		if place.id == p.place {
			return place
		}
	}
	return composerPlace{}
}

// composerPlaces lists this computer first, once for all of the Project's folders on it,
// then the Project's SSH hosts.
func (d *desktop) composerPlaces(project c.ProjectWithWorktrees) []composerPlace {
	if project.HostBindings == nil || len(*project.HostBindings) == 0 {
		return []composerPlace{{label: d.tr.SshLocal()}}
	}
	var local, remote []composerPlace
	for _, binding := range *project.HostBindings {
		if binding.Host.Kind != "ssh" || binding.Host.ConnectionProfileID == nil {
			if len(local) == 0 {
				local = append(local, composerPlace{id: binding.ID, label: d.tr.SshLocal()})
			}
			continue
		}
		host := *binding.Host.ConnectionProfileID
		remote = append(remote, composerPlace{id: binding.ID, label: d.sshHostLabel(binding), host: host, status: d.sshAuth.connections[host].Status})
	}
	return append(local, remote...)
}

// sshHostLabel names the SSH host of a binding.
func (d *desktop) sshHostLabel(binding c.ProjectHostBinding) string {
	host := *binding.Host.ConnectionProfileID
	if target, ok := d.sshAuth.targets[host]; ok && target.Label != "" {
		return target.Label
	}
	if binding.Label != nil && *binding.Label != "" {
		return *binding.Label
	}
	return host
}

// composerPlaceOf names the place a Worktree is on.
func composerPlaceOf(project c.ProjectWithWorktrees, w c.Worktree, places []composerPlace) string {
	if binding := worktreeBinding(project, w); binding != nil && binding.Host.Kind == "ssh" {
		return binding.ID
	}
	if i := slices.IndexFunc(places, func(p composerPlace) bool { return p.host == "" }); i >= 0 {
		return places[i].id
	}
	return ""
}

// composerRefName is a ref as people name the branch.
func composerRefName(ref string) string {
	if name, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
		return name
	}
	return strings.TrimPrefix(ref, "refs/remotes/")
}

// composerLocalBranch names the local branch that a ref is worked on in.
func composerLocalBranch(ref string) string {
	if remote, ok := strings.CutPrefix(ref, "refs/remotes/"); ok {
		_, name, _ := strings.Cut(remote, "/")
		return name
	}
	return composerRefName(ref)
}

// chatWorktreePicker shows where the Chat runs, its host, Worktree and branch,
// and changes all three in one popup until the first message is sent.
func (d *desktop) chatWorktreePicker(ctx *n.Context, view *chatView, project c.ProjectWithWorktrees, worktree c.Worktree, editable bool, textWidth float32) {
	tr := d.tr
	git := worktreeInGit(project, worktree)
	places := d.composerPlaces(project)
	plan := view.plannedCheckout()
	text, branch, host := composerWorktreeName(project, worktree), "", ""
	if git && worktree.Branch != nil {
		branch = *worktree.Branch
	}
	switch {
	case plan == nil:
	case plan.NewWorktree:
		text, branch = tr.ChatNewWorktree(), composerRefName(plan.Ref)
		if branch == "" {
			branch = composerRefName(d.composerDefaultBase(project, worktree, places))
		}
	default:
		branch = composerLocalBranch(plan.Ref)
	}
	tooltip := ""
	if folders := d.foldersFrom(worktree.ID); folders != nil && plan == nil && (worktree.IsMainWorktree || worktree.Shared()) {
		// The Chat works in all folders, so the name and branch of one would mislead.
		if worktree.IsMainWorktree {
			text = tr.ProjectFoldersCount(len(folders))
		}
		branch, tooltip = "", d.folderBranches(folders)
	}
	icon := func() { drawWorktreeIcon(ctx, git) }
	if view.checkout.preparing {
		text, branch, editable = tr.ChatSwitchingBranch(), "", false
		if plan != nil && plan.NewWorktree {
			text = tr.ChatCreatingWorktree()
		}
		icon = func() { d.theme.Spinner(ctx, text).Size(14, 14).Shrink(0) }
	}
	for _, place := range places {
		if place.host != "" && place.id == composerPlaceOf(project, worktree, places) {
			host = place.label
		}
	}
	// What was picked; the popup reports only that something was.
	target, checkout := worktree.ID, (*c.ChatCheckout)(nil)
	d.chatContextPicker(ctx, view, editable, chatContextPickerOptions{
		key: "worktree", label: tr.ChatChooseWorktree(), host: host, text: text, branch: branch, tooltip: tooltip, textWidth: textWidth, icon: icon,
		fitWidth: func(state *composerContextPicker) u.MorphPopoverFitWidth {
			d.presentComposerWorktrees(&state.worktree, view, project, worktree, places)
			return d.composerWorktreeWidth(ctx, &state.worktree)
		},
		choose: func(string) {
			if target != worktree.ID {
				view.context.choose(target, checkout)
			} else if checkout != nil || plan != nil {
				d.planCheckout(view, checkout)
			}
		},
	}, func(state *composerContextPicker) string {
		p := &state.worktree
		chosen := d.composerWorktreeMenu(ctx, view, state, project)
		if id, ok := strings.CutPrefix(chosen, "worktree:"); ok {
			target = id
		} else if ref, ok := strings.CutPrefix(chosen, "branch:"); ok {
			target, checkout = p.anchor.ID, &c.ChatCheckout{NewWorktree: p.fresh, Ref: ref}
		}
		return chosen
	})
}

// folderBranches lists folders with their branches, a line for each.
func (d *desktop) folderBranches(folders []panelFolder) string {
	lines := make([]string, len(folders))
	for i, folder := range folders {
		lines[i] = folder.name
		if folder.worktree == "" {
			lines[i] += " · " + d.tr.PanelFolderOriginal()
		} else if _, w := d.worktreeByID(folder.worktree); folder.git && w != nil && w.Branch != nil {
			lines[i] += " · " + *w.Branch
		}
	}
	return strings.Join(lines, "\n")
}

// composerWorktreeMenu has one row for each thing that can be chosen, with
// what is in effect. It returns the Worktree or the branch picked in a list.
func (d *desktop) composerWorktreeMenu(ctx *n.Context, view *chatView, state *composerContextPicker, project c.ProjectWithWorktrees) string {
	t, tr, p := d.theme, d.tr, &state.worktree
	if list := p.page + p.flyout.Open; list != p.listed {
		p.listed, p.highlighted, state.query, state.command = list, "", "", u.CommandState{}
	}
	lists := map[string]func(back bool) string{
		composerPlacePanel:  func(back bool) string { return d.composerPlaceList(ctx, view, state, project, back) },
		composerBranchPanel: func(back bool) string { return d.composerBranchList(ctx, state, project, back) },
	}
	menu := n.Column(ctx.Key("menu")).FillWidth().MinWidth(0).TextColor(t.Tokens.Color("popover-foreground")).
		FontSize(t.UIFontSize).FontWeight(400).FixedLineHeight(t.UIFontSize + 6)
	chosen := ""
	menu.Children(func() {
		if list := lists[p.page]; list != nil {
			if menu.Shortcut(0, n.KeyEscape) {
				p.show("", true)
				ctx.Invalidate()
			}
			chosen = list(true)
			return
		}
		// Up and Down go through the rows.
		menu.FocusGroup(n.Vertical)
		opener := func(id string, icon func(), label, value, note string, content func()) {
			row := d.popoverRow(ctx.Key(id), strings.TrimSuffix(label+" · "+value, " · "), func() {
				n.Box(ctx).Width(16).Shrink(0).Center().Children(icon)
				n.Text(ctx, label).Shrink(0).SingleLine()
				n.Row(ctx).Grow(1).MinWidth(0).Gap(6).AlignItems(n.Center).Justify(n.End).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
					if note != "" {
						n.Text(ctx, note).Shrink(0).SingleLine()
					}
					if value != "" {
						n.Text(ctx, value).MinWidth(0).SingleLine()
					}
					if content != nil {
						content()
					}
				})
				n.Icon(ctx, icons.Get("ArrowRight01Icon", false)).Size(14, 14).Shrink(0).AccessHidden(true)
			})
			if id == composerBranchPanel && state.open {
				row.AutoFocus()
			}
			room := t.FlyoutRoom(ctx, row)
			fits := room >= composerFlyoutMinimum
			if !fits && p.flyout.Open == id {
				p.show(id, false)
				ctx.Invalidate()
				return
			}
			if state.open && t.FlyoutRow(ctx, &p.flyout, id, row, true, fits) {
				p.show(id, false)
				ctx.Invalidate()
			}
			if p.flyout.Open != id {
				return
			}
			row.Background(t.Tokens.Color("state-hover"))
			if state.open {
				t.Flyout(ctx, &p.flyout, id, row, min(room, d.composerFlyoutWidth(ctx, p, project, id)), label, func() {
					if picked := lists[id](false); picked != "" {
						chosen = picked
					}
				})
			}
		}
		place := p.shown()
		n.Column(ctx.Key("rows")).FillWidth().Padding(4).Children(func() {
			note := ""
			if !place.reachable() {
				note = d.worktreeSSHStatusLabel(place.status)
			}
			opener(composerPlacePanel, func() { d.composerPlaceIcon(ctx, place) }, tr.WorktreeCreateRunOn(), place.label, note, nil)
			if !p.git {
				return
			}
			label, value := tr.ChatBranch(), d.composerBranchValue(p)
			if p.fresh {
				label = tr.ChatBaseBranch()
			}
			opener(composerBranchPanel, func() { drawBranchIcon(ctx) }, label, value, "", func() {
				if value == "" && p.fresh && p.place == p.current && p.defaultLoading {
					t.Spinner(ctx, tr.NavigationLoadingReferences()).Size(14, 14).Shrink(0)
				}
			})
			d.composerNewWorktreeSwitch(ctx, view, state)
		})
		// Names, or an existing branch checked out instead of a new one.
		if p.fresh && !p.bound {
			n.Box(ctx).FillWidth().Height(1).Background(t.Tokens.Color("edge")).AccessHidden(true)
			n.Column(ctx.Key("custom-worktree")).FillWidth().Padding(4).Children(func() {
				row := d.popoverRow(ctx, tr.ChatCustomWorktree(), func() {
					n.Icon(ctx, icons.Get("Add01Icon", false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("icon"))
					n.Text(ctx, tr.ChatCustomWorktree()).Grow(1).MinWidth(0).SingleLine()
				})
				t.FlyoutRow(ctx, &p.flyout, "custom-worktree", row, false, false)
				if row.Clicked() && state.open {
					state.open = false
					choose, base, binding := view.context.choose, p.base, p.repository.binding
					if binding == "" {
						binding = p.place
					}
					d.openWorktreeCreateFor(project, binding, nil, func(worktree string) { choose(worktree, nil) })
					if base != "" {
						d.startWorktreeCreateFrom(d.worktreeCreate, base)
					}
				}
			})
		}
	})
	return chosen
}

// composerBranchValue is what the Chat starts from as it is. At another place
// nothing is chosen yet.
func (d *desktop) composerBranchValue(p *composerWorktreePicker) string {
	if p.place != p.current {
		return ""
	}
	if p.fresh {
		return composerRefName(p.chosenBase())
	}
	for _, option := range p.worktrees {
		if option.worktree.ID != p.worktreeID {
			continue
		}
		branch := option.branch
		if p.target != "" {
			branch = composerLocalBranch(p.target)
		}
		if len(p.worktrees) > 1 && branch != "" && option.name != branch {
			return option.name + " / " + branch
		}
		return branch
	}
	return ""
}

func (d *desktop) composerPlaceIcon(ctx *n.Context, place composerPlace) {
	icon := "ComputerIcon"
	if place.host != "" {
		icon = "ServerStack01Icon"
	}
	n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).Shrink(0).TextColor(d.theme.Tokens.Color("icon")).AccessHidden(true)
}

// composerListBack leads from a list shown as a page back to the rows.
func (d *desktop) composerListBack(ctx *n.Context, state *composerContextPicker, label string) {
	if d.popoverFooterRow(ctx, "back", "ArrowLeft01Icon", label, false) && state.open {
		state.worktree.show("", true)
		ctx.Invalidate()
	}
	n.Box(ctx).FillWidth().Height(1).Background(d.theme.Tokens.Color("edge")).AccessHidden(true)
}

// composerPlaceList chooses whose Worktrees and branches are offered. Nothing
// moves until one of them is chosen, since another host has its own models.
func (d *desktop) composerPlaceList(ctx *n.Context, view *chatView, state *composerContextPicker, project c.ProjectWithWorktrees, back bool) string {
	t, tr, p := d.theme, d.tr, &state.worktree
	items := make([]u.CommandItem, 0, len(p.places))
	for _, place := range p.places {
		items = append(items, u.CommandItem{ID: "place:" + place.id, Value: place.label, Label: place.label, Disabled: p.bound && place.id != p.current, Content: func() {
			d.composerPlaceIcon(ctx, place)
			n.Text(ctx, place.label).Grow(1).MinWidth(0).SingleLine()
			if place.host != "" {
				n.Text(ctx, d.worktreeSSHStatusLabel(place.status)).Shrink(0).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
			}
			if place.id == p.place {
				n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(16, 16).Shrink(0)
			}
		}})
	}
	state.highlight("place:"+p.place, items)
	chosen := t.Command(ctx.Key("places"), &state.command, &state.query, items, u.CommandOptions{
		Label: tr.WorktreeCreateRunOn(), NoInput: true, Inline: true, Loop: true, MaxHeight: 320, PreserveFocus: !state.open,
		Focus: p.flyout.Refocus(), Back: func() { p.show("", true); ctx.Invalidate() },
		BeforeList: func() {
			if back {
				d.composerListBack(ctx, state, tr.WorktreeCreateRunOn())
			}
		},
		AfterList: func() {
			if p.bound {
				d.composerBoundNotice(ctx)
				return
			}
			if d.popoverFooterAction(ctx, "add-host", "Add01Icon", tr.WorktreeCreateAddSsh()) && state.open {
				state.open = false
				choose := view.context.choose
				var checkout *c.ChatCheckout
				if p.fresh {
					checkout = &c.ChatCheckout{NewWorktree: true}
				}
				d.openSSHProjectFor(project, func(worktree string) { choose(worktree, checkout) })
			}
		},
	})
	id, ok := strings.CutPrefix(chosen, "place:")
	if !ok || !state.open {
		return ""
	}
	if !p.git {
		// Without branches the place is all there is to choose.
		for _, w := range project.Worktrees {
			if w.Availability == "available" && !w.Beside() && composerPlaceOf(project, w, p.places) == id {
				return "worktree:" + w.ID
			}
		}
		return ""
	}
	p.place = id
	// What to start from there is what takes the Chat to another place.
	list := ""
	if id != p.current {
		list = composerBranchPanel
	}
	p.show(list, !back)
	ctx.Invalidate()
	return ""
}

// composerBoundNotice says why the rest of the popup cannot be chosen.
func (d *desktop) composerBoundNotice(ctx *n.Context) {
	n.Text(ctx, d.tr.ChatWorktreeMoveBlocked()).FillWidth().Padding(8, 14).Wrap().
		FontSize(d.theme.CaptionFontSize()).TextColor(d.theme.Tokens.Color("muted-foreground"))
}

// highlight begins a list at the choice in effect, so Return keeps it until
// the person moves elsewhere. The list of another place, which does not have
// it, begins at its first row.
func (s *composerContextPicker) highlight(chosen string, items []u.CommandItem) {
	if s.query == "" && s.worktree.highlighted != chosen && slices.ContainsFunc(items, func(item u.CommandItem) bool { return item.ID == chosen }) {
		s.worktree.highlighted, s.command.Selected = chosen, chosen
	}
}

// composerBranchItems lists every branch once. One that a Worktree of the
// place has checked out is under that Worktree and leads to it; the anchor can
// be switched to the others, which no other Worktree has. A new Worktree can
// start from any of them.
func (d *desktop) composerBranchItems(ctx *n.Context, p *composerWorktreePicker, project c.ProjectWithWorktrees) (items []u.CommandItem, headings map[string]string, chosen string) {
	tr := d.tr
	headings = map[string]string{}
	add := func(id, group, title, detail string, disabled bool, keywords ...string) {
		items = append(items, u.CommandItem{ID: id, Group: group, Value: title, Label: title, Keywords: keywords, Disabled: disabled, Content: func() {
			n.Text(ctx, title).Grow(1).MinWidth(0).SingleLine()
			if detail != "" {
				n.Text(ctx, detail).MinWidth(0).MaxWidthPercent(50).SingleLine().TextColor(d.theme.Tokens.Color("muted-foreground"))
			}
			if id == chosen {
				n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(16, 16).Shrink(0)
			}
		}})
	}
	var rows []c.SourceControlBranch
	if p.branches != nil {
		rows = p.branches.rows
	}
	if p.fresh {
		chosen = "branch:" + p.chosenBase()
		if p.defaultBase != "" {
			add("branch:"+p.defaultBase, "", composerRefName(p.defaultBase), tr.ChatDefaultBranch(), false)
		}
		for _, kind := range []string{"local", "remote"} {
			for _, ref := range rows {
				if ref.Kind == kind && ref.FullName != p.defaultBase {
					add("branch:"+ref.FullName, "", ref.Name, "", false)
				}
			}
		}
		return items, headings, chosen
	}
	const others = "others"
	if p.anchor != nil {
		headings[others] = tr.ChatSwitchWorktreeTo(composerWorktreeName(project, *p.anchor))
	}
	chosen = "worktree:" + p.worktreeID
	if p.target != "" {
		chosen = "branch:" + p.target
	}
	listed := map[string]bool{}
	for _, option := range p.worktrees {
		group := others
		if len(p.worktrees) > 1 {
			group = option.worktree.ID
			headings[group] = option.name
		}
		if composerRepositoryFor(project, option.worktree) == p.repository {
			listed[option.branch] = true
		}
		title := option.branch
		if title == "" { // A plain folder beside the repositories.
			title = option.name
		}
		add("worktree:"+option.worktree.ID, group, title, "", p.bound && option.worktree.ID != p.worktreeID, option.name, option.path)
	}
	// A branch that a Worktree of the repository has checked out is listed above.
	eachSwitchableBranch(rows, func(ref c.SourceControlBranch) {
		if ref.Kind == "local" && listed[ref.Name] {
			return
		}
		detail := ""
		if ref.Occupied {
			detail = tr.SourceControlCheckedOut()
		}
		add("branch:"+ref.FullName, others, ref.Name, detail, ref.Occupied)
	})
	return items, headings, chosen
}

// composerBranchList chooses what the Chat starts from.
func (d *desktop) composerBranchList(ctx *n.Context, state *composerContextPicker, project c.ProjectWithWorktrees, back bool) string {
	t, tr, p := d.theme, d.tr, &state.worktree
	place := p.shown()
	label, placeholder := tr.ChatBranch(), tr.ChatSearchBranches()
	if p.fresh {
		label, placeholder = tr.ChatBaseBranch(), tr.ChatSearchBaseBranches()
	}
	items, headings, chosen := d.composerBranchItems(ctx, p, project)
	state.highlight(chosen, items)
	loading := p.fresh && p.defaultLoading || p.branches == nil || p.branches.loading
	failed := p.branches != nil && p.branches.err != nil
	return t.Command(ctx.Key("branches"), &state.command, &state.query, items, u.CommandOptions{
		Virtualize: true, Label: label, Placeholder: placeholder, Empty: tr.ChatNoBranches(),
		Inline: true, Loop: true, MaxHeight: 320, PreserveFocus: !state.open, HideEmpty: !place.reachable() || loading || failed,
		Focus: p.flyout.Refocus(), Back: func() { p.show("", true); ctx.Invalidate() },
		GroupView:        func(ctx *n.Context, group string) n.Element { return t.CommandGroup(ctx, headings[group]) },
		GroupDescription: func(group string) string { return headings[group] },
		BeforeInput: func() {
			if back {
				d.composerListBack(ctx, state, label)
			}
		},
		AfterList: func() {
			if p.bound && !p.fresh && len(p.worktrees) > 1 {
				d.composerBoundNotice(ctx)
			}
			switch {
			case place.status == "connecting":
				n.Row(ctx).FillWidth().Height(48).Center().Children(func() { t.Spinner(ctx, tr.SshStatusConnecting()) })
			case !place.reachable():
				if d.popoverFooterAction(ctx, "connect", "Link01Icon", tr.SshConnect()) && state.open {
					d.connectSSHHost(place.host, false)
				}
			case failed:
				n.Box(ctx).FillWidth().Padding(4, 14, 10).Children(func() {
					d.errorNotice(ctx, p.branches.err, "userErrors.project")
				})
				if d.popoverFooterAction(ctx, "retry-branches", "RefreshIcon", tr.NavigationRetryAgents()) && state.open && p.anchor != nil {
					d.refreshComposerBranches(p.repository, project, *p.anchor)
				}
			case loading && (p.branches == nil || len(p.branches.rows) == 0):
				// Only until there are branches: a refresh, as after each Git
				// change, must not move the rows.
				n.Row(ctx).FillWidth().Height(48).Center().Children(func() { t.Spinner(ctx, tr.NavigationLoadingReferences()) })
			}
		},
	})
}

// composerNewWorktreeSwitch turns a Worktree of its own on for the Chat. The
// default branch is its base until another is chosen, so it can be sent at once.
func (d *desktop) composerNewWorktreeSwitch(ctx *n.Context, view *chatView, state *composerContextPicker) {
	t, tr, p := d.theme, d.tr, &state.worktree
	before := p.fresh
	row := n.Row(ctx.Key("new-worktree")).FillWidth().Height(40).PaddingX(10).Gap(10).AlignItems(n.Center)
	row.Children(func() {
		n.Box(ctx).Width(16).Shrink(0).Center().Children(func() { drawWorktreeIcon(ctx, true) })
		label := n.Text(ctx, tr.ChatNewWorktree()).Grow(1).MinWidth(0).SingleLine().Unselectable().Cursor(t.ActionCursor(false))
		t.Switch(ctx, &p.fresh, u.SwitchOptions{Label: tr.ChatNewWorktree(), Disabled: !state.open}).LabelledBy(label)
	})
	t.FlyoutRow(ctx, &p.flyout, "new-worktree", row, false, false)
	if p.fresh != before {
		if p.place == p.current {
			var checkout *c.ChatCheckout
			if p.fresh {
				checkout = &c.ChatCheckout{NewWorktree: true}
			}
			d.planCheckout(view, checkout)
		}
		ctx.Invalidate()
	}
}

const composerFlyoutMinimum = 240

func (d *desktop) composerTextWidth(ctx *n.Context, text string) float32 {
	width, _ := ctx.MeasureText(0, n.Span{Text: text, Font: d.theme.UIFont, Size: d.theme.UIFontSize, Weight: 400})
	return width
}

func (d *desktop) composerWorktreeWidth(ctx *n.Context, p *composerWorktreePicker) u.MorphPopoverFitWidth {
	const (
		minimum, maximum = 280, 460
		rowInset         = 2 + 8 + 20 + 16 + 10 // border, paddings, icon, gap
		valueInset       = 10 + 10 + 14         // gaps, arrow
	)
	measure := func(text string) float32 { return d.composerTextWidth(ctx, text) }
	// Both labels of the branch row count, so the switch does not resize the
	// popup under the pointer for them.
	width := rowInset + max(measure(d.tr.ChatBranch()), measure(d.tr.ChatBaseBranch())) + valueInset + measure(d.composerBranchValue(p))
	if place := p.shown(); place.host != "" {
		row := rowInset + measure(d.tr.WorktreeCreateRunOn()) + valueInset + measure(place.label)
		if !place.reachable() {
			row += 6 + measure(d.worktreeSSHStatusLabel(place.status))
		}
		width = max(width, row)
	}
	return u.MorphPopoverFitWidth{Min: minimum, Max: maximum, Content: width}
}

// composerFlyoutWidth fits the rows of a list, virtualized ones included,
// independently of the search.
func (d *desktop) composerFlyoutWidth(ctx *n.Context, p *composerWorktreePicker, project c.ProjectWithWorktrees, list string) float32 {
	const (
		maximum = 420
		inset   = 2 + 8 + 24      // border, group and option padding
		check   = 12 + 16         // gap, tick
		icon    = 16 + 12         // icon, gap
		search  = 2 + 40 + 12 + 4 // border, paddings
	)
	t, tr := d.theme, d.tr
	measure := func(text string) float32 { return d.composerTextWidth(ctx, text) }
	width := float32(composerFlyoutMinimum)
	if list == composerPlacePanel {
		width = max(width, inset+icon+measure(tr.WorktreeCreateAddSsh()))
		for _, place := range p.places {
			row := inset + icon + measure(place.label) + check
			if place.host != "" {
				row += 12 + measure(d.worktreeSSHStatusLabel(place.status))
			}
			width = max(width, row)
		}
		return min(width, maximum)
	}
	width = max(width, search+measure(tr.ChatSearchBranches()), search+measure(tr.ChatSearchBaseBranches()))
	for _, option := range p.worktrees {
		width = max(width, inset+measure(option.name), inset+measure(option.branch)+check)
	}
	if p.anchor != nil && !p.fresh {
		width = max(width, inset+measure(tr.ChatSwitchWorktreeTo(composerWorktreeName(project, *p.anchor))))
	}
	if refs := p.branches; refs != nil {
		// Measured once per update of the repository's branches.
		if refs != p.measured || p.measuredFont != t.UIFont || p.measuredFontPix != t.UIFontSize {
			p.measured, p.measuredFont, p.measuredFontPix, p.measuredWidth = refs, t.UIFont, t.UIFontSize, 0
			for _, ref := range refs.rows {
				if p.measuredWidth >= maximum {
					break
				}
				p.measuredWidth = max(p.measuredWidth, inset+measure(ref.Name)+check)
			}
		}
		width = max(width, p.measuredWidth)
		if p.fresh {
			// Any of them can turn out to be the default, which is known later.
			width = max(width, p.measuredWidth+12+measure(tr.ChatDefaultBranch()))
		}
	}
	return min(width, maximum)
}

func composerRepositoryFor(project c.ProjectWithWorktrees, worktree c.Worktree) composerRepository {
	key := composerRepository{project: project.Project.ID}
	if binding := worktreeBinding(project, worktree); binding != nil {
		key.binding, key.root = binding.ID, binding.RootPath
	} else {
		// Without a resolved binding, do not share refs across checkouts.
		key.worktree, key.root = worktree.ID, worktree.Path
	}
	return key
}

// Keep only data here: the exiting popup rebuilds its views with the current
// MyGo context, but continues to use the last presented choices.
func (d *desktop) presentComposerWorktrees(p *composerWorktreePicker, view *chatView, project c.ProjectWithWorktrees, current c.Worktree, places []composerPlace) {
	plan := view.plannedCheckout()
	if plan == nil {
		plan = &c.ChatCheckout{}
	}
	p.places, p.worktreeID, p.current = places, current.ID, composerPlaceOf(project, current, places)
	p.git, p.bound = worktreeInGit(project, current), view.presentedDraft().worktreeBound
	if !p.ready {
		p.ready, p.place = true, p.current
	}
	if !slices.ContainsFunc(places, func(place composerPlace) bool { return place.id == p.place }) {
		p.place = p.current
	}
	p.target, p.base = "", ""
	if p.place == p.current {
		// Here the switch and the branch are the Chat's own; elsewhere the
		// switch only decides what is listed, until something is chosen there.
		if p.fresh = plan.NewWorktree; p.fresh {
			p.base = plan.Ref
		} else {
			p.target = plan.Ref
		}
	}
	p.worktrees, p.anchor = p.worktrees[:0], nil
	for _, w := range project.Worktrees {
		if w.Availability != "available" || w.Beside() || composerPlaceOf(project, w, places) != p.place {
			continue
		}
		option := composerWorktreeOption{worktree: w, name: composerWorktreeName(project, w), path: worktreeDisplayPath(project, w)}
		if w.Branch != nil && *w.Branch != "" {
			option.branch = *w.Branch
		} else if p.git && w.Head != nil && *w.Head != "" {
			option.branch = d.tr.SourceControlDetachedHead()
		}
		// The first is where a new Chat usually goes, so Return picks it.
		p.worktrees = append(p.worktrees, option)
		if p.anchor == nil {
			p.anchor = &w
		}
	}
	if p.place == p.current {
		p.anchor = &current
	}
	if !p.git || p.anchor == nil {
		p.repository, p.branches, p.defaultBase, p.defaultLoading = composerRepository{}, nil, "", false
		return
	}
	key := composerRepositoryFor(project, *p.anchor)
	changed := p.repository != key
	p.repository = key
	// Looking at a host never connects to it; that asks the person to sign in.
	if p.shown().reachable() {
		if cached := d.chat.composerBranches[key]; changed || cached == nil || cached.dirty {
			d.refreshComposerBranches(key, project, *p.anchor)
		}
		if p.fresh && p.defaultAsked != key {
			p.defaultAsked = key
			d.loadComposerBase(key)
		}
	}
	p.branches, p.defaultBase, p.defaultLoading = d.chat.composerBranches[key], "", false
	if base := d.chat.composerBases[key]; base != nil {
		p.defaultBase, p.defaultLoading = base.ref, base.loading
	}
}
