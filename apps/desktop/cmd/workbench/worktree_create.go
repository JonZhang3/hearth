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

type sidebarWorktreeCreate struct {
	bindings                           []c.ProjectHostBinding
	binding, operation, signature      string
	projectName                        string
	open, busy, loading                bool
	project, name, branch, query, base string
	options                            *c.WorktreeCreateOptions
	selectedReference                  *c.WorktreeCreateReference
	refs                               []c.WorktreeCreateReference
	// ordered and owners are refs as listed, with the Worktree holding each
	// checked-out branch; nil until refs change and the list is drawn.
	ordered      []c.WorktreeCreateReference
	owners       map[string]c.Worktree
	refList      n.ListState
	cursor       *string
	reuse        n.CheckState
	dialog       u.DialogState
	err, refErr  error
	searchSerial uint64
	searchTimer  *time.Timer
	// created, when set, receives the new Worktree instead of navigating to
	// it, as when a Chat moves into the Worktree it asked for.
	created func(worktree string)
	// baseOpen shows the base-branch popover; advanced the folded options.
	baseOpen, advanced bool
	baseMotion         u.MorphPopoverState
	advancedDisclosure u.DisclosureState
}

// startWorktreeCreateFrom proposes base for a new branch, whichever loads first.
func (d *desktop) startWorktreeCreateFrom(s *sidebarWorktreeCreate, base string) {
	ref := c.WorktreeCreateReference{Name: composerRefName(base), FullName: base, Kind: "local"}
	if strings.HasPrefix(base, "refs/remotes/") {
		ref.Kind = "remote"
	} else {
		_, ref.CheckedOut = d.worktreeCreateBranchOwners(s.project)[ref.Name]
	}
	s.base, s.selectedReference = base, &ref
}

func projectHasLocalBinding(p c.ProjectWithWorktrees) bool {
	return p.HostBindings == nil || slices.ContainsFunc(*p.HostBindings, func(b c.ProjectHostBinding) bool { return b.Host.Kind == "local" })
}

