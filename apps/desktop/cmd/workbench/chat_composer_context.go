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
	rows, remote   []c.SourceControlBranch
	requested      time.Time
	loading, dirty bool
	err            error
}

type composerRepository struct {
	project, binding, root, worktree string
}

type composerWorktreeOption struct {
	worktree                               c.Worktree
	name, path, description, title, status string
	remote                                 bool
}

type composerContextPicker struct {
	open, remoteExpanded bool
	motion               u.MorphPopoverState
	command              u.CommandState
	query                string
	projects             []c.Project
	projectID            string
	worktrees            []composerWorktreeOption
	worktreeID           string
	repository           composerRepository
	branchGroup          string
	checkedOut           map[string]bool
	git                  bool
	branches             *composerBranchList
	measuredBranches     *composerBranchList
	branchWidth          float32
	widthFont            string
	widthFontSize        float32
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

// drawWorktreeIcon is the Worktree glyph wherever a Worktree is named: a
// split for a Git checkout, a folder otherwise.
func drawWorktreeIcon(ctx *n.Context, git bool) {
	worktreeIcon, rotation := "Folder01Icon", float32(0)
	if git {
		// The stock split points up; orient it from left to right.
		worktreeIcon, rotation = "SplitIcon", 90
	}
	n.Icon(ctx, icons.Get(worktreeIcon, false)).Size(14, 14).Shrink(0).Rotate(rotation).AccessHidden(true)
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
	// A Chat without a Project has nothing to show once it has started.
	if project.Standalone() && view.context.choose == nil {
		return
	}
	n.Row(ctx.Key("composer-context")).Shrink(1).MinWidth(0).Gap(2).AlignItems(n.Center).Children(func() {
		d.chatProjectPicker(ctx, view, *project, editable, projectText)
		if worktree != nil && !project.Standalone() {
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
		MinWidth(0).Height(composerFooterControlHeight).PaddingX(8).Gap(6).Radius(u.RadiusLG).Background(n.Transparent).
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
	fitWidth     func(*composerContextPicker) u.MorphPopoverFitWidth
	choose       func(id string)
	// clear, when set, replaces the icon with a button on hover that undoes
	// the choice. tooltip describes the chip around it, clearLabel the button.
	clear               func()
	tooltip, clearLabel string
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
		clearing := editable && o.clear != nil && !state.open && anchor.Hovered()
		if clearing {
			// Keep the icon's place, so the chip does not change width.
			o.icon = func() { n.Box(ctx).Size(16, 16).Shrink(0).AccessHidden(true) }
		}
		chip := d.chatContextChip(ctx, o, editable, state.open)
		tooltip := ""
		switch {
		case o.key != "project":
		case !editable && view.context.reason != "":
			tooltip = o.text + "\n" + view.context.reason
		case o.textWidth == 0:
			tooltip = o.text
		default:
			tooltip = o.tooltip
		}
		t.Tooltip(ctx, chip, tooltip)
		if clearing {
			d.chatContextClear(ctx, chip, o)
		}
		if editable && chip.Clicked() {
			state.open = !state.open
		}
		options := u.MorphPopoverOptions{Above: true, Radius: u.RadiusXL, CollisionPadding: 8, TrapFocus: true, Unpadded: true}
		if o.fitWidth != nil {
			var fit u.MorphPopoverFitWidth
			if state.open {
				fit = o.fitWidth(state)
			}
			options.FitWidth = &fit
		}
		popupRendered := false
		t.MorphPopover(ctx, &state.motion, chip, &state.open, o.width, o.label, func() {
			popupRendered = true
			if chosen := list(state); state.open && chosen != "" {
				state.open = false
				chip.Focus()
				o.choose(chosen)
			}
		}, options)
		if !state.open && !popupRendered {
			*state = composerContextPicker{}
		}
	})
}

// chatContextClear covers a hovered chip's icon with the button that undoes
// its choice. The picker offers the same to the keyboard.
func (d *desktop) chatContextClear(ctx *n.Context, chip n.Element, o chatContextPickerOptions) {
	t := d.theme
	if !chip.Hovered() {
		chip.Background(t.Tokens.Color("state-hover")).TextColor(composerFooterForeground(t, true))
	}
	button := t.ButtonBase(ctx, false).Key("clear").Label(o.clearLabel).Absolute().Left(0).Top(0).
		Size(32, composerFooterControlHeight).Radius(u.RadiusLG).Center().Background(n.Transparent).
		TextColor(composerFooterForeground(t, false))
	if button.Hovered() {
		button.TextColor(composerFooterForeground(t, true))
	}
	button.Children(func() { n.Icon(ctx, icons.Get("CancelCircleIcon", false)).Size(16, 16) })
	t.Tooltip(ctx, button, o.clearLabel)
	if button.Clicked() {
		o.clear()
	}
}

func (d *desktop) chatProjectPicker(ctx *n.Context, view *chatView, project c.ProjectWithWorktrees, editable bool, textWidth float32) {
	t, tr := d.theme, d.tr
	standalone := project.Standalone()
	name, tooltip := project.Project.Name, tr.ChatChangeProject()
	var clear func()
	if standalone {
		name, tooltip = tr.ChatSelectProject(), ""
	} else if d.standaloneProject() != nil {
		clear = func() { view.context.choose(c.HomeWorktreeID) }
	}
	d.chatContextPicker(ctx, view, editable, chatContextPickerOptions{
		key: "project", label: tr.ChatChooseProject(), text: name, textWidth: textWidth, width: 300,
		clear: clear, tooltip: tooltip, clearLabel: tr.ChatNoProject(),
		icon: func() {
			if standalone {
				n.Icon(ctx, icons.Get("Folder01Icon", false)).Size(16, 16).Shrink(0).AccessHidden(true)
				return
			}
			d.projectMark(ctx, project.Project.ID, project.Project.IconPreference, false)
		},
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
		if state.open {
			state.projectID = project.Project.ID
			state.projects = state.projects[:0]
			for _, p := range d.namedProjects() {
				if d.projectChatWorktree(p) != nil {
					state.projects = append(state.projects, p.Project)
				}
			}
		}
		items := []u.CommandItem{}
		for _, p := range state.projects {
			folder := filepath.Base(p.RootPath)
			current := p.ID == state.projectID
			items = append(items, u.CommandItem{ID: p.ID, Value: p.Name + " " + folder, Group: tr.NavigationProjects(), Label: p.Name, Content: func() {
				d.projectMark(ctx, p.ID, p.IconPreference, false)
				n.Row(ctx).Grow(1).MinWidth(0).Gap(6).AlignItems(n.Center).Children(func() {
					n.Text(ctx, p.Name).MinWidth(0).SingleLine()
					if folder != p.Name {
						n.Text(ctx, folder).MinWidth(0).SingleLine().TextColor(t.Tokens.Color("faint-foreground"))
					}
				})
				if current {
					n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(16, 16).Shrink(0)
				}
			}})
		}
		chosen, empty := "", tr.ProjectAddNoMatches()
		if len(items) == 0 {
			empty = tr.NavigationNoProjects()
		}
		picked := t.Command(ctx, &state.command, &state.query, items, u.CommandOptions{
			Label: tr.ChatChooseProject(), Placeholder: tr.ChatSearchProjects(), Empty: empty, Inline: true, Loop: true, MaxHeight: 320, PreserveFocus: !state.open,
			AfterList: func() {
				n.Box(ctx).FillWidth().Height(1).Background(t.Tokens.Color("edge")).AccessHidden(true)
				if d.popoverFooterRow(ctx, "add-project", "Add01Icon", tr.NavigationAddProject(), false) && state.open {
					state.open = false
					d.openProject()
				}
				if d.standaloneProject() != nil && d.popoverFooterRow(ctx, "no-project", "CancelCircleIcon", tr.ChatNoProject(), state.projectID == c.StandaloneProjectID) && state.open {
					chosen = c.StandaloneProjectID
				}
			},
		})
		if chosen != "" {
			return chosen
		}
		return picked
	})
}

func (d *desktop) chatWorktreePicker(ctx *n.Context, view *chatView, project c.ProjectWithWorktrees, worktree c.Worktree, editable bool, textWidth float32) {
	t, tr := d.theme, d.tr
	branch := ""
	git := project.Project.VCS == "git"
	if git && worktree.Branch != nil {
		branch = *worktree.Branch
	}
	d.chatContextPicker(ctx, view, editable, chatContextPickerOptions{
		key: "worktree", label: tr.ChatChooseWorktree(), text: composerWorktreeName(project, worktree), branch: branch, textWidth: textWidth,
		icon: func() { drawWorktreeIcon(ctx, git) },
		fitWidth: func(state *composerContextPicker) u.MorphPopoverFitWidth {
			d.presentComposerWorktrees(state, project, worktree)
			return d.composerWorktreeWidth(ctx, state)
		},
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
		icon := "Folder01Icon"
		if state.git {
			icon = "GitBranchIcon"
		}
		for _, option := range state.worktrees {
			w := option.worktree
			name, path, title := option.name, option.path, option.title
			badge := ""
			if option.remote {
				badge = "remote"
			}
			groups[w.ID] = groupHeader{name, path, option.description}
			current := w.ID == state.worktreeID
			items = append(items, u.CommandItem{ID: w.ID, Group: w.ID, Value: title, Keywords: []string{name, path, w.Path}, Label: title, Content: func() {
				// Align the branch icon with the Worktree name while keeping the whole row clickable.
				n.Box(ctx).Margin(0, 0, 0, 18).Shrink(0).Children(func() {
					d.sidebarBadgedIcon(ctx, func() n.Element { return n.Icon(ctx, icons.Get(icon, false)) }, badge, option.status)
				})
				n.Text(ctx, title).Grow(1).MinWidth(0).SingleLine()
				if badge == "remote" {
					n.Text(ctx, "SSH · "+d.worktreeSSHStatusLabel(option.status)).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
				}
				if current {
					n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(16, 16).Shrink(0)
				}
			}})
			if w.ID != state.branchGroup || state.branches == nil {
				continue
			}
			branches := state.branches
			// Cached refs can be shown while refreshing, but only a
			// successful Git response can make them selectable.
			cached := branches.loading || branches.err != nil
			addBranch := func(ref c.SourceControlBranch, keywords []string) {
				items = append(items, u.CommandItem{ID: ref.FullName, Group: w.ID, Value: ref.Name, Keywords: keywords, Label: ref.Name, Disabled: cached, Content: func() {
					n.Box(ctx).Margin(0, 0, 0, 18).Shrink(0).Children(func() {
						n.Icon(ctx, icons.Get(icon, false)).Size(14, 14).AccessHidden(true)
					})
					n.Text(ctx, ref.Name).Grow(1).MinWidth(0).SingleLine()
				}})
			}
			// The project snapshot can lag behind a successful Git query.
			// Use it only to guard branch choices from a cached result.
			for _, ref := range branches.rows {
				if composerAvailableLocalBranch(ref) && (!cached || !state.checkedOut[ref.Name]) {
					addBranch(ref, []string{name, path, w.Path})
				}
			}
			if len(branches.remote) == 0 {
				continue
			}
			if !searching {
				label := tr.SourceControlRemoteBranches()
				items = append(items, u.CommandItem{ID: composerRemoteDisclosure, Group: w.ID, Value: label, Label: label, Content: func() {
					chevron := "ArrowRight01Icon"
					if state.remoteExpanded {
						chevron = "ArrowDown01Icon"
					}
					n.Icon(ctx, icons.Get(chevron, false)).MarginStart(18).Size(14, 14).Shrink(0).AccessHidden(true)
					n.Text(ctx, label).SingleLine()
				}})
			}
			if searching || state.remoteExpanded {
				for _, ref := range branches.remote {
					addBranch(ref, nil)
				}
			}
		}
		chosen := t.Command(ctx, &state.command, &state.query, items, u.CommandOptions{
			Virtualize: true, Label: tr.ChatChooseWorktree(), Placeholder: tr.ChatSearchWorktrees(), Empty: tr.ChatNoWorktrees(), Inline: true, Loop: true, MaxHeight: 320, PreserveFocus: !state.open,
			GroupDescription: func(id string) string {
				return groups[id].description
			},
			GroupView: func(ctx *n.Context, id string) n.Element {
				info := groups[id]
				group := t.CommandGroup(ctx, "").Label(info.description)
				group.Children(func() {
					header := n.Row(ctx).FillWidth().AlignItems(n.Center).Gap(8).Padding(6, 8).FontSize(t.CaptionFontSize())
					header.Children(func() {
						drawWorktreeIcon(ctx, state.git)
						n.Text(ctx, info.name).MinWidth(0).SingleLine().FontWeight(500)
						n.Text(ctx, info.path).Width(0).Grow(1).MinWidth(0).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
					})
				})
				return group
			},
			AfterList: func() {
				if !state.git {
					return
				}
				if refs := state.branches; refs != nil {
					if refs.loading {
						t.Spinner(ctx, tr.NavigationLoadingReferences())
					} else if refs.err != nil {
						t.FieldError(ctx, tr.UserError(refs.err, "userErrors.project"))
						if d.popoverFooterAction(ctx, "retry-branches", "RefreshIcon", tr.NavigationRetryAgents()) && state.open {
							d.refreshComposerBranches(state.repository, project, worktree)
						}
					}
				}
				// Pinned under the list: a new branch, or an existing one checked
				// out, gets its own Worktree; the unsent Chat then moves into it.
				if d.popoverFooterAction(ctx, "create-branch", "Add01Icon", tr.ChatCreateOrCheckoutBranch()) && state.open {
					state.open = false
					d.openWorktreeCreateFor(project, "", nil, view.context.choose)
				}
			},
		})
		if state.open && searching != (strings.TrimSpace(state.query) != "") {
			ctx.Invalidate()
		}
		if chosen == composerRemoteDisclosure && state.open {
			state.remoteExpanded = !state.remoteExpanded
			ctx.Invalidate()
			return ""
		}
		return chosen
	})
}

const composerRemoteDisclosure = "composer:remote-branches"

func composerAvailableLocalBranch(ref c.SourceControlBranch) bool {
	return ref.Kind == "local" && !ref.Current && !ref.Occupied && ref.CheckedOutWorktreeID == nil
}

func (d *desktop) composerWorktreeWidth(ctx *n.Context, state *composerContextPicker) u.MorphPopoverFitWidth {
	const (
		minimum, maximum = 300, 520
		border           = 2
		groupPadding     = 8
		headerInset      = border + groupPadding + 16 + 14 + 2*8 // padding, icon, gaps
		optionInset      = border + groupPadding + 24 + 18 + 14 + 12
		footerInset      = border + 8 + 20 + 16 + 10
	)
	t, tr := d.theme, d.tr
	measure := func(text string, size float32, weight int) float32 {
		width, _ := ctx.MeasureText(0, n.Span{Text: text, Font: t.UIFont, Size: size, Weight: weight})
		return width
	}
	width := border + 52 + measure(tr.ChatSearchWorktrees(), t.UIFontSize, 400)
	if state.git {
		width = max(width, footerInset+measure(tr.ChatCreateOrCheckoutBranch(), t.UIFontSize, 400))
	}
	for _, option := range state.worktrees {
		heading := headerInset + measure(option.name, t.CaptionFontSize(), 500) + measure(option.path, t.CaptionFontSize(), 400)
		row := optionInset + measure(option.title, t.UIFontSize, 400)
		if option.worktree.ID == state.worktreeID {
			row += 12 + 16 // gap and checkmark
		}
		if option.remote {
			row += 12 + measure("SSH · "+d.worktreeSSHStatusLabel(option.status), t.CaptionFontSize(), 400)
		}
		width = max(width, heading, row)
	}
	if refs := state.branches; refs != nil {
		// Measure the repository snapshot once per update, including
		// collapsed remote and virtualized rows, independently of search.
		if refs != state.measuredBranches || state.widthFont != t.UIFont || state.widthFontSize != t.UIFontSize {
			state.measuredBranches, state.widthFont, state.widthFontSize = refs, t.UIFont, t.UIFontSize
			state.branchWidth = 0
			for _, ref := range refs.rows {
				if composerAvailableLocalBranch(ref) {
					state.branchWidth = max(state.branchWidth, optionInset+measure(ref.Name, t.UIFontSize, 400))
					if state.branchWidth >= maximum {
						break
					}
				}
			}
			for _, ref := range refs.remote {
				if state.branchWidth >= maximum {
					break
				}
				state.branchWidth = max(state.branchWidth, optionInset+measure(ref.Name, t.UIFontSize, 400))
			}
		}
		width = max(width, state.branchWidth)
		if len(refs.remote) > 0 {
			width = max(width, optionInset+measure(tr.SourceControlRemoteBranches(), t.UIFontSize, 400))
		}
	}
	return u.MorphPopoverFitWidth{Min: minimum, Max: maximum, Content: width}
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
func (d *desktop) presentComposerWorktrees(state *composerContextPicker, project c.ProjectWithWorktrees, current c.Worktree) {
	state.worktreeID = current.ID
	state.branchGroup = current.ID
	state.git = project.Project.VCS == "git"
	if state.git {
		key := composerRepositoryFor(project, current)
		changed := state.repository != key
		if changed {
			state.repository, state.remoteExpanded = key, false
		}
		cached := d.chat.composerBranches[key]
		if changed || cached == nil || cached.dirty {
			d.refreshComposerBranches(key, project, current)
		}
		state.branches = d.chat.composerBranches[key]
	} else {
		state.repository, state.branches = composerRepository{}, nil
	}
	state.worktrees = state.worktrees[:0]
	clear(state.checkedOut)
	for _, w := range project.Worktrees {
		if w.Availability != "available" {
			continue
		}
		if state.git && composerRepositoryFor(project, w) == state.repository {
			if w.IsMainWorktree {
				state.branchGroup = w.ID
			}
			if w.Branch != nil {
				if state.checkedOut == nil {
					state.checkedOut = make(map[string]bool)
				}
				state.checkedOut[*w.Branch] = true
			}
		}
		name, path := composerWorktreeName(project, w), worktreeDisplayPath(project, w)
		option := composerWorktreeOption{worktree: w, name: name, path: path, description: name + " · " + path, title: name}
		if w.Branch != nil && *w.Branch != "" {
			option.title = *w.Branch
		} else if state.git && w.Head != nil && *w.Head != "" {
			option.title = d.tr.SourceControlDetachedHead()
		}
		if binding := worktreeBinding(project, w); binding != nil && binding.Host.ConnectionProfileID != nil {
			host := *binding.Host.ConnectionProfileID
			option.remote, option.status = true, d.sshAuth.connections[host].Status
			if binding.Label != nil && *binding.Label != "" {
				host = *binding.Label
			}
			option.description += " · SSH · " + host
		}
		state.worktrees = append(state.worktrees, option)
	}
}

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

func (d *desktop) invalidateComposerBranches(worktreeID string) {
	project, worktree := d.worktreeByID(worktreeID)
	if project == nil || worktree == nil {
		return
	}
	if cached := d.chat.composerBranches[composerRepositoryFor(*project, *worktree)]; cached != nil && !cached.dirty {
		cached.dirty = true
		d.window.Invalidate()
	}
}

func (d *desktop) refreshComposerBranches(key composerRepository, project c.ProjectWithWorktrees, worktree c.Worktree) {
	cache := d.chat.composerBranches
	if cache == nil {
		cache = make(map[composerRepository]*composerBranchList)
		d.chat.composerBranches = cache
	}
	previous := cache[key]
	if previous != nil && previous.loading {
		return
	}
	const repositoryLimit = 32
	if previous == nil && len(cache) >= repositoryLimit {
		var oldestKey composerRepository
		var oldest *composerBranchList
		for candidate, entry := range cache {
			if oldest == nil || entry.requested.Before(oldest.requested) {
				oldestKey, oldest = candidate, entry
			}
		}
		delete(cache, oldestKey)
	}
	// Replace entries rather than editing them, so an exiting popup can
	// keep displaying its last result while the repository refreshes.
	pending := &composerBranchList{requested: time.Now(), loading: true}
	if previous != nil {
		pending.rows, pending.remote = previous.rows, previous.remote
	}
	cache[key] = pending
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
			if cache[key] != pending {
				return
			}
			result := &composerBranchList{rows: rows, remote: remote, requested: pending.requested, dirty: pending.dirty, err: err}
			if err != nil {
				result.rows, result.remote = pending.rows, pending.remote
			}
			cache[key] = result
			d.window.Invalidate()
		})
	}()
}

