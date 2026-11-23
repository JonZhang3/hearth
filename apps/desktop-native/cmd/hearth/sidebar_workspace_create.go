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

type sidebarWorkspaceCreate struct {
	bindings                           []c.ProjectHostBinding
	binding, operation, signature      string
	projectName                        string
	open, busy, loading                bool
	project, name, branch, query, base string
	options                            *c.WorkspaceCreateOptions
	selectedReference                  *c.WorkspaceCreateReference
	refs                               []c.WorkspaceCreateReference
	cursor                             *string
	reuse                              n.CheckState
	dialog                             u.DialogState
	err, refErr                        error
	searchSerial                       uint64
	searchTimer                        *time.Timer
}

func projectHasLocalBinding(p c.ProjectWithWorkspaces) bool {
	return p.HostBindings == nil || slices.ContainsFunc(*p.HostBindings, func(b c.ProjectHostBinding) bool { return b.Host.Kind == "local" })
}

func (d *desktop) openWorkspaceCreate(project c.ProjectWithWorkspaces) {
	s := &sidebarWorkspaceCreate{open: true, project: project.Project.ID, projectName: project.Project.Name}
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
	d.workspaceCreate = s
	d.loadWorkspaceCreateOptions(s)
}

func (d *desktop) loadWorkspaceCreateOptions(s *sidebarWorkspaceCreate) {
	s.busy, s.err = true, nil
	binding := s.binding
	release := d.authorizeSSH(workspaceCreateHosts(s.bindings, binding))
	go func() {
		var opts c.WorkspaceCreateOptions
		err := d.client.Request(context.Background(), "workspace.createOptions", c.WorkspaceReferenceInput{ProjectID: s.project, BindingID: binding}, &opts)
		mygo.RunOnMain(func() {
			release()
			if d.workspaceCreate != s || !s.open || s.binding != binding {
				return
			}
			s.busy, s.err = false, err
			if err == nil {
				s.options = &opts
				if opts.DefaultBaseRef != nil {
					s.base = *opts.DefaultBaseRef
				}
				d.searchWorkspaceCreateReferences(s, false)
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) searchWorkspaceCreateReferences(s *sidebarWorkspaceCreate, more bool) {
	s.searchSerial++
	serial := s.searchSerial
	query := s.query
	input := c.WorkspaceReferenceInput{ProjectID: s.project, BindingID: s.binding, Query: query, Limit: 50}
	release := d.authorizeSSH(workspaceCreateHosts(s.bindings, s.binding))
	if more {
		input.Cursor = s.cursor
	}
	s.loading, s.refErr = true, nil
	go func() {
		var result c.WorkspaceReferenceResult
		err := d.client.Request(context.Background(), "workspace.references.search", input, &result)
		mygo.RunOnMain(func() {
			release()
			if d.workspaceCreate != s || !s.open || serial != s.searchSerial || query != s.query || s.binding != input.BindingID {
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

func (d *desktop) workspaceCreateDialog(ctx *n.Context) {
	s := d.workspaceCreate
	if s == nil {
		return
	}
	t, tr := d.theme, d.tr
	canDismiss := func() bool { return !s.busy || s.options == nil }
	dialog := u.DialogOptions{
		Title: tr.NavigationCreateWorkspace(), Description: s.projectName,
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
			t.DialogTitle(ctx, tr.NavigationCreateWorkspace())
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
				d.loadWorkspaceCreateOptions(s)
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
					d.loadWorkspaceCreateOptions(s)
				}
			}
			t.DialogFooter(ctx).Children(cancel)
			return
		}
		n.Text(ctx, tr.NavigationWorkspaceName()).FontSize(t.UIFontSize)
		name := t.Input(ctx, &s.name, u.FieldOptions{Label: tr.NavigationWorkspaceName(), Placeholder: s.options.SuggestedName, Disabled: s.busy}).MaxLength(160)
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
					if d.workspaceCreate == s && s.open && serial == s.searchSerial {
						d.searchWorkspaceCreateReferences(s, false)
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
						d.searchWorkspaceCreateReferences(s, false)
					}
				} else if s.cursor != nil || s.loading {
					label := tr.NavigationLoadMoreReferences()
					if s.loading {
						label = tr.NavigationLoadingReferences()
					}
					if t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "sm", Disabled: s.loading || s.busy}).Clicked() {
						d.searchWorkspaceCreateReferences(s, true)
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
			save := t.Button(ctx, u.ButtonOptions{Label: tr.NavigationCreateWorkspace(), Disabled: d.runtimeRecovering || s.busy || s.base == ""}).Clicked()
			if s.open && !s.busy && s.base != "" && (save || name.Submitted() || branch.Submitted()) {
				d.commitWorkspaceCreate(s)
			}
		})
	})
}

func (d *desktop) commitWorkspaceCreate(s *sidebarWorkspaceCreate) {
	if d.runtimeRecovering || s.busy || d.projectMutationPending(s.project) {
		return
	}
	input := c.WorkspaceCreateInput{ProjectID: s.project, BindingID: s.binding, Name: s.name, BranchName: s.branch, BaseRef: s.base, ReuseExistingBranch: s.reuse == n.CheckOn}
	raw, _ := json.Marshal(input)
	if s.signature != string(raw) {
		s.signature, s.operation = string(raw), uuid.NewString()
	}
	input.OperationID = s.operation
	release := d.authorizeSSH(workspaceCreateHosts(s.bindings, s.binding))
	s.busy, s.err = true, nil
	current := d.beginWorkspaceCreationNavigation()
	d.runCloseWork(func() {
		var result c.WorkspaceCreateResult
		err := d.client.Request(context.Background(), "workspace.create", input, &result)
		mygo.RunOnMain(func() {
			release()
			d.finishWorkspaceCreate(s, current, result, err)
			d.window.Invalidate()
		})
	})
}

func (d *desktop) beginWorkspaceCreationNavigation() func() bool {
	d.clearDeferredWorkspaceNavigation()
	// Creation can take longer than an explicit selection or notification.
	// Reserve its priority without blocking those later navigation requests.
	d.sidebarNavigating = false
	return d.newWorkspaceNavigationIntent()
}

func (d *desktop) finishWorkspaceCreate(s *sidebarWorkspaceCreate, current func() bool, result c.WorkspaceCreateResult, err error) {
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
		d.selectWorkspace(result.Workspace.ID)
	}
}

func workspaceCreateHosts(bindings []c.ProjectHostBinding, id string) []string {
	for _, b := range bindings {
		if b.ID == id && b.Host.Kind == "ssh" && b.Host.ConnectionProfileID != nil {
			return []string{*b.Host.ConnectionProfileID}
		}
	}
	return nil
}
