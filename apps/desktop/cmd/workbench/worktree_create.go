package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// worktreeCreateSource is a repository in the form, and where the branch of its
// checkout starts.
type worktreeCreateSource struct {
	binding, query, base string
	loading              bool
	selectedReference    *c.WorktreeCreateReference
	refs                 []c.WorktreeCreateReference
	// ordered and owners are refs as listed, with the Worktree holding each
	// checked-out branch; nil until refs change and the list is drawn.
	ordered      []c.WorktreeCreateReference
	owners       map[string]c.Worktree
	refList      n.ListState
	cursor       *string
	refErr       error
	searchSerial uint64
	searchTimer  *time.Timer
	// baseOpen shows the base-branch popover.
	baseOpen   bool
	baseMotion u.MorphPopoverState
	// name and chosen are for the list of repositories.
	name   string
	chosen n.CheckState
}

type sidebarWorktreeCreate struct {
	// The source is the repository that the Worktree's Chats start in.
	*worktreeCreateSource
	// repositories are those of a Project with several, of which each chosen one gets
	// a checkout at once. The source is one of them.
	repositories []*worktreeCreateSource
	// here are the repositories while the Worktree is to be on an SSH host, which has one.
	here                  []*worktreeCreateSource
	bindings              []c.ProjectHostBinding
	operation, signature  string
	projectName           string
	open, busy            bool
	project, name, branch string
	options               *c.WorktreeCreateOptions
	reuse                 n.CheckState
	dialog                u.DialogState
	err                   error
	// created, when set, receives the new Worktree instead of navigating to
	// it, as when a Chat moves into the Worktree it asked for.
	created func(worktree string)
	// advanced shows the folded options.
	advanced           bool
	advancedDisclosure u.DisclosureState
}

// startWorktreeCreateFrom proposes base for a new branch, whichever loads first.
func (d *desktop) startWorktreeCreateFrom(s *sidebarWorktreeCreate, base string) {
	ref := c.WorktreeCreateReference{Name: composerRefName(base), FullName: base, Kind: "local"}
	if strings.HasPrefix(base, "refs/remotes/") {
		ref.Kind = "remote"
	} else {
		_, ref.CheckedOut = d.worktreeCreateBranchOwners(s.project, s.binding)[ref.Name]
	}
	s.base, s.selectedReference = base, &ref
}

func projectHasLocalBinding(p c.ProjectWithWorktrees) bool {
	return p.HostBindings == nil || slices.ContainsFunc(*p.HostBindings, func(b c.ProjectHostBinding) bool { return b.Host.Kind == "local" })
}

// openWorktreeCreateFor opens the dialog and hands the created Worktree to
// created rather than navigating to it.
func (d *desktop) openWorktreeCreateFor(project c.ProjectWithWorktrees, binding string, ref *c.WorktreeCreateReference, created func(worktree string)) {
	s := &sidebarWorktreeCreate{worktreeCreateSource: &worktreeCreateSource{}, open: true, created: created}
	d.worktreeCreate = s
	d.targetWorktreeCreate(s, project, binding, ref)
}

func (d *desktop) openWorktreeCreate(project c.ProjectWithWorktrees) {
	d.openWorktreeCreateFor(project, "", nil, nil)
}

// targetWorktreeCreate points the form at project, preferring this computer,
// and starts over from its options. The open dialog keeps its own state.
func (d *desktop) targetWorktreeCreate(s *sidebarWorktreeCreate, project c.ProjectWithWorktrees, preferredBinding string, ref *c.WorktreeCreateReference) {
	s.project, s.projectName = project.Project.ID, project.Project.Name
	s.bindings, s.repositories, s.here = nil, nil, nil
	binding := preferredBinding
	s.bindings = worktreeCreateBindings(project)
	if binding == "" && len(s.bindings) > 0 {
		binding = s.bindings[0].ID
	}
	s.setSource(&worktreeCreateSource{binding: binding, chosen: n.CheckOn})
	folders := localFolders(project)
	names := folderNames(folders)
	for _, folder := range folders {
		if folder.VCS != "git" {
			continue
		}
		repository := s.worktreeCreateSource
		if folder.ID != binding {
			repository = &worktreeCreateSource{binding: folder.ID}
		}
		repository.name = names[folder.ID]
		s.repositories = append(s.repositories, repository)
	}
	if s.onHost() {
		s.repositories, s.here = nil, s.repositories
	}
	s.options, s.err, s.branch = nil, nil, ""
	if ref != nil {
		s.selectedReference, s.base = ref, ref.FullName
		if ref.Kind == "remote" {
			s.advanced = true
		} else {
			s.reuse = n.CheckOn
		}
	}
	d.loadWorktreeCreateOptions(s)
}

