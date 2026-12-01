package main

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// chatComposerContext says whether the Composer's Project and Worktree
// pickers may change where the Chat runs. choose moves an unsent Chat and,
// like every move, does nothing while transient work such as a draft save is
// in flight; reason explains a locked picker.
type chatComposerContext struct {
	choose func(worktree string)
	reason string
}

type composerBranchList struct {
	worktree       string
	rows           []c.SourceControlBranch
	remote         []c.SourceControlBranch
	remoteExpanded bool
	loading        bool
	err            error
}

type composerContextPicker struct {
	branches *composerBranchList
	open     bool
	motion   u.MorphPopoverState
	command  u.CommandState
	query    string
}

// Keep the Worktree label stable when its checked-out branch changes.
func composerWorktreeName(project c.ProjectWithWorktrees, w c.Worktree) string {
	if w.DisplayName != nil && *w.DisplayName != nil && **w.DisplayName != "" {
		return **w.DisplayName
	}
	if project.Project.VCS == "git" && w.IsMainWorktree {
		return "main"
	}
	return filepath.Base(w.Path)
}

// chatComposerContextPickers shows the Chat's Project and Worktree under the
// Composer's left edge. They change it only before the first message.
// width is the Composer's; narrower lanes shorten the names, then show only
// the icons, Worktree first.
func (d *desktop) chatComposerContextPickers(ctx *n.Context, view *chatView, width float32) {
	thread := view.snapshot.Thread
	project, worktree := d.worktreeByID(thread.WorktreeID)
	if project == nil {
		return
	}
	// Only whether the Chat may move decides how the pickers look. A draft
	// save after each pause in typing is busy for a moment; reacting to it
	// would flash the triggers between editable and locked.
	editable := view.context.choose != nil && view.context.reason == ""
	projectText, worktreeText := float32(200), float32(200)
	if composerNarrow(width) {
		projectText, worktreeText = 140, 140
	}
	if width > 0 && width < 520 {
		worktreeText = 0
	}
	if width > 0 && width < 420 {
		projectText = 0
	}
	n.Row(ctx.Key("composer-context")).Shrink(1).MinWidth(0).Gap(2).AlignItems(n.Center).Children(func() {
		d.chatProjectPicker(ctx, view, *project, editable, projectText)
		if worktree != nil {
			d.chatWorktreePicker(ctx, view, *project, *worktree, editable, worktreeText)
		}
	})
}

// composerNarrowWidth is the Composer width below which its footer
// controls shorten their labels.
const composerNarrowWidth = 620

// composerNarrow reports a measured Composer narrower than
// composerNarrowWidth; an unmeasured one is not narrow.
func composerNarrow(width float32) bool { return width > 0 && width < composerNarrowWidth }

// chatContextChip keeps the Worktree and its checked-out branch in one picker.
func (d *desktop) chatContextChip(ctx *n.Context, o chatContextPickerOptions, editable, open bool) n.Element {
	chip := d.composerChip(ctx, o.key, o.label+" · "+o.value(), editable, open).HasPopup(n.PopupDialog).Expanded(open)
	chip.Children(func() {
		o.icon()
		if o.textWidth > 0 {
			names := n.Row(ctx).MinWidth(0).MaxWidth(o.textWidth).Gap(4).AlignItems(n.Center)
			names.Children(func() {
				n.Text(ctx, o.text).MinWidth(0).SingleLine()
				if o.branch != "" {
					n.Text(ctx, "/").Shrink(0).TextColor(d.theme.Tokens.Color("faint-foreground")).AccessHidden(true)
					n.Icon(ctx, icons.Get("GitBranchIcon", false)).Size(14, 14).Shrink(0).AccessHidden(true)
					n.Text(ctx, o.branch).MinWidth(0).SingleLine()
				}
			})
		}
		if editable {
			n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(14, 14).Shrink(0)
		}
	})
	return chip
}

// composerFooterFontSize is the one text size of every control under the
// Composer, so its pickers read as a single quiet row.
func composerFooterFontSize(t *u.Theme) float32 { return t.SmallFontSize() }

const composerFooterControlHeight = 28

