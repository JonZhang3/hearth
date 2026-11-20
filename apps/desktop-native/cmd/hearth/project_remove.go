package main

import (
	"context"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"slices"
	"strings"
)

type projectRemovalState struct {
	open, busy bool
	project    c.ProjectWithWorkspaces
	inspection *c.ProjectRemoveInspection
	failure    string
	dialog     u.DialogState
}

func (d *desktop) openProjectRemoval(project c.ProjectWithWorkspaces) {
	s := &projectRemovalState{open: true, project: project}
	d.removal = s
	release := d.authorizeSSH(projectSSHHosts(project))
	go func() {
		inspection, err := d.client.InspectProjectRemoval(context.Background(), project.Project.ID)
		mygo.RunOnMain(func() {
			release()
			// An old inspection cannot repopulate a dismissed or different Project dialog.
			if d.removal != s || !s.open {
				return
			}
			if err != nil {
				s.failure = d.tr.UserErrorsProject()
			} else {
				s.inspection = inspection
			}
			d.window.Invalidate()
		})
	}()
}
func (d *desktop) projectRemovalDialog(ctx *n.Context) {
	s := d.removal
	if s == nil {
		return
	}
	t, tr := d.theme, d.tr
	description := tr.NavigationRemoveProjectDescription(s.project.Project.Name)
	options := u.AlertDialogOptions{Title: tr.NavigationRemoveProject(), Description: description, AllowDismiss: func(u.DialogDismissReason) bool { return !s.busy }}
	t.AlertDialogContent(ctx, &s.dialog, &s.open, options, func(panel n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() { t.AlertDialogTitle(ctx, options.Title); t.AlertDialogDescription(ctx, description) })
		if s.inspection != nil && len(s.inspection.Blockers) > 0 {
			n.Text(ctx, tr.NavigationRemovalBlocked(strings.Join(s.inspection.Blockers, ", "))).Role(n.RoleAlert).TextColor(t.Tokens.Color("destructive"))
		}
		if s.failure != "" {
			n.Text(ctx, s.failure).Role(n.RoleAlert).TextColor(t.Tokens.Color("destructive"))
		}
		t.AlertDialogFooter(ctx, options).Children(func() {
			if t.AlertDialogCancel(ctx, &s.open, options, u.ButtonOptions{Label: tr.CommonCancel(), Disabled: s.busy}).Clicked() {
				s.open = false
			}
			if t.AlertDialogAction(ctx, &s.open, options, u.ButtonOptions{Label: tr.NavigationRemoveProject(), Variant: u.ButtonDestructive, Disabled: d.projectRemovalBlocked(s)}, true).Clicked() {
				d.removeProject(s)
			}
		})
	})
}
func (d *desktop) removeProject(s *projectRemovalState) {
	if d.projectRemovalBlocked(s) {
		return
	}
	s.busy = true
	s.failure = ""
	release := d.authorizeSSH(projectSSHHosts(s.project))
	before := *d.data.Application
	readVersion := d.workspacePublicationVersion
	d.runCloseWork(func() {
		next, err := d.client.RemoveProject(context.Background(), s.project.Project.ID)
		var activated *app.ActivatedProjects
		var sidebar *c.SidebarState
		removed := err == nil
		if removed {
			activated, err = d.owner.AfterProjectRemoval(context.Background(), s.project.Project.ID, before)
		}
		if err == nil {
			sidebar, err = d.client.GetSidebarState(context.Background())
		}
		mygo.RunOnMain(func() {
			release()
			if removed {
				d.data.Projects = next
				if activated != nil && d.data.Application.CurrentProjectID != nil && *d.data.Application.CurrentProjectID == s.project.Project.ID {
					activated.Session = d.withoutRetiredTerminals(d.workspaceSessionAfterRead(activated.Session, readVersion))
					if d.sidebarNavigating {
						d.navigationFallback = activated
					} else {
						d.data = activated
					}
				}
				if sidebar != nil {
					d.sidebarState = sidebar
				}
				for _, workspace := range s.project.Workspaces {
					d.releaseRemovedWorkspaceViews(workspace.ID)
				}
				delete(d.collapsed, s.project.Project.ID)
				delete(d.projectIcons, s.project.Project.ID)
				if view := &d.projectCommandsView; view.project.Project.ID == s.project.Project.ID {
					view.open = false
					view.request++
					view.items = nil
				}
			}
			d.updateSSHAuthenticationScope()
			s.busy = false
			if err != nil {
				s.failure = d.tr.UserErrorsProject()
			} else {
				s.open = false
			}
			d.window.Invalidate()
		})
	})
}

func (d *desktop) projectRemovalBlocked(s *projectRemovalState) bool {
	return s.busy || s.inspection == nil || len(s.inspection.Blockers) > 0 ||
		slices.ContainsFunc(s.project.Workspaces, func(workspace c.Workspace) bool {
			return d.workspaceWritePending(workspace.ID) || d.workspaceUnavailable(workspace.ID)
		})
}