// setSource makes another repository the one that Chats start in.
func (s *sidebarWorktreeCreate) setSource(source *worktreeCreateSource) {
	if previous := s.worktreeCreateSource; previous != nil && previous != source && !slices.Contains(s.repositories, previous) {
		// Nothing shows the answers it still waits for.
		previous.searchSerial++
		if previous.searchTimer != nil {
			previous.searchTimer.Stop()
		}
	}
	s.worktreeCreateSource, s.reuse = source, n.CheckOff
}

func (d *desktop) loadWorktreeCreateOptions(s *sidebarWorktreeCreate) {
	s.busy, s.err = true, nil
	source := s.worktreeCreateSource
	input := c.WorktreeReferenceInput{ProjectID: s.project, BindingID: s.binding}
	if s.selectedReference != nil && s.selectedReference.Kind == "remote" {
		input.RemoteRef = s.selectedReference.FullName
	}
	release := d.authorizeSSH(worktreeCreateHosts(s.bindings, input.BindingID))
	go func() {
		var opts c.WorktreeCreateOptions
		err := d.client.Request(context.Background(), "worktree.createOptions", input, &opts)
		mygo.RunOnMain(func() {
			release()
			if d.worktreeCreate != s || !s.open || s.worktreeCreateSource != source {
				return
			}
			s.busy, s.err = false, err
			if err == nil {
				s.options = &opts
				if input.RemoteRef != "" {
					s.branch = opts.SuggestedBranch
				}
				if s.selectedReference == nil && opts.DefaultBaseRef != nil {
					s.base = *opts.DefaultBaseRef
				}
				d.searchWorktreeCreateReferences(s, source, false)
			}
			d.window.Invalidate()
		})
	}()
}

// loadWorktreeCreateRepository reads where the branch of one more chosen repository starts
// by default. Without an answer the Runtime decides it.
func (d *desktop) loadWorktreeCreateRepository(s *sidebarWorktreeCreate, source *worktreeCreateSource) {
	d.searchWorktreeCreateReferences(s, source, false)
	input := c.WorktreeReferenceInput{ProjectID: s.project, BindingID: source.binding}
	go func() {
		var opts c.WorktreeCreateOptions
		err := d.client.Request(context.Background(), "worktree.createOptions", input, &opts)
		mygo.RunOnMain(func() {
			if err == nil && opts.DefaultBaseRef != nil && source.base == "" {
				source.base = *opts.DefaultBaseRef
				d.window.Invalidate()
			}
		})
	}()
}