// chatConfigurationSkeletons reserve the same height as the small footer controls.
func (d *desktop) chatConfigurationSkeletons(ctx *n.Context) {
	const height = 16
	const inset = (composerFooterControlHeight - height) / 2
	d.theme.Skeleton(ctx.Key("model-skeleton")).Size(112, height).Margin(inset, 6)
	d.theme.Skeleton(ctx.Key("mode-skeleton")).Size(88, height).Margin(inset, 6)
}

// composerFooterForeground is the shared text color of the controls under the
// Composer: muted at rest, full strength while hovered, focused or open.
func composerFooterForeground(t *u.Theme, active bool) n.Color {
	if active {
		return t.Tokens.Color("foreground")
	}
	return t.Tokens.Color("muted-foreground")
}

// composerChip is the borderless control under the Composer's left edge.
// An enabled one fills on hover, keyboard focus or while its popup is open; a
// disabled one reads as plain text.
func (d *desktop) composerChip(ctx *n.Context, key, label string, enabled, open bool) n.Element {
	t := d.theme
	chip := t.ButtonBase(ctx, !enabled).Key(key).Label(label).DimDisabled(false).
		MinWidth(0).Height(composerFooterControlHeight).PaddingX(8).Gap(6).Radius(u.RadiusFull).Background(n.Transparent).
		TextColor(composerFooterForeground(t, false)).FontSize(composerFooterFontSize(t)).FontWeight(400)
	if enabled && (chip.Hovered() || chip.FocusVisible() || open) {
		chip.Background(t.Tokens.Color("state-hover")).TextColor(composerFooterForeground(t, true))
	}
	return chip
}

// chatContextPickerOptions describe one of the Composer's context pickers:
// its chip, the popup width and what choosing an item does.
type chatContextPickerOptions struct {
	key, label   string
	icon         func()
	text, branch string
	textWidth    float32
	width        float32
	choose       func(id string)
}

func (o chatContextPickerOptions) value() string {
	if o.branch != "" {
		return o.text + " / " + o.branch
	}
	return o.text
}

// chatContextPicker is a chip that opens a searchable list above the
// Composer. list draws the popup and returns the chosen item's ID, if any.
func (d *desktop) chatContextPicker(ctx *n.Context, view *chatView, editable bool, o chatContextPickerOptions, list func(state *composerContextPicker) string) {
	t := d.theme
	anchor := n.Box(ctx.Key(o.key + "-picker")).Shrink(1).MinWidth(0)
	state := n.Local(anchor, "picker", func() composerContextPicker { return composerContextPicker{} })
	if !editable {
		state.open = false
	}
	anchor.Children(func() {
		chip := d.chatContextChip(ctx, o, editable, state.open)
		if o.key == "project" {
			if !editable && view.context.reason != "" {
				t.Tooltip(ctx, chip, o.text+"\n"+view.context.reason)
			} else if o.textWidth == 0 {
				t.Tooltip(ctx, chip, o.text)
			}
		}
		if editable && chip.Clicked() {
			state.open, state.query = !state.open, ""
			state.branches = nil
		}
		popupRendered := false
		t.MorphPopover(ctx, &state.motion, chip, &state.open, o.width, o.label, func() {
			popupRendered = true
			if chosen := list(state); chosen != "" {
				state.open = false
				chip.Focus()
				o.choose(chosen)
			}
		}, u.MorphPopoverOptions{Above: true, Radius: u.RadiusXL, CollisionPadding: 8, TrapFocus: true, Unpadded: true})
		if !state.open && !popupRendered {
			state.branches = nil
		}
	})
}

