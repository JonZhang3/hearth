package main

import (
	"context"
	"path/filepath"
	"slices"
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
// in flight; checkout is what it plans there.
// reason explains a locked picker.
type chatComposerContext struct {
	choose func(worktree string, checkout *c.ChatCheckout)
	reason string
}

type composerBranchList struct {
	rows           []c.SourceControlBranch
	requested      time.Time
	loading, dirty bool
	err            error
}

type composerRepository struct {
	project, binding, root, worktree string
}

type composerWorktreeOption struct {
	worktree           c.Worktree
	name, path, branch string
}

type composerContextPicker struct {
	open      bool
	motion    u.MorphPopoverState
	command   u.CommandState
	query     string
	projects  []c.Project
	projectID string
	worktree  composerWorktreePicker
}

// Keep the Worktree label stable when its checked-out branch changes.
func composerWorktreeName(project c.ProjectWithWorktrees, w c.Worktree) string {
	if w.DisplayName != nil && *w.DisplayName != nil && **w.DisplayName != "" {
		return **w.DisplayName
	}
	if folder := worktreeFolderName(project, w); folder != "" {
		return folder
	}
	if project.Project.VCS == "git" && w.IsMainWorktree {
		return "main"
	}
	return filepath.Base(w.Path)
}

// drawWorktreeIcon is the Worktree glyph wherever a Worktree is named: a
// split for a Git checkout, a folder otherwise.
func drawWorktreeIcon(ctx *n.Context, git bool) n.Element {
	worktreeIcon, rotation := "Folder01Icon", float32(0)
	if git {
		// The stock split points up; orient it from left to right.
		worktreeIcon, rotation = "SplitIcon", 90
	}
	return n.Icon(ctx, icons.Get(worktreeIcon, false)).Size(14, 14).Shrink(0).Rotate(rotation).AccessHidden(true)
}

func drawBranchIcon(ctx *n.Context) {
	n.Icon(ctx, icons.Get("GitBranchIcon", false)).Size(14, 14).Shrink(0).AccessHidden(true)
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
			// A draft that names files stays in its Worktree, but can still ask
			// for a new one of the same repository.
			bound := view.context.choose != nil && view.presentedDraft().worktreeBound
			d.chatWorktreePicker(ctx, view, *project, *worktree, editable || bound, worktreeText)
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
				if o.host != "" {
					n.Text(ctx, o.host).Shrink(0).MaxWidthPercent(50).SingleLine()
					n.Text(ctx, "·").Shrink(0).TextColor(d.theme.Tokens.Color("faint-foreground")).AccessHidden(true)
				}
				n.Text(ctx, o.text).MinWidth(0).SingleLine()
				if o.branch != "" {
					n.Text(ctx, "/").Shrink(0).TextColor(d.theme.Tokens.Color("faint-foreground")).AccessHidden(true)
					drawBranchIcon(ctx)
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
	host         string // Leads the text when the Chat runs on an SSH host.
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
	value := o.text
	if o.branch != "" {
		value += " / " + o.branch
	}
	if o.host != "" {
		value = o.host + " · " + value
	}
	return value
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
		clear = func() { view.context.choose(c.HomeWorktreeID, nil) }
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
						view.context.choose(w.ID, nil)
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

// composerBase is the branch new Worktrees of a repository start from unless
// the person chooses another.
type composerBase struct {
	ref     string
	loading bool
}

// composerDefaultBase is the base of a Chat that asked for none in particular.
// It is read once, as after a restart, unless that would connect to a host.
func (d *desktop) composerDefaultBase(project c.ProjectWithWorktrees, worktree c.Worktree, places []composerPlace) string {
	key := composerRepositoryFor(project, worktree)
	if known := d.chat.composerBases[key]; known != nil {
		return known.ref
	}
	id := composerPlaceOf(project, worktree, places)
	if i := slices.IndexFunc(places, func(p composerPlace) bool { return p.id == id }); i >= 0 && places[i].reachable() {
		d.loadComposerBase(key, project.Project.ID, id)
	}
	return ""
}

// loadComposerBase reads the default base and has Runtime fetch the remotes,
// so a new Worktree starts from what they have now.
func (d *desktop) loadComposerBase(key composerRepository, project, binding string) {
	if d.chat.composerBases == nil {
		d.chat.composerBases = map[composerRepository]*composerBase{}
	}
	base := d.chat.composerBases[key]
	if base == nil {
		base = &composerBase{}
		d.chat.composerBases[key] = base
	}
	if base.loading {
		return
	}
	base.loading = true
	go func() {
		var options c.WorktreeCreateOptions
		err := d.client.Request(context.Background(), "worktree.createOptions", c.WorktreeReferenceInput{ProjectID: project, BindingID: binding}, &options)
		mygo.RunOnMain(func() {
			base.loading = false
			if err == nil && options.DefaultBaseRef != nil {
				base.ref = *options.DefaultBaseRef
			}
			if cached := d.chat.composerBranches[key]; err == nil && cached != nil {
				cached.dirty = true
			}
			d.window.Invalidate()
		})
	}()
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
		pending.rows = previous.rows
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
		mygo.RunOnMain(func() {
			release()
			if cache[key] != pending {
				return
			}
			result := &composerBranchList{rows: rows, requested: pending.requested, dirty: pending.dirty, err: err}
			if err != nil {
				result.rows = pending.rows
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
		action = d.popoverRow(ctx, label, func() {
			n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("icon"))
			n.Text(ctx, label).Grow(1).MinWidth(0).SingleLine()
			if chosen {
				n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(16, 16).Shrink(0)
			}
		})
	})
	return action.Clicked()
}

// popoverRow is a button as wide as its popup.
func (d *desktop) popoverRow(ctx *n.Context, label string, content func()) n.Element {
	t := d.theme
	row := t.ButtonBase(ctx, false).Label(label).FillWidth().Height(40).
		PaddingX(10).Gap(10).Radius(u.RadiusLG).AlignItems(n.Center).Background(n.Transparent)
	if row.Hovered() || row.FocusVisible() {
		row.Background(t.Tokens.Color("state-hover"))
	}
	return row.Children(content)
}
