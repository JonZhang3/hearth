package main

import (
	"context"
	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"slices"
	"strconv"
)

type projectRemovalState struct {
	open, busy bool
	project    c.ProjectWithWorktrees
	inspection *c.ProjectRemoveInspection
	failure    i18n.UserMessage
	dialog     u.DialogState
}

func (d *desktop) openProjectRemoval(project c.ProjectWithWorktrees) {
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
				s.failure = d.tr.ExplainError(err, "userErrors.project")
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
			d.removalBlockers(ctx, s.inspection.Blockers, nil)
		} else if s.inspection != nil && len(s.inspection.Running) > 0 {
			n.Text(ctx, tr.NavigationRemoveProjectRunning()).FontSize(t.UIFontSize)
			rows := make([]runningRow, len(s.inspection.Running))
			for i, item := range s.inspection.Running {
				rows[i] = runningRow{"ComputerTerminal01Icon", item.Title, ""}
				switch item.Kind {
				case "command":
					rows[i].icon = "PlayIcon"
				case "service":
					rows[i].icon, rows[i].detail = backgroundTaskIcon(true, item.Web), ":"+strconv.Itoa(item.Port)
				case "task":
					rows[i].icon = backgroundTaskIcon(false, false)
				}
			}
			d.runningList(ctx, rows)
		}
		if s.failure.Text != "" {
			d.failureNotice(ctx, "", s.failure)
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
	s.failure = i18n.UserMessage{}
	release := d.authorizeSSH(projectSSHHosts(s.project))
	stop := []string{}
	for _, item := range s.inspection.Running {
		stop = append(stop, item.ID)
	}
	before := *d.data.Application
	readVersion := d.worktreePublicationVersion
	d.runCloseWork(func() {
		var inspection *c.ProjectRemoveInspection
		next, err := d.client.RemoveProject(context.Background(), s.project.Project.ID, stop)
		var activated *app.ActivatedProjects
		var sidebar *c.SidebarState
		removed := err == nil
		if removed {
			activated, err = d.owner.AfterProjectRemoval(context.Background(), s.project.Project.ID, before)
		}
		if !removed {
			// What runs or blocks may have changed since the dialog opened.
			inspection, _ = d.client.InspectProjectRemoval(context.Background(), s.project.Project.ID)
		}
		if err == nil {
			sidebar, err = d.client.GetSidebarState(context.Background())
		}
		mygo.RunOnMain(func() {
			release()
			if removed {
				d.data.Projects = next
				if activated != nil && d.data.Application.CurrentProjectID != nil && *d.data.Application.CurrentProjectID == s.project.Project.ID {
					activated.Session = d.withoutRetiredTerminals(d.chatViewAfterRead(activated.Session, readVersion))
					if d.sidebarNavigating {
						d.navigationFallback = activated
					} else {
						d.data = activated
					}
				}
				if sidebar != nil {
					d.sidebarState = sidebar
				}
				for _, worktree := range s.project.Worktrees {
					d.releaseRemovedChatViews(worktree.ID)
				}
				delete(d.collapsed, s.project.Project.ID)
				delete(d.projectIcons, s.project.Project.ID)
				if view := &d.projectCommandsView; view.project.Project.ID == s.project.Project.ID {
					view.open = false
				}
				d.forgetProjectScripts(s.project.Project.ID)
			}
			d.updateSSHAuthenticationScope()
			s.busy = false
			if err != nil {
				s.failure = d.tr.ExplainError(err, "userErrors.project")
				if inspection != nil {
					s.inspection = inspection
				}
			} else {
				s.open = false
			}
			d.window.Invalidate()
		})
	})
}

func (d *desktop) projectRemovalBlocked(s *projectRemovalState) bool {
	return s.busy || s.inspection == nil || len(s.inspection.Blockers) > 0 ||
		slices.ContainsFunc(s.project.Worktrees, func(worktree c.Worktree) bool {
			return d.worktreeWritePending(worktree.ID) || d.worktreeBusy(worktree.ID)
		})
}