func (d *desktop) chatProjectPicker(ctx *n.Context, view *chatView, project c.ProjectWithWorktrees, editable bool, textWidth float32) {
	t, tr := d.theme, d.tr
	d.chatContextPicker(ctx, view, editable, chatContextPickerOptions{
		key: "project", label: tr.ChatChooseProject(), text: project.Project.Name, textWidth: textWidth, width: 300,
		icon: func() { d.projectMark(ctx, project.Project.ID, project.Project.IconPreference, false) },
		choose: func(id string) {
			if id == project.Project.ID {
				return
			}
			for _, p := range d.data.Projects {
				if p.Project.ID == id {
					if w := d.projectChatWorktree(p); w != nil {
						view.context.choose(w.ID)
					}
				}
			}
		},
	}, func(state *composerContextPicker) string {
		items := []u.CommandItem{}
		for _, p := range d.data.Projects {
			if d.projectChatWorktree(p) == nil {
				continue
			}
			folder := filepath.Base(p.Project.RootPath)
			current := p.Project.ID == project.Project.ID
			items = append(items, u.CommandItem{ID: p.Project.ID, Value: p.Project.Name + " " + folder, Group: tr.NavigationProjects(), Label: p.Project.Name, Content: func() {
				d.projectMark(ctx, p.Project.ID, p.Project.IconPreference, false)
				n.Row(ctx).Grow(1).MinWidth(0).Gap(6).AlignItems(n.Center).Children(func() {
					n.Text(ctx, p.Project.Name).MinWidth(0).SingleLine()
					if folder != p.Project.Name {
						n.Text(ctx, folder).MinWidth(0).SingleLine().TextColor(t.Tokens.Color("faint-foreground"))
					}
				})
				if current {
					n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(16, 16).Shrink(0)
				}
			}})
		}
		return t.Command(ctx, &state.command, &state.query, items, u.CommandOptions{
			Label: tr.ChatChooseProject(), Placeholder: tr.ChatSearchProjects(), Empty: tr.ProjectAddNoMatches(), Inline: true, Loop: true, MaxHeight: 320,
			AfterList: func() {
				if d.popoverFooterAction(ctx, "add-project", "Add01Icon", tr.NavigationAddProject()) {
					state.open = false
					d.openProject()
				}
			},
		})
	})
}