// popoverFooterAction is an action pinned under a picker's list, set apart by
// a divider like every footer action, such as adding a Project. It reports a
// click.
func (d *desktop) popoverFooterAction(ctx *n.Context, key, icon, label string) bool {
	n.Box(ctx).FillWidth().Height(1).Background(d.theme.Tokens.Color("edge")).AccessHidden(true)
	return d.popoverFooterRow(ctx, key, icon, label, false)
}

// popoverFooterRow is one action under that divider; chosen marks the one in
// effect.
func (d *desktop) popoverFooterRow(ctx *n.Context, key, icon, label string, chosen bool) bool {
	t := d.theme
	var action n.Element
	n.Column(ctx.Key(key)).FillWidth().Padding(4).Children(func() {
		action = t.ButtonBase(ctx, false).Label(label).FillWidth().Height(40).
			PaddingX(10).Gap(10).Radius(u.RadiusLG).AlignItems(n.Center).Background(n.Transparent)
		if action.Hovered() || action.FocusVisible() {
			action.Background(t.Tokens.Color("state-hover"))
		}
		action.Children(func() {
			n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("icon"))
			n.Text(ctx, label).Grow(1).MinWidth(0).SingleLine()
			if chosen {
				n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(16, 16).Shrink(0)
			}
		})
	})
	return action.Clicked()
}