func (d *desktop) searchWorktreeCreateReferences(s *sidebarWorktreeCreate, source *worktreeCreateSource, more bool) {
	source.searchSerial++
	serial := source.searchSerial
	query := source.query
	input := c.WorktreeReferenceInput{ProjectID: s.project, BindingID: source.binding, Query: query, Limit: 50}
	release := d.authorizeSSH(worktreeCreateHosts(s.bindings, source.binding))
	if more {
		input.Cursor = source.cursor
	}
	source.loading, source.refErr = true, nil
	go func() {
		var result c.WorktreeReferenceResult
		err := d.client.Request(context.Background(), "worktree.references.search", input, &result)
		mygo.RunOnMain(func() {
			release()
			if d.worktreeCreate != s || !s.open || serial != source.searchSerial || query != source.query {
				return
			}
			source.loading, source.refErr = false, err
			if err == nil {
				if more {
					source.refs = append(source.refs, result.References...)
				} else {
					source.refs = result.References
				}
				source.ordered = nil
				source.cursor = result.NextCursor
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) worktreeCreateDialog(ctx *n.Context) {
	s := d.worktreeCreate
	if s == nil {
		return
	}
	t, tr := d.theme, d.tr
	canDismiss := func() bool { return !s.busy || s.options == nil }
	dialog := u.DialogOptions{
		Title: tr.NavigationCreateWorktree(), CloseLabel: tr.CommonClose(), Width: 480,
		AllowDismiss: func(u.DialogDismissReason) bool { return canDismiss() },
	}
	cancel := func() {
		t.DialogClose(ctx, &s.open, dialog, u.ButtonOptions{
			Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: !canDismiss(),
		})
	}
	t.DialogContent(ctx, &s.dialog, &s.open, dialog, func(panel n.Element) {
		t.DialogHeader(ctx).Children(func() {
			t.DialogTitle(ctx, tr.NavigationCreateWorktree())
		})
		d.worktreeCreatePlacement(ctx, s)
		if s.options == nil {
			if s.err == nil {
				n.Row(ctx).FillWidth().MinHeight(128).Center().Children(func() {
					t.Spinner(ctx, tr.NavigationLoadingReferences())
				})
			} else {
				d.errorNotice(ctx, s.err, "userErrors.project")
				if t.Button(ctx, u.ButtonOptions{Label: tr.NavigationRetryAgents(), Variant: u.ButtonOutline}).Clicked() {
					d.loadWorktreeCreateOptions(s)
				}
			}
			t.DialogFooter(ctx).Children(cancel)
			return
		}
		invalid := s.invalidField()
		// The name is the one field most creations need; Runtime suggests it.
		n.Text(ctx, tr.NavigationWorktreeName()).FontSize(t.UIFontSize)
		name := t.Input(ctx, &s.name, u.FieldOptions{Label: tr.NavigationWorktreeName(), Placeholder: s.options.SuggestedName, Disabled: s.busy, Invalid: invalid == "name"}).MaxLength(160)
		if invalid == "name" {
			name.DescribedBy(t.FieldError(ctx, tr.UserError(s.err, "userErrors.project")))
		}
		if len(s.repositories) > 1 {
			d.worktreeCreateRepositories(ctx, s)
		} else {
			n.Row(ctx).FillWidth().AlignItems(n.Center).Children(func() {
				n.Text(ctx, tr.WorktreeCreateSource()).Grow(1).FontSize(t.UIFontSize)
				d.worktreeCreateBasePicker(ctx, s, s.worktreeCreateSource)
			})
		}
		var branch n.Element
		t.DisclosureButton(ctx, tr.WorktreeCreateAdvanced(), &s.advanced)
		t.Disclosure(ctx, &s.advancedDisclosure, s.advanced, func() {
			n.Column(ctx).FillWidth().Gap(8).Children(func() {
				placeholder := strings.TrimSpace(s.name)
				if placeholder == "" {
					placeholder = s.options.SuggestedName
				}
				n.Text(ctx, tr.NavigationBranchName()).FontSize(t.UIFontSize)
				branch = t.Input(ctx, &s.branch, u.FieldOptions{Label: tr.NavigationBranchName(), Placeholder: placeholder, Disabled: s.busy || s.reuse == n.CheckOn, Invalid: invalid == "branch"}).MaxLength(1024)
				if invalid == "branch" {
					branch.DescribedBy(t.FieldError(ctx, tr.UserError(s.err, "userErrors.project")))
				}
				n.Row(ctx).AlignItems(n.Center).Gap(8).Children(func() {
					selected := s.selectedReference
					disabled := s.busy || selected == nil || selected.Kind != "local" || selected.CheckedOut
					t.Checkbox(ctx, &s.reuse, u.CheckboxOptions{Label: tr.NavigationReuseExistingBranch(), Disabled: disabled}).
						LabelledBy(n.Text(ctx, tr.NavigationReuseExistingBranch()).Unselectable().Cursor(t.ActionCursor(disabled)))
				})
			})
		})
		if s.options.FetchWarning != nil {
			t.Notice(ctx, u.NoticeOptions{Text: tr.UserErrorsWorktreeFetch(), Neutral: true})
		}
		if s.err != nil && invalid == "" {
			d.errorNotice(ctx, s.err, "userErrors.project")
		}
		// The source is only not chosen if no repository is.
		ready := s.open && !s.busy && s.base != "" && s.chosen == n.CheckOn && !d.runtimeRecovering
		// Command-Return submits from anywhere in the form.
		submit := panel.Shortcut(n.Cmd, n.KeyEnter) || name.Submitted() || branch.Valid() && branch.Submitted()
		t.DialogFooter(ctx).Children(func() {
			cancel()
			save := t.Button(ctx, u.ButtonOptions{Label: tr.NavigationCreateWorktree(), Disabled: !ready}).Clicked()
			if ready && (save || submit) {
				d.commitWorktreeCreate(s)
			}
		})
	})
}

// worktreeCreateRepositories lists the repositories of the Project. Each chosen one gets a
// checkout at once, starting at its own branch.
func (d *desktop) worktreeCreateRepositories(ctx *n.Context, s *sidebarWorktreeCreate) {
	t, tr := d.theme, d.tr
	n.Column(ctx.Key("repositories")).FillWidth().Gap(8).Children(func() {
		n.Text(ctx, tr.WorktreeCreateRepositories()).FontSize(t.UIFontSize)
		n.Scroll(ctx).Column().FillWidth().MaxHeight(222).Shrink(0).Radius(u.RadiusLG).Border(1, t.Tokens.Color("border")).
			Role(n.RoleGroup).Label(tr.WorktreeCreateRepositories()).Children(func() {
			for i, source := range s.repositories {
				ctx := ctx.Key(source.binding)
				if i > 0 {
					t.Separator(ctx, false, true)
				}
				n.Row(ctx).FillWidth().Height(44).Shrink(0).Padding(0, 8, 0, 12).Gap(10).AlignItems(n.Center).Children(func() {
					before := source.chosen
					t.Checkbox(ctx, &source.chosen, u.CheckboxOptions{Label: source.name, Disabled: s.busy}).
						LabelledBy(n.Text(ctx, source.name).SingleLine().Grow(1).MinWidth(0).Unselectable().Cursor(t.ActionCursor(s.busy)))
					if source.chosen != before && source.chosen == n.CheckOn && source.base == "" {
						d.loadWorktreeCreateRepository(s, source)
					}
					if source.chosen == n.CheckOn {
						d.worktreeCreateBasePicker(ctx, s, source)
					}
				})
			}
		})
		n.Text(ctx, tr.WorktreeCreateRepositoriesHint()).FillWidth().Wrap().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
	})
	// The source stays while it is chosen. After that the first chosen one takes its place.
	if s.chosen != n.CheckOn {
		if i := slices.IndexFunc(s.repositories, func(source *worktreeCreateSource) bool { return source.chosen == n.CheckOn }); i >= 0 {
			s.setSource(s.repositories[i])
		}
	}
}

// invalidField names the input that the last failure is about: "name",
// "branch", or neither.
func (s *sidebarWorktreeCreate) invalidField() string {
	var failure *c.RuntimeError
	if !errors.As(s.err, &failure) || failure.Code != "WORKTREE_BRANCH_EXISTS" && failure.Code != "INVALID_WORKTREE_NAME" {
		return ""
	}
	// The branch input is folded away until someone needs it.
	if s.advanced && strings.TrimSpace(s.branch) != "" {
		return "branch"
	}
	return "name"
}

const worktreeCreateAddSSH = "add-ssh-host"

// worktreeCreatePlacement shows the Project and the host it runs on side by
// side. Choosing another Project restarts the form for it, keeping where the
// result goes.
func (d *desktop) worktreeCreatePlacement(ctx *n.Context, s *sidebarWorktreeCreate) {
	t, tr := d.theme, d.tr
	n.Row(ctx.Key("placement")).FillWidth().Gap(12).Children(func() {
		n.Column(ctx).Grow(1).Basis(0).MinWidth(0).Gap(8).Children(func() {
			n.Text(ctx, tr.NavigationProjects()).FontSize(t.UIFontSize)
			var choices []u.SelectOption
			for _, p := range d.projects() {
				if p.Project.VCS == "git" {
					choices = append(choices, u.SelectOption{Value: p.Project.ID, Label: p.Project.Name})
				}
			}
			if len(choices) == 0 {
				// Before Projects load, the form still names its own.
				choices = append(choices, u.SelectOption{Value: s.project, Label: s.projectName})
			}
			project := s.project
			t.SelectChoiceWithOptions(ctx, &project, choices, u.SelectChoiceOptions{Label: tr.NavigationProjects(), Disabled: s.busy, MatchTriggerWidth: true})
			if project != s.project {
				for _, p := range d.projects() {
					if p.Project.ID == project {
						d.targetWorktreeCreate(s, p, "", nil)
					}
				}
			}
		})
		n.Column(ctx).Grow(1).Basis(0).MinWidth(0).Gap(8).Children(func() {
			n.Text(ctx, tr.WorktreeCreateRunOn()).FontSize(t.UIFontSize)
			choices := make([]u.SelectOption, 0, len(s.bindings))
			place := s.binding
			for _, b := range s.bindings {
				if b.Host.Kind != "local" {
					choices = append(choices, u.SelectOption{Value: b.ID, Label: d.sshHostLabel(b)})
				} else if len(choices) == 0 { // One entry for all repositories on this computer.
					choices = append(choices, u.SelectOption{Value: b.ID, Label: tr.SshLocal()})
					if !s.onHost() {
						place = b.ID
					}
				}
			}
			// The last option adds another computer to this Project.
			choices = append(choices, u.SelectOption{Value: worktreeCreateAddSSH, Label: tr.RemoteControlAddComputer(), Icon: "Add01Icon", SeparatorBefore: true})
			t.SelectChoiceWithOptions(ctx, &place, choices, u.SelectChoiceOptions{
				Label: tr.WorktreeCreateRunOn(), Disabled: s.busy, MatchTriggerWidth: true, Controlled: true,
				OnValueChange: func(next []string) {
					if len(next) != 1 || next[0] == place {
						return
					}
					if next[0] == worktreeCreateAddSSH {
						d.addWorktreeCreateHost(s)
						return
					}
					d.placeWorktreeCreate(s, next[0])
				},
			})
		})
	})
}

// onHost tells whether the Worktree is to be on an SSH host.
func (s *sidebarWorktreeCreate) onHost() bool {
	return len(worktreeCreateHosts(s.bindings, s.binding)) > 0
}

// placeWorktreeCreate starts the form over for another host, keeping the name and what was
// chosen on this computer.
func (d *desktop) placeWorktreeCreate(s *sidebarWorktreeCreate, binding string) {
	if !s.onHost() {
		s.here = s.repositories
	}
	s.repositories = nil
	s.setSource(&worktreeCreateSource{binding: binding, chosen: n.CheckOn})
	if !s.onHost() && len(s.here) > 0 {
		s.repositories, s.here = s.here, nil
		chosen := slices.IndexFunc(s.repositories, func(source *worktreeCreateSource) bool { return source.chosen == n.CheckOn })
		s.setSource(s.repositories[max(chosen, 0)])
		s.chosen = n.CheckOn
	}
	s.options = nil
	d.loadWorktreeCreateOptions(s)
}

// addWorktreeCreateHost adds an SSH host to the form's Project over the form,
// which then creates the Worktree there.
func (d *desktop) addWorktreeCreateHost(s *sidebarWorktreeCreate) {
	i := slices.IndexFunc(d.projects(), func(p c.ProjectWithWorktrees) bool { return p.Project.ID == s.project })
	if i < 0 {
		return
	}
	d.openSSHProjectFor(d.projects()[i], func(worktree string) {
		project, added := d.worktreeByID(worktree)
		if d.worktreeCreate != s || !s.open || project == nil || project.Project.ID != s.project || added.BindingID == nil {
			return
		}
		s.bindings = worktreeCreateBindings(*project)
		d.placeWorktreeCreate(s, *added.BindingID)
	})
}

// worktreeCreateBasePicker is the compact base-branch trigger; its popover
// holds the searchable reference list.
func (d *desktop) worktreeCreateBasePicker(ctx *n.Context, s *sidebarWorktreeCreate, source *worktreeCreateSource) {
	t, tr := d.theme, d.tr
	label := strings.TrimPrefix(strings.TrimPrefix(source.base, "refs/heads/"), "refs/remotes/")
	if label == "" {
		label = tr.NavigationCreateFrom()
	}
	trigger := t.Button(ctx, u.ButtonOptions{Label: tr.NavigationCreateFrom(), Variant: u.ButtonOutline, Size: "sm", Disabled: s.busy, Popup: n.PopupDialog, Expanded: source.baseOpen, Children: func() {
		n.Icon(ctx, icons.Get("GitBranchIcon", false)).Size(14, 14).Shrink(0)
		n.Text(ctx, label).MinWidth(0).MaxWidth(200).SingleLine()
		n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(14, 14).Shrink(0)
	}}).MinWidth(0).Shrink(1)
	if trigger.Clicked() {
		source.baseOpen = !source.baseOpen
	}
	t.MorphPopover(ctx, &source.baseMotion, trigger, &source.baseOpen, 360, tr.NavigationCreateFrom(), func() {
		d.worktreeCreateReferences(ctx, s, source)
	}, u.MorphPopoverOptions{Radius: u.RadiusXL, CollisionPadding: 8, TrapFocus: true, Unpadded: true, AlignEnd: true})
}

// worktreeCreateReferences searches and lists the branches of a repository; picking
// one sets the base and closes the popover.
func (d *desktop) worktreeCreateReferences(ctx *n.Context, s *sidebarWorktreeCreate, source *worktreeCreateSource) {
	t, tr := d.theme, d.tr
	previous := source.query
	if source.ordered == nil {
		source.owners = d.worktreeCreateBranchOwners(s.project, source.binding)
		source.ordered = worktreeCreateReferenceOrder(source.refs, source.owners)
	}
	owners, ordered := source.owners, source.ordered
	n.Column(ctx.Key("reference-picker")).FillWidth().Children(func() {
		t.CommandInput(ctx, &source.query, tr.NavigationCreateFrom(), tr.NavigationSearchReferences(), nil).Disabled(s.busy).MaxLength(256)
		if previous != source.query {
			source.searchSerial++
			source.refs, source.ordered, source.cursor, source.refErr, source.loading = nil, nil, nil, nil, true
			if source.searchTimer != nil {
				source.searchTimer.Stop()
			}
			serial := source.searchSerial
			source.searchTimer = time.AfterFunc(150*time.Millisecond, func() {
				mygo.RunOnMain(func() {
					if d.worktreeCreate == s && s.open && serial == source.searchSerial {
						d.searchWorktreeCreateReferences(s, source, false)
						d.window.Invalidate()
					}
				})
			})
		}
		// Branches load 50 at a time and can run long, so only the visible
		// rows are built.
		const rowHeight = float32(32)
		n.Column(ctx).FillWidth().Padding(4).Children(func() {
			if len(ordered) > 0 {
				n.List(ctx, &source.refList, len(ordered)).FillWidth().Height(min(float32(len(ordered))*rowHeight, 232)).
					ItemKey(func(i int) any { return ordered[i].FullName }).Rows(func(item n.ListRow) {
					ctx := item.Context
					ref := ordered[item.Index]
					selected := ref.FullName == source.base
					// A checked-out branch is still a valid base for a new branch;
					// only reusing it is impossible, which the checkbox enforces.
					row := t.SidebarMenuButton(ctx.Key(ref.FullName), ref.Name, selected, s.busy, func() {
						// The name gives way first so a short tag stays whole.
						n.Text(ctx, ref.Name).Grow(1).Shrink(1).MinWidth(0).SingleLine()
						n.Text(ctx, d.worktreeCreateReferenceTag(ref, owners)).Shrink(0).MaxWidth(180).SingleLine().
							FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
						// The check takes no room until chosen, then slides the tag
						// aside; the negative margin cancels the row gap at zero width.
						const check, gap = float32(14), float32(8)
						slot := n.Box(ctx.Key("check")).Height(check).Shrink(0).MarginStart(-gap).Clip().AlignItems(n.Center).Justify(n.End).AccessHidden(true)
						target := float32(0)
						if selected {
							target = 1
						}
						progress := slot.AnimateTo("check", target, t.Tokens.Animation("motion-base", "easing-standard"))
						slot.Width(progress * (check + gap)).Opacity(progress)
						slot.Children(func() {
							if progress > 0 {
								n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(check, check).Shrink(0)
							}
						})
					}).AccessSelected(selected)
					if selected {
						row.Background(t.Tokens.Color("state-active")).NoShadow()
					}
					if row.Clicked() {
						source.baseOpen = false
						source.base = ref.FullName
						source.selectedReference = &ref
						if source != s.worktreeCreateSource {
							return // The other repositories always get a new branch.
						}
						s.reuse = n.CheckOff
						if ref.Kind == "local" && !ref.CheckedOut {
							s.reuse = n.CheckOn
						}
					}
				})
			}
			if source.refErr != nil {
				d.errorNotice(ctx, source.refErr, "userErrors.project")
				if t.Button(ctx, u.ButtonOptions{Label: tr.NavigationRetryAgents(), Variant: u.ButtonGhost}).Clicked() {
					d.searchWorktreeCreateReferences(s, source, false)
				}
			} else if source.loading {
				label := tr.NavigationLoadingReferences()
				status := n.Row(ctx.Key("references-loading")).FillWidth().Gap(8).Justify(n.Center).AlignItems(n.Center).Role(n.RoleStatus).
					TextColor(t.Tokens.Color("muted-foreground")).FontSize(t.CaptionFontSize())
				if len(source.refs) == 0 {
					status.MinHeight(88)
				} else {
					status.Height(32)
				}
				status.Children(func() {
					t.Spinner(ctx, label).Size(14, 14)
					n.Text(ctx, label)
				})
			} else if source.cursor != nil {
				if t.Button(ctx, u.ButtonOptions{Label: tr.NavigationLoadMoreReferences(), Variant: u.ButtonGhost, Size: "sm", Disabled: s.busy}).FillWidth().Clicked() {
					d.searchWorktreeCreateReferences(s, source, true)
				}
			} else if len(source.refs) == 0 {
				n.Row(ctx.Key("references-empty")).FillWidth().MinHeight(88).Justify(n.Center).AlignItems(n.Center).Children(func() {
					n.Text(ctx, tr.NavigationNoReferences()).TextColor(t.Tokens.Color("muted-foreground")).FontSize(t.CaptionFontSize())
				})
			}
		})
	})
}

func (d *desktop) commitWorktreeCreate(s *sidebarWorktreeCreate) {
	if d.runtimeRecovering || s.busy || d.projectMutationPending(s.project) {
		return
	}
	input := c.WorktreeCreateInput{ProjectID: s.project, BindingID: s.binding, Name: s.name, BranchName: s.branch, BaseRef: s.base, ReuseExistingBranch: s.reuse == n.CheckOn}
	for _, source := range s.repositories {
		if source != s.worktreeCreateSource && source.chosen == n.CheckOn {
			input.Also = append(input.Also, c.WorktreeRepository{BindingID: source.binding, BaseRef: source.base})
		}
	}
	raw, _ := json.Marshal(input)
	if s.signature != string(raw) {
		s.signature, s.operation = string(raw), uuid.NewString()
	}
	input.OperationID = s.operation
	release := d.authorizeSSH(worktreeCreateHosts(s.bindings, s.binding))
	s.busy, s.err = true, nil
	current := d.beginWorktreeCreationNavigation()
	d.runCloseWork(func() {
		var result c.WorktreeCreateResult
		err := d.client.Request(context.Background(), "worktree.create", input, &result)
		mygo.RunOnMain(func() {
			release()
			d.finishWorktreeCreate(s, current, result, err)
			d.window.Invalidate()
		})
	})
}

func (d *desktop) beginWorktreeCreationNavigation() func() bool {
	d.clearDeferredWorktreeNavigation()
	// Creation can take longer than an explicit selection or notification.
	// Reserve its priority without blocking those later navigation requests.
	d.sidebarNavigating = false
	return d.newWorktreeNavigationIntent()
}

func (d *desktop) finishWorktreeCreate(s *sidebarWorktreeCreate, current func() bool, result c.WorktreeCreateResult, err error) {
	s.busy, s.err = false, err
	if err != nil {
		if !app.IsRemoteOperationOutcomeUnknown(err) {
			s.signature = ""
		}
		if current() {
			d.applyNavigation(nil)
		}
		return
	}
	for i := range d.data.Projects {
		if d.data.Projects[i].Project.ID == result.Project.Project.ID {
			d.data.Projects[i] = result.Project
			break
		}
	}
	s.open = false
	if result.Warning != nil {
		if len(s.repositories) > 1 {
			// The Worktree is there, but one of the other repositories is not in it.
			d.toastError(d.tr.PanelFolderAddFailed(), errors.New(*result.Warning), "userErrors.project")
		} else {
			d.toasts.Show(u.ToastWarning, d.tr.UserErrorsWorktreeFetch(), u.ToastOptions{})
		}
	}
	if d.collapsed[s.project] {
		d.toggleSidebarDisclosure(s.project)
	}
	if s.created != nil {
		s.created(result.Worktree.ID)
	} else if current() {
		d.selectWorktree(result.Worktree.ID)
	}
}

// worktreeCreateBindings lists the repositories of a Project, those on this computer first.
// Plain folders have no branches.
func worktreeCreateBindings(project c.ProjectWithWorktrees) (bindings []c.ProjectHostBinding) {
	if project.HostBindings == nil {
		return nil
	}
	for _, local := range []bool{true, false} {
		for _, binding := range *project.HostBindings {
			if binding.VCS == "git" && (binding.Host.Kind == "local") == local {
				bindings = append(bindings, binding)
			}
		}
	}
	return bindings
}

func worktreeCreateHosts(bindings []c.ProjectHostBinding, id string) []string {
	for _, b := range bindings {
		if b.ID == id && b.Host.Kind == "ssh" && b.Host.ConnectionProfileID != nil {
			return []string{*b.Host.ConnectionProfileID}
		}
	}
	return nil
}

// worktreeCreateBranchOwners maps each branch that is checked out of a repository to
// the Worktree holding it, so the reference list can say where it lives.
func (d *desktop) worktreeCreateBranchOwners(project, binding string) map[string]c.Worktree {
	owners := map[string]c.Worktree{}
	if d.data == nil {
		return owners
	}
	for _, p := range d.data.Projects {
		if p.Project.ID != project {
			continue
		}
		for _, w := range p.Worktrees {
			if w.Branch != nil && w.Availability != "removed" && (w.BindingID == nil || *w.BindingID == binding) {
				owners[*w.Branch] = w
			}
		}
	}
	return owners
}

// worktreeCreateReferenceOrder lists the main Worktree's branch first, since
// it is the usual base, then the rest in Git's order.
func worktreeCreateReferenceOrder(refs []c.WorktreeCreateReference, owners map[string]c.Worktree) []c.WorktreeCreateReference {
	ordered := slices.Clone(refs)
	slices.SortStableFunc(ordered, func(a, b c.WorktreeCreateReference) int {
		main := func(ref c.WorktreeCreateReference) bool {
			w, ok := owners[ref.Name]
			return ref.Kind == "local" && ok && w.IsMainWorktree
		}
		switch {
		case main(a) && !main(b):
			return -1
		case main(b) && !main(a):
			return 1
		}
		return 0
	})
	return ordered
}

func (d *desktop) worktreeCreateReferenceTag(ref c.WorktreeCreateReference, owners map[string]c.Worktree) string {
	// A checked-out branch always names the Worktree holding it, since a
	// Worktree's name need not match its branch.
	if w, ok := owners[ref.Name]; ok && ref.Kind == "local" {
		if w.IsMainWorktree {
			return d.tr.ProjectSettingsMainWorktree()
		}
		return d.tr.NavigationReferenceWorktree(worktreeName(w))
	}
	if ref.Kind == "remote" {
		return d.tr.NavigationReferenceRemote()
	}
	return d.tr.NavigationReferenceLocal()
}

// projects lists the known Projects, none before the first load.
func (d *desktop) projects() []c.ProjectWithWorktrees {
	if d.data == nil {
		return nil
	}
	return d.data.Projects
}
