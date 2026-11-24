package main

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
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
	cursor                             *string
	reuse                              n.CheckState
	dialog                             u.DialogState
	err, refErr                        error
	searchSerial                       uint64
	searchTimer                        *time.Timer
}

func projectHasLocalBinding(p c.ProjectWithWorktrees) bool {
	return p.HostBindings == nil || slices.ContainsFunc(*p.HostBindings, func(b c.ProjectHostBinding) bool { return b.Host.Kind == "local" })
}

func (d *desktop) openWorktreeCreate(project c.ProjectWithWorktrees) {
	s := &sidebarWorktreeCreate{open: true, project: project.Project.ID, projectName: project.Project.Name}
	if project.HostBindings != nil {
		s.bindings = slices.Clone(*project.HostBindings)
	}
	for _, b := range s.bindings {
		if s.binding == "" || b.Host.Kind == "local" {
			s.binding = b.ID
		}
		if b.Host.Kind == "local" {
			break
		}
	}
	d.worktreeCreate = s
	d.loadWorktreeCreateOptions(s)
}

func (d *desktop) loadWorktreeCreateOptions(s *sidebarWorktreeCreate) {
	s.busy, s.err = true, nil
	binding := s.binding
	release := d.authorizeSSH(worktreeCreateHosts(s.bindings, binding))
	go func() {
		var opts c.WorktreeCreateOptions
		err := d.client.Request(context.Background(), "worktree.createOptions", c.WorktreeReferenceInput{ProjectID: s.project, BindingID: binding}, &opts)
		mygo.RunOnMain(func() {
			release()
			if d.worktreeCreate != s || !s.open || s.binding != binding {
				return
			}
			s.busy, s.err = false, err
			if err == nil {
				s.options = &opts
				if opts.DefaultBaseRef != nil {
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
		Title: tr.NavigationCreateWorktree(), Description: s.projectName,
		CloseLabel: tr.CommonClose(), Width: 448,
		AllowDismiss: func(u.DialogDismissReason) bool { return canDismiss() },
	}
	cancel := func() {
		t.DialogClose(ctx, &s.open, dialog, u.ButtonOptions{
			Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: !canDismiss(),
		})
	}
	t.DialogContent(ctx, &s.dialog, &s.open, dialog, func(n.Element) {
		t.DialogHeader(ctx).Children(func() {
			t.DialogTitle(ctx, tr.NavigationCreateWorktree())
			t.DialogDescription(ctx, s.projectName)
		})
		if len(s.bindings) > 1 || len(s.bindings) == 1 && s.bindings[0].Host.Kind == "ssh" {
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
			before := s.binding
			t.SelectChoice(ctx, &s.binding, tr.SshExecutionHost(), s.busy, choices)
			if before != s.binding {
				s.options, s.refs, s.cursor = nil, nil, nil
				s.base, s.query, s.reuse = "", "", n.CheckOff
				s.selectedReference = nil
				if s.searchTimer != nil {
					s.searchTimer.Stop()
				}
				s.searchSerial++
				d.loadWorktreeCreateOptions(s)
			}
		}
		if s.options == nil {
			if s.err == nil {
				n.Row(ctx).FillWidth().MinHeight(128).Center().Children(func() {
					t.Spinner(ctx, tr.NavigationLoadingReferences())
				})
			} else {
				t.FieldError(ctx, tr.UserError(s.err, "userErrors.project"))
				if t.Button(ctx, u.ButtonOptions{Label: tr.NavigationRetryAgents(), Variant: u.ButtonOutline}).Clicked() {
					d.loadWorktreeCreateOptions(s)
				}
			}
			t.DialogFooter(ctx).Children(cancel)
			return
		}
		n.Text(ctx, tr.NavigationWorktreeName()).FontSize(t.UIFontSize)
		name := t.Input(ctx, &s.name, u.FieldOptions{Label: tr.NavigationWorktreeName(), Placeholder: s.options.SuggestedName, Disabled: s.busy}).MaxLength(160)
		placeholder := strings.TrimSpace(s.name)
		if placeholder == "" {
			placeholder = s.options.SuggestedName
		}
		n.Text(ctx, tr.NavigationBranchName()).FontSize(t.UIFontSize)
		branch := t.Input(ctx, &s.branch, u.FieldOptions{Label: tr.NavigationBranchName(), Placeholder: placeholder, Disabled: s.busy || s.reuse == n.CheckOn}).MaxLength(1024)
		n.Text(ctx, tr.NavigationCreateFrom()).FontSize(t.UIFontSize)
		previous := s.query
		t.Input(ctx, &s.query, u.FieldOptions{Label: tr.NavigationCreateFrom(), Placeholder: tr.NavigationSearchReferences(), Disabled: s.busy}).MaxLength(256)
		if previous != s.query {
			s.searchSerial++
			s.refs, s.cursor, s.refErr, s.loading = nil, nil, nil, true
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
		n.Scroll(ctx).FillWidth().MaxHeight(160).Radius(u.RadiusMD).Border(1, t.Tokens.Color("edge")).Padding(4).Children(func() {
			n.Column(ctx).FillWidth().Children(func() {
				for _, ref := range s.refs {
					selected := ref.FullName == s.base
					row := t.SidebarMenuButton(ctx.Key(ref.FullName), ref.Name, selected, s.busy || ref.CheckedOut, func() {
						n.Text(ctx, ref.Name).Grow(1).MinWidth(0).SingleLine()
						n.Text(ctx, ref.Kind).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
						n.Box(ctx).Size(14, 14).Shrink(0).Center().AccessHidden(true).Children(func() {
							if selected {
								n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(14, 14)
							}
						})
					}).AccessSelected(selected)
					if selected {
						row.Background(t.Tokens.Color("state-active")).NoShadow()
					}
					if row.Clicked() {
						s.base = ref.FullName
						s.selectedReference = &ref
						s.reuse = n.CheckOff
						if ref.Kind == "local" {
							s.reuse = n.CheckOn
						}
					}
				}
				if s.refErr != nil {
					t.FieldError(ctx, tr.UserError(s.refErr, "userErrors.project"))
					if t.Button(ctx, u.ButtonOptions{Label: tr.NavigationRetryAgents(), Variant: u.ButtonGhost}).Clicked() {
						d.searchWorktreeCreateReferences(s, false)
					}
				} else if s.cursor != nil || s.loading {
					label := tr.NavigationLoadMoreReferences()
					if s.loading {
						label = tr.NavigationLoadingReferences()
					}
					if t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "sm", Disabled: s.loading || s.busy}).Clicked() {
						d.searchWorktreeCreateReferences(s, true)
					}
				} else if len(s.refs) == 0 {
					n.Text(ctx, tr.NavigationNoReferences()).Padding(8)
				}
			})
		})
		n.Row(ctx).AlignItems(n.Center).Gap(8).Children(func() {
			selected := s.selectedReference
			t.Checkbox(ctx, &s.reuse, u.CheckboxOptions{Label: tr.NavigationReuseExistingBranch(), Disabled: s.busy || selected == nil || selected.Kind != "local" || selected.CheckedOut})
			n.Text(ctx, tr.NavigationReuseExistingBranch())
		})
		if s.options.FetchWarning != nil {
			n.Text(ctx, *s.options.FetchWarning).Wrap().TextColor(t.Tokens.Color("muted-foreground"))
		}
		if s.err != nil {
			t.FieldError(ctx, tr.UserError(s.err, "userErrors.project"))
		}
		t.DialogFooter(ctx).Children(func() {
			cancel()
			save := t.Button(ctx, u.ButtonOptions{Label: tr.NavigationCreateWorktree(), Disabled: d.runtimeRecovering || s.busy || s.base == ""}).Clicked()
			if s.open && !s.busy && s.base != "" && (save || name.Submitted() || branch.Submitted()) {
				d.commitWorktreeCreate(s)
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
		d.toasts.Show(u.ToastWarning, *result.Warning, u.ToastOptions{})
	}
	if d.collapsed[s.project] {
		d.toggleSidebarDisclosure("project", s.project)
	}
	if current() {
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