// openWorktreeCreateFor opens the dialog and hands the created Worktree to
// created rather than navigating to it.
func (d *desktop) openWorktreeCreateFor(project c.ProjectWithWorktrees, binding string, ref *c.WorktreeCreateReference, created func(worktree string)) {
	s := &sidebarWorktreeCreate{open: true, created: created}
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
	s.bindings, s.binding = nil, preferredBinding
	if project.HostBindings != nil {
		s.bindings = slices.Clone(*project.HostBindings)
	}
	if s.binding == "" {
		for _, b := range s.bindings {
			if s.binding == "" || b.Host.Kind == "local" {
				s.binding = b.ID
			}
			if b.Host.Kind == "local" {
				break
			}
		}
	}
	s.options, s.refs, s.cursor, s.err, s.refErr = nil, nil, nil, nil, nil
	s.ordered = nil
	s.base, s.query, s.branch, s.reuse, s.selectedReference = "", "", "", n.CheckOff, nil
	if s.searchTimer != nil {
		s.searchTimer.Stop()
	}
	s.searchSerial++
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

func (d *desktop) loadWorktreeCreateOptions(s *sidebarWorktreeCreate) {
	s.busy, s.err = true, nil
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
			if d.worktreeCreate != s || !s.open || s.project != input.ProjectID || s.binding != input.BindingID {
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
				d.searchWorktreeCreateReferences(s, false)
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) searchWorktreeCreateReferences(s *sidebarWorktreeCreate, more bool) {
	s.searchSerial++
	serial := s.searchSerial
	query := s.query
	input := c.WorktreeReferenceInput{ProjectID: s.project, BindingID: s.binding, Query: query, Limit: 50}
	release := d.authorizeSSH(worktreeCreateHosts(s.bindings, s.binding))
	if more {
		input.Cursor = s.cursor
	}
	s.loading, s.refErr = true, nil
	go func() {
		var result c.WorktreeReferenceResult
		err := d.client.Request(context.Background(), "worktree.references.search", input, &result)
		mygo.RunOnMain(func() {
			release()
			if d.worktreeCreate != s || !s.open || serial != s.searchSerial || query != s.query || s.binding != input.BindingID {
				return
			}
			s.loading, s.refErr = false, err
			if err == nil {
				if more {
					s.refs = append(s.refs, result.References...)
				} else {
					s.refs = result.References
				}
				s.ordered = nil
				s.cursor = result.NextCursor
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
		n.Row(ctx).FillWidth().AlignItems(n.Center).Children(func() {
			n.Text(ctx, tr.WorktreeCreateSource()).Grow(1).FontSize(t.UIFontSize)
			d.worktreeCreateBasePicker(ctx, s)
		})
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
		ready := s.open && !s.busy && s.base != ""
		// Command-Return submits from anywhere in the form.
		submit := panel.Shortcut(n.Cmd, n.KeyEnter) || name.Submitted() || branch.Valid() && branch.Submitted()
		t.DialogFooter(ctx).Children(func() {
			cancel()
			save := t.Button(ctx, u.ButtonOptions{Label: tr.NavigationCreateWorktree(), Disabled: d.runtimeRecovering || s.busy || s.base == ""}).Clicked()
			if ready && !d.runtimeRecovering && (save || submit) {
				d.commitWorktreeCreate(s)
			}
		})
	})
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
			for _, b := range s.bindings {
				label := b.RootPath
				if b.Host.Kind == "local" {
					label = tr.SshLocal()
				} else if b.Label != nil && *b.Label != "" {
					label = *b.Label
				}
				choices = append(choices, u.SelectOption{Value: b.ID, Label: label})
			}
			// The last option adds an SSH host to this Project.
			choices = append(choices, u.SelectOption{Value: worktreeCreateAddSSH, Label: tr.WorktreeCreateAddSsh(), Icon: "Add01Icon", SeparatorBefore: true})
			t.SelectChoiceWithOptions(ctx, &s.binding, choices, u.SelectChoiceOptions{
				Label: tr.WorktreeCreateRunOn(), Disabled: s.busy, MatchTriggerWidth: true, Controlled: true,
				OnValueChange: func(next []string) {
					if len(next) != 1 || next[0] == s.binding {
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

// placeWorktreeCreate starts the form over for another host, keeping the name.
func (d *desktop) placeWorktreeCreate(s *sidebarWorktreeCreate, binding string) {
	s.binding = binding
	s.options, s.refs, s.cursor, s.ordered = nil, nil, nil, nil
	s.base, s.query, s.reuse = "", "", n.CheckOff
	s.selectedReference = nil
	if s.searchTimer != nil {
		s.searchTimer.Stop()
	}
	s.searchSerial++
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
		s.bindings = slices.Clone(*project.HostBindings)
		d.placeWorktreeCreate(s, *added.BindingID)
	})
}

// worktreeCreateBasePicker is the compact base-branch trigger; its popover
// holds the searchable reference list.
func (d *desktop) worktreeCreateBasePicker(ctx *n.Context, s *sidebarWorktreeCreate) {
	t, tr := d.theme, d.tr
	label := strings.TrimPrefix(strings.TrimPrefix(s.base, "refs/heads/"), "refs/remotes/")
	if label == "" {
		label = tr.NavigationCreateFrom()
	}
	trigger := t.Button(ctx, u.ButtonOptions{Label: tr.NavigationCreateFrom(), Variant: u.ButtonOutline, Size: "sm", Disabled: s.busy, Popup: n.PopupDialog, Expanded: s.baseOpen, Children: func() {
		n.Icon(ctx, icons.Get("GitBranchIcon", false)).Size(14, 14).Shrink(0)
		n.Text(ctx, label).MinWidth(0).MaxWidth(200).SingleLine()
		n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(14, 14).Shrink(0)
	}}).MinWidth(0).Shrink(1)
	if trigger.Clicked() {
		s.baseOpen = !s.baseOpen
	}
	t.MorphPopover(ctx, &s.baseMotion, trigger, &s.baseOpen, 360, tr.NavigationCreateFrom(), func() {
		d.worktreeCreateReferences(ctx, s)
	}, u.MorphPopoverOptions{Radius: u.RadiusXL, CollisionPadding: 8, TrapFocus: true, Unpadded: true, AlignEnd: true})
}

// worktreeCreateReferences searches and lists the Project's branches; picking
// one sets the base and closes the popover.
func (d *desktop) worktreeCreateReferences(ctx *n.Context, s *sidebarWorktreeCreate) {
	t, tr := d.theme, d.tr
	previous := s.query
	if s.ordered == nil {
		s.owners = d.worktreeCreateBranchOwners(s.project)
		s.ordered = worktreeCreateReferenceOrder(s.refs, s.owners)
	}
	owners, ordered := s.owners, s.ordered
	n.Column(ctx.Key("reference-picker")).FillWidth().Children(func() {
		t.CommandInput(ctx, &s.query, tr.NavigationCreateFrom(), tr.NavigationSearchReferences(), nil).Disabled(s.busy).MaxLength(256)
		if previous != s.query {
			s.searchSerial++
			s.refs, s.ordered, s.cursor, s.refErr, s.loading = nil, nil, nil, nil, true
			if s.searchTimer != nil {
				s.searchTimer.Stop()
			}
			serial := s.searchSerial
			s.searchTimer = time.AfterFunc(150*time.Millisecond, func() {
				mygo.RunOnMain(func() {
					if d.worktreeCreate == s && s.open && serial == s.searchSerial {
						d.searchWorktreeCreateReferences(s, false)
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
				n.List(ctx, &s.refList, len(ordered)).FillWidth().Height(min(float32(len(ordered))*rowHeight, 232)).
					ItemKey(func(i int) any { return ordered[i].FullName }).Rows(func(item n.ListRow) {
					ctx := item.Context
					ref := ordered[item.Index]
					selected := ref.FullName == s.base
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
						s.baseOpen = false
						s.base = ref.FullName
						s.selectedReference = &ref
						s.reuse = n.CheckOff
						if ref.Kind == "local" && !ref.CheckedOut {
							s.reuse = n.CheckOn
						}
					}
				})
			}
			if s.refErr != nil {
				d.errorNotice(ctx, s.refErr, "userErrors.project")
				if t.Button(ctx, u.ButtonOptions{Label: tr.NavigationRetryAgents(), Variant: u.ButtonGhost}).Clicked() {
					d.searchWorktreeCreateReferences(s, false)
				}
			} else if s.loading {
				label := tr.NavigationLoadingReferences()
				status := n.Row(ctx.Key("references-loading")).FillWidth().Gap(8).Justify(n.Center).AlignItems(n.Center).Role(n.RoleStatus).
					TextColor(t.Tokens.Color("muted-foreground")).FontSize(t.CaptionFontSize())
				if len(s.refs) == 0 {
					status.MinHeight(88)
				} else {
					status.Height(32)
				}
				status.Children(func() {
					t.Spinner(ctx, label).Size(14, 14)
					n.Text(ctx, label)
				})
			} else if s.cursor != nil {
				if t.Button(ctx, u.ButtonOptions{Label: tr.NavigationLoadMoreReferences(), Variant: u.ButtonGhost, Size: "sm", Disabled: s.busy}).FillWidth().Clicked() {
					d.searchWorktreeCreateReferences(s, true)
				}
			} else if len(s.refs) == 0 {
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
		d.toasts.Show(u.ToastWarning, d.tr.UserErrorsWorktreeFetch(), u.ToastOptions{})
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

func worktreeCreateHosts(bindings []c.ProjectHostBinding, id string) []string {
	for _, b := range bindings {
		if b.ID == id && b.Host.Kind == "ssh" && b.Host.ConnectionProfileID != nil {
			return []string{*b.Host.ConnectionProfileID}
		}
	}
	return nil
}

// worktreeCreateBranchOwners maps each branch checked out in the Project to
// the Worktree holding it, so the reference list can say where it lives.
func (d *desktop) worktreeCreateBranchOwners(project string) map[string]c.Worktree {
	owners := map[string]c.Worktree{}
	if d.data == nil {
		return owners
	}
	for _, p := range d.data.Projects {
		if p.Project.ID != project {
			continue
		}
		for _, w := range p.Worktrees {
			if w.Branch != nil && w.Availability != "removed" {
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