func (d *desktop) chatWorktreePicker(ctx *n.Context, view *chatView, project c.ProjectWithWorktrees, worktree c.Worktree, editable bool, textWidth float32) {
	t, tr := d.theme, d.tr
	icon := "GitBranchIcon"
	worktreeIcon, branch := "SplitIcon", ""
	// The stock split points up; orient it from left to right in the picker.
	rotation := float32(90)
	if project.Project.VCS != "git" {
		icon, worktreeIcon = "Folder01Icon", "Folder01Icon"
		rotation = 0
	} else if worktree.Branch != nil {
		branch = *worktree.Branch
	}
	drawWorktreeIcon := func(ctx *n.Context) {
		n.Icon(ctx, icons.Get(worktreeIcon, false)).Size(14, 14).Shrink(0).Rotate(rotation).AccessHidden(true)
	}
	d.chatContextPicker(ctx, view, editable, chatContextPickerOptions{
		key: "worktree", label: tr.ChatChooseWorktree(), text: composerWorktreeName(project, worktree), branch: branch, textWidth: textWidth, width: 420,
		icon: func() { drawWorktreeIcon(ctx) },
		choose: func(id string) {
			ref := c.WorktreeCreateReference{FullName: id}
			switch {
			case strings.HasPrefix(id, "refs/heads/"):
				ref.Kind, ref.Name = "local", strings.TrimPrefix(id, "refs/heads/")
			case strings.HasPrefix(id, "refs/remotes/"):
				ref.Kind, ref.Name = "remote", strings.TrimPrefix(id, "refs/remotes/")
			default:
				if id != worktree.ID {
					view.context.choose(id)
				}
				return
			}
			binding := ""
			if worktree.BindingID != nil {
				binding = *worktree.BindingID
			}
			d.openWorktreeCreateFor(project, binding, &ref, view.context.choose)
		},
	}, func(state *composerContextPicker) string {
		items := []u.CommandItem{}
		type groupHeader struct{ name, path, description string }
		groups := make(map[string]groupHeader)
		searching := strings.TrimSpace(state.query) != ""
		branchGroup := worktree.ID
		if project.Project.VCS == "git" && state.open {
			if state.branches == nil || state.branches.worktree != worktree.ID {
				state.branches = d.loadComposerBranches(project, worktree)
			}
			// Unchecked branches belong to the repository shared by the Worktrees on this host.
			binding := worktreeBinding(project, worktree)
			for _, w := range project.Worktrees {
				if w.IsMainWorktree && w.Availability == "available" && worktreeBinding(project, w) == binding {
					branchGroup = w.ID
					break
				}
			}
		}
		for _, w := range project.Worktrees {
			if w.Availability != "available" {
				continue
			}
			name, path := composerWorktreeName(project, w), worktreeDisplayPath(project, w)
			description := name + " · " + path
			title := name
			if w.Branch != nil && *w.Branch != "" {
				title = *w.Branch
			} else if project.Project.VCS == "git" && w.Head != nil && *w.Head != "" {
				title = tr.SourceControlDetachedHead()
			}
			badge, status := "", ""
			if binding := worktreeBinding(project, w); binding != nil && binding.Host.ConnectionProfileID != nil {
				badge = "remote"
				host := *binding.Host.ConnectionProfileID
				if binding.Label != nil && *binding.Label != "" {
					host = *binding.Label
				}
				description += " · SSH · " + host
				status = d.sshAuth.connections[*binding.Host.ConnectionProfileID].Status
			}
			groups[w.ID] = groupHeader{name, path, description}
			current := w.ID == worktree.ID
			items = append(items, u.CommandItem{ID: w.ID, Group: w.ID, Value: title, Keywords: []string{name, path, w.Path}, Label: title, Content: func() {
				// Align the branch icon with the Worktree name while keeping the whole row clickable.
				n.Box(ctx).Margin(0, 0, 0, 18).Shrink(0).Children(func() {
					d.sidebarBadgedIcon(ctx, func() n.Element { return n.Icon(ctx, icons.Get(icon, false)) }, badge, status)
				})
				n.Text(ctx, title).Grow(1).MinWidth(0).SingleLine()
				if badge == "remote" {
					n.Text(ctx, "SSH · "+d.worktreeSSHStatusLabel(status)).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
				}
				if current {
					n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(16, 16).Shrink(0)
				}
			}})
			if w.ID != branchGroup || state.branches == nil || state.branches.worktree != worktree.ID {
				continue
			}
			addBranch := func(ref c.SourceControlBranch, keywords []string) {
				items = append(items, u.CommandItem{ID: ref.FullName, Group: w.ID, Value: ref.Name, Keywords: keywords, Label: ref.Name, Content: func() {
					n.Box(ctx).Margin(0, 0, 0, 18).Shrink(0).Children(func() {
						n.Icon(ctx, icons.Get(icon, false)).Size(14, 14).AccessHidden(true)
					})
					n.Text(ctx, ref.Name).Grow(1).MinWidth(0).SingleLine()
				}})
			}
			for _, ref := range state.branches.rows {
				if ref.Kind == "local" && !ref.Current && !ref.Occupied && ref.CheckedOutWorktreeID == nil {
					addBranch(ref, []string{name, path, w.Path})
				}
			}
			branches := state.branches
			if len(branches.remote) == 0 {
				continue
			}
			if !searching {
				label := tr.SourceControlRemoteBranches()
				items = append(items, u.CommandItem{ID: composerRemoteDisclosure, Group: w.ID, Value: label, Label: label, Content: func() {
					chevron := "ArrowRight01Icon"
					if branches.remoteExpanded {
						chevron = "ArrowDown01Icon"
					}
					n.Icon(ctx, icons.Get(chevron, false)).MarginStart(18).Size(14, 14).Shrink(0).AccessHidden(true)
					n.Text(ctx, label).SingleLine()
				}})
			}
			if searching || branches.remoteExpanded {
				for _, ref := range branches.remote {
					addBranch(ref, nil)
				}
			}
		}
		chosen := t.Command(ctx, &state.command, &state.query, items, u.CommandOptions{
			Virtualize: true, Label: tr.ChatChooseWorktree(), Placeholder: tr.ChatSearchWorktrees(), Empty: tr.ChatNoWorktrees(), Inline: true, Loop: true, MaxHeight: 320,
			GroupDescription: func(id string) string {
				return groups[id].description
			},
			GroupView: func(ctx *n.Context, id string) n.Element {
				info := groups[id]
				group := t.CommandGroup(ctx, "").Label(info.description)
				group.Children(func() {
					header := n.Row(ctx).FillWidth().AlignItems(n.Center).Gap(8).Padding(6, 8).FontSize(t.CaptionFontSize())
					header.Children(func() {
						drawWorktreeIcon(ctx)
						n.Text(ctx, info.name).MinWidth(0).SingleLine().FontWeight(500)
						n.Text(ctx, info.path).MinWidth(0).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
					})
				})
				return group
			},
			AfterList: func() {
				if project.Project.VCS != "git" {
					return
				}
				if refs := state.branches; refs != nil {
					if refs.loading {
						t.Spinner(ctx, tr.NavigationLoadingReferences())
					} else if refs.err != nil {
						t.FieldError(ctx, tr.UserError(refs.err, "userErrors.project"))
						if d.popoverFooterAction(ctx, "retry-branches", "RefreshIcon", tr.NavigationRetryAgents()) {
							state.branches = d.loadComposerBranches(project, worktree)
						}
					}
				}
				// Pinned under the list: a new branch, or an existing one checked
				// out, gets its own Worktree; the unsent Chat then moves into it.
				if d.popoverFooterAction(ctx, "create-branch", "Add01Icon", tr.ChatCreateOrCheckoutBranch()) {
					state.open = false
					d.openWorktreeCreateFor(project, "", nil, view.context.choose)
				}
			},
		})
		if searching != (strings.TrimSpace(state.query) != "") {
			ctx.Invalidate()
		}
		if chosen == composerRemoteDisclosure {
			state.branches.remoteExpanded = !state.branches.remoteExpanded
			ctx.Invalidate()
			return ""
		}
		return chosen
	})
}

