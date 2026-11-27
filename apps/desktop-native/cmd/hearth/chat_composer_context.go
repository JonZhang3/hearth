package main

import (
	"path/filepath"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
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

type composerContextPicker struct {
	open    bool
	motion  u.MorphPopoverState
	command u.CommandState
	query   string
}

// chatComposerContextPickers shows the Chat's Project and Worktree under the
// Composer's left edge. They change it only before the first message.
// width is the Composer's; narrower lanes shorten the names, then show only
// the icons with the name in a tooltip, Worktree first.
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

// chatContextChip is a borderless picker trigger; a locked one reads as text.
// textWidth caps the name; zero shows the icon alone with the name as tooltip.
func (d *desktop) chatContextChip(ctx *n.Context, key, label string, editable, open bool, icon func(), text string, textWidth float32) n.Element {
	t := d.theme
	chip := d.composerChip(ctx, key, label, editable, open).HasPopup(n.PopupDialog).Expanded(open)
	chip.Children(func() {
		icon()
		if textWidth > 0 {
			n.Text(ctx, text).MinWidth(0).MaxWidth(textWidth).SingleLine()
		}
		if editable {
			n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(14, 14).Shrink(0)
		}
	})
	if textWidth == 0 && editable {
		t.Tooltip(ctx, chip, text)
	}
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
	key, label string
	icon       func()
	text       string
	textWidth  float32
	width      float32
	choose     func(id string)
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
		chip := d.chatContextChip(ctx, o.key, o.label, editable, state.open, o.icon, o.text, o.textWidth)
		if !editable && view.context.reason != "" {
			t.Tooltip(ctx, chip, view.context.reason)
		}
		if editable && chip.Clicked() {
			state.open, state.query = !state.open, ""
		}
		t.MorphPopover(ctx, &state.motion, chip, &state.open, o.width, o.label, func() {
			if chosen := list(state); chosen != "" {
				state.open = false
				chip.Focus()
				o.choose(chosen)
			}
		}, u.MorphPopoverOptions{Above: true, Radius: u.RadiusXL, CollisionPadding: 8, TrapFocus: true, Unpadded: true})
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
	if project.Project.VCS != "git" {
		icon = "Folder01Icon"
	}
	d.chatContextPicker(ctx, view, editable, chatContextPickerOptions{
		key: "worktree", label: tr.ChatChooseWorktree(), text: chatWorktreeLabel(worktree), textWidth: textWidth, width: 320,
		icon: func() { n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).Shrink(0) },
		choose: func(id string) {
			if id != worktree.ID {
				view.context.choose(id)
			}
		},
	}, func(state *composerContextPicker) string {
		items := []u.CommandItem{}
		for _, w := range project.Worktrees {
			if w.Availability != "available" {
				continue
			}
			name, branch := worktreeName(w), ""
			if w.Branch != nil {
				branch = *w.Branch
			}
			// Rows read like branches, as people look for them; the second
			// line always says whose checkout it is, because a Worktree's name
			// need not match its branch.
			title := branch
			if title == "" {
				title = name
			}
			details := []string{tr.NavigationReferenceWorktree(name)}
			if w.IsMainWorktree {
				details[0] = tr.ProjectSettingsMainWorktree()
			}
			badge, status := "", ""
			if binding := worktreeBinding(project, w); binding != nil && binding.Host.ConnectionProfileID != nil {
				badge = "remote"
				status = d.sshAuth.connections[*binding.Host.ConnectionProfileID].Status
				details = append(details, "SSH · "+d.worktreeSSHStatusLabel(status))
			}
			current := w.ID == worktree.ID
			items = append(items, u.CommandItem{ID: w.ID, Value: title + " " + name, Label: title, Content: func() {
				d.sidebarBadgedIcon(ctx, func() n.Element { return n.Icon(ctx, icons.Get(icon, false)).Size(16, 16) }, badge, status)
				n.Column(ctx).Grow(1).MinWidth(0).Children(func() {
					n.Text(ctx, title).MinWidth(0).SingleLine()
					n.Text(ctx, strings.Join(details, " · ")).MinWidth(0).SingleLine().
						FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
				})
				if current {
					n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(16, 16).Shrink(0)
				}
			}})
		}
		return t.Command(ctx, &state.command, &state.query, items, u.CommandOptions{
			Label: tr.ChatChooseWorktree(), Placeholder: tr.ChatSearchWorktrees(), Empty: tr.ChatNoWorktrees(), Inline: true, Loop: true, MaxHeight: 280,
			AfterList: func() {
				if project.Project.VCS != "git" {
					return
				}
				// Pinned under the list: a new branch, or an existing one checked
				// out, gets its own Worktree; the unsent Chat then moves into it.
				if d.popoverFooterAction(ctx, "create-branch", "Add01Icon", tr.ChatCreateOrCheckoutBranch()) {
					state.open = false
					choose := view.context.choose
					d.openWorktreeCreateFor(project, func(id string) {
						if choose != nil {
							choose(id)
						}
					})
				}
			},
		})
	})
}

// chatWorktreeLabel names a Worktree by its display name and, when the two
// differ, the branch it has checked out.
func chatWorktreeLabel(w c.Worktree) string {
	name := worktreeName(w)
	if w.Branch != nil && *w.Branch != "" && *w.Branch != name {
		return name + " · " + *w.Branch
	}
	return name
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