const composerRemoteDisclosure = "composer:remote-branches"

// Remote-tracking refs already represented by a local tracking branch are redundant.
func composerUntrackedRemoteBranches(rows []c.SourceControlBranch) []c.SourceControlBranch {
	tracked := make(map[string]bool)
	for _, ref := range rows {
		if ref.Kind == "local" && ref.Upstream != nil {
			tracked[*ref.Upstream] = true
		}
	}
	var remote []c.SourceControlBranch
	for _, ref := range rows {
		if ref.Kind == "remote" && !tracked[ref.Name] {
			remote = append(remote, ref)
		}
	}
	return remote
}

// Each opening owns its result so late replies cannot replace another Worktree's branches.
func (d *desktop) loadComposerBranches(project c.ProjectWithWorktrees, worktree c.Worktree) *composerBranchList {
	result := &composerBranchList{worktree: worktree.ID, loading: true}
	var hosts []string
	if project.HostBindings != nil && worktree.BindingID != nil {
		hosts = worktreeCreateHosts(*project.HostBindings, *worktree.BindingID)
	}
	release := d.authorizeSSH(hosts)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
		defer cancel()
		var rows []c.SourceControlBranch
		divergence := false
		err := d.client.Request(ctx, "git.branches", c.SourceControlRequest{WorktreeID: worktree.ID, IncludeDivergence: &divergence}, &rows)
		remote := composerUntrackedRemoteBranches(rows)
		mygo.RunOnMain(func() {
			release()
			result.rows, result.remote, result.err, result.loading = rows, remote, err, false
			d.window.Invalidate()
		})
	}()
	return result
}

// popoverFooterAction is an action pinned under a picker's list, set apart by
// a divider like every footer action, such as adding a Project. It reports a
// click.
func (d *desktop) popoverFooterAction(ctx *n.Context, key, icon, label string) bool {
	t := d.theme
	n.Box(ctx).FillWidth().Height(1).Background(t.Tokens.Color("edge")).AccessHidden(true)
	action := t.ButtonBase(ctx, false).Key(key).Label(label).FillWidth().Height(40).
		Margin(4).PaddingX(10).Gap(10).Radius(u.RadiusLG).AlignItems(n.Center).Background(n.Transparent)
	if action.Hovered() || action.FocusVisible() {
		action.Background(t.Tokens.Color("state-hover"))
	}
	action.Children(func() {
		n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("muted-foreground"))
		n.Text(ctx, label).Grow(1).MinWidth(0).SingleLine()
	})
	return action.Clicked()
}
