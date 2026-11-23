package main

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type workspaceRenameState struct {
	workspace, name, remoteHost string
	open, saving                bool
	err                         error
	dialog                      u.DialogState
}

func workspaceSidebarName(w c.Workspace) string {
	if w.DisplayName != nil && *w.DisplayName != nil && **w.DisplayName != "" {
		return **w.DisplayName
	}
	if w.Branch != nil && *w.Branch != "" {
		return *w.Branch
	}
	return filepath.Base(w.Path)
}

func (d *desktop) workspaceRenameDialog(ctx *n.Context) {
	s, t, tr := &d.workspaceRename, d.theme, d.tr
	t.DialogContent(ctx, &s.dialog, &s.open, u.DialogOptions{Title: tr.NavigationRenameWorkspace(), CloseLabel: tr.CommonClose(), AllowDismiss: func(u.DialogDismissReason) bool { return !s.saving }}, func(n.Element) {
		t.DialogTitle(ctx, tr.NavigationRenameWorkspace())
		input := t.Input(ctx, &s.name, u.FieldOptions{Label: tr.NavigationRenameWorkspace(), Disabled: s.saving}).MaxLength(160)
		if s.err != nil {
			t.FieldError(ctx, tr.UserError(s.err, "userErrors.project"))
		}
		t.DialogFooter(ctx).Children(func() {
			save := t.Button(ctx, u.ButtonOptions{Label: tr.WorkspaceSave(), Disabled: s.saving || strings.TrimSpace(s.name) == ""}).Clicked()
			if !s.saving && (save || input.Submitted()) && strings.TrimSpace(s.name) != "" {
				d.commitWorkspaceRename()
			}
		})
	})
}

func (d *desktop) commitWorkspaceRename() {
	s := &d.workspaceRename
	input := c.WorkspaceUpdateInput{WorkspaceID: s.workspace, DisplayName: strings.TrimSpace(s.name)}
	s.saving, s.err = true, nil
	release := func() {}
	if s.remoteHost != "" {
		release = d.authorizeSSH([]string{s.remoteHost})
	}
	d.runCloseWork(func() {
		var result c.Workspace
		err := d.client.Request(context.Background(), "workspace.update", input, &result)
		mygo.RunOnMain(func() {
			release()
			s.saving, s.err = false, err
			if err == nil {
				for i := range d.data.Projects {
					for j := range d.data.Projects[i].Workspaces {
						if d.data.Projects[i].Workspaces[j].ID == result.ID {
							d.data.Projects[i].Workspaces[j] = result
						}
					}
				}
				s.open = false
				d.sidebarWorkspaceFocus = input.WorkspaceID
			}
			d.window.Invalidate()
		})
	})
}

func (d *desktop) workspaceHoverDetails(ctx *n.Context, state *u.HoverCardState, anchor n.Element, project c.ProjectWithWorkspaces, workspace c.Workspace, region string) {
	t, tr := d.theme, d.tr
	menu := d.workspaceMenus[region+":"+workspace.ID]
	t.HoverCard(ctx, state, anchor, nil, u.HoverCardOptions{Label: workspaceSidebarName(workspace), Width: 320, Side: u.SheetRight, SideOffset: 8, OpenDelay: 250 * time.Millisecond, CloseDelay: 100 * time.Millisecond, AlignStart: true, Suppressed: d.sidebarNavigating || menu != nil && menu.Open}, func(panel n.Element) {
		panel.Column().Gap(10).Children(func() {
			n.Row(ctx).FillWidth().AlignItems(n.Start).Gap(8).Children(func() {
				n.Text(ctx, workspaceSidebarName(workspace)).Grow(1).MinWidth(0).Wrap()
				if project.Project.VCS == "git" {
					label := tr.NavigationLinkedWorktree()
					if workspace.IsMainWorktree {
						label = tr.NavigationMainWorktree()
					}
					n.Text(ctx, label).Padding(2, 8).Radius(u.RadiusFull).Border(1, t.Tokens.Color("edge")).FontSize(t.CaptionFontSize())
				}
			})
			if project.Project.VCS == "git" {
				branch := tr.NavigationDetachedHead()
				if workspace.Branch != nil {
					branch = *workspace.Branch
				}
				d.workspaceDetailLine(ctx, "GitBranchIcon", tr.NavigationBranchName(), branch)
			}
			d.workspaceDetailLine(ctx, "Folder01Icon", tr.NavigationWorkspacePath(), workspace.Path)
			if project.HostBindings != nil && workspace.BindingID != nil {
				for _, binding := range *project.HostBindings {
					if binding.ID != *workspace.BindingID || binding.Host.Kind != "ssh" || binding.Host.ConnectionProfileID == nil {
						continue
					}
					label := tr.SshStatusDisconnected()
					switch d.sshAuth.connections[*binding.Host.ConnectionProfileID].Status {
					case "connected":
						label = tr.SshStatusConnected()
					case "connecting":
						label = tr.SshStatusConnecting()
					case "error":
						label = tr.SshStatusError()
					}
					state := d.sshAuth.connections[*binding.Host.ConnectionProfileID]
					n.Column(ctx).FillWidth().Gap(4).Padding(10, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(t.Tokens.Color("edge")).Children(func() {
						title := n.Text(ctx, "SSH · "+label).FontWeight(500)
						if state.Status == "error" {
							title.TextColor(t.Tokens.Color("destructive"))
							if state.Error != nil {
								n.Text(ctx, state.Error.Message).Wrap().Selectable()
							}
						}
					})
				}
			}
		})
	})
}

func (d *desktop) workspaceDetailLine(ctx *n.Context, icon, label, value string) {
	n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Start).Role(n.RoleGroup).Label(label).Children(func() {
		n.Icon(ctx, icons.Get(icon, false)).Size(14, 14).Shrink(0).TextColor(d.theme.Tokens.Color("muted-foreground"))
		n.Text(ctx, value).Wrap().Grow(1).MinWidth(0).Selectable()
	})
}

type sidebarWorkspaceRemoval struct {
	remoteHost                   string
	open, busy                   bool
	workspace                    c.Workspace
	inspection                   *c.WorkspaceRemoveInspection
	deleteWorktree, deleteBranch n.CheckState
	dialog                       u.DialogState
	err                          error
}

// releaseRemovedWorkspaceViews runs after Runtime has retired the session.
func (d *desktop) releaseRemovedWorkspaceViews(workspace string) {
	d.recordWorkspacePublication(workspace, nil)
	for target := range d.retiredTerminalTabs {
		if target.workspace == workspace {
			delete(d.retiredTerminalTabs, target)
		}
	}
	delete(d.tabs, workspace)
	d.forgetSidebarWorkspaceAgents(workspace)
	if view := d.explorer.views[workspace]; view != nil {
		d.stopExplorerView(view)
		view.loader.Close()
		delete(d.explorer.views, workspace)
	}
	d.explorer.order = slices.DeleteFunc(d.explorer.order, func(id string) bool { return id == workspace })
	if timer := d.explorer.draftTimers[workspace]; timer != nil {
		timer.Stop()
		delete(d.explorer.draftTimers, workspace)
	}
	for id, file := range d.explorer.files {
		if file.tab != nil && file.tab.WorkspaceID == workspace {
			file.closeFilePDF()
			file.picture.closeView()
			if file.markdown.cancel != nil {
				file.markdown.cancel()
			}
			if file.autoSaveTimer != nil {
				file.autoSaveTimer.Stop()
			}
			delete(d.explorer.files, id)
		}
	}
	for id, view := range d.chat.views {
		if view.workspaceID == workspace {
			if view.saveTimer != nil {
				view.saveTimer.Stop()
			}
			view.composerMenu.invalidateResources()
			delete(d.chat.views, id)
		}
	}
	delete(d.chat.externalFolders, workspace)
	for key := range d.chat.linkDirectories {
		if key[0] == workspace {
			delete(d.chat.linkDirectories, key)
		}
	}
	for id, terminal := range d.terminals {
		if terminal.workspaceID == workspace {
			d.releaseTerminalView(id)
		}
	}
	for key, page := range d.browser.pages {
		if key.workspace == workspace {
			d.releaseBrowserPage(key, page)
		}
	}
	for id, view := range d.sourceControl.diffs {
		if view.tab.WorkspaceID == workspace {
			d.removeSourceDiff(id)
		}
	}
	delete(d.sourceControl.workspaces, workspace)
}

func (d *desktop) openSidebarWorkspaceRemoval(w c.Workspace, host string) {
	s := &sidebarWorkspaceRemoval{open: true, workspace: w, remoteHost: host}
	d.workspaceRemoval = s
	d.inspectSidebarWorkspaceRemoval(s)
}

func (d *desktop) inspectSidebarWorkspaceRemoval(s *sidebarWorkspaceRemoval) {
	s.busy, s.err, s.inspection = true, nil, nil
	method, release := "workspace.remove.inspect", func() {}
	if s.remoteHost != "" {
		method, release = "workspace.detach.inspect", d.authorizeSSH([]string{s.remoteHost})
	}
	go func() {
		var result c.WorkspaceRemoveInspection
		err := d.client.Request(context.Background(), method, c.WorkspaceRemoveInput{WorkspaceID: s.workspace.ID}, &result)
		mygo.RunOnMain(func() {
			release()
			if d.workspaceRemoval != s || !s.open {
				return
			}
			s.busy, s.err = false, err
			if err == nil {
				s.inspection = &result
				if result.Branch == nil || s.workspace.Branch == nil || *result.Branch != *s.workspace.Branch {
					s.deleteBranch = n.CheckOff
				}
				s.workspace.Branch = result.Branch
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) workspaceRemovalDialog(ctx *n.Context) {
	s := d.workspaceRemoval
	if s == nil {
		return
	}
	t, tr := d.theme, d.tr
	description := tr.NavigationRemoveWorkspaceDescription()
	if s.deleteWorktree == n.CheckOn {
		description = tr.NavigationRemoveWorkspaceDeleteDescription()
	}
	description = strings.NewReplacer("<workspaceName/>", workspaceSidebarName(s.workspace), "<workspaceName>", workspaceSidebarName(s.workspace), "</workspaceName>", "").Replace(description)
	title, label := tr.NavigationRemoveWorkspace(), tr.NavigationRemoveWorkspace()
	if s.remoteHost != "" {
		title, label = tr.NavigationDetachWorkspaceTitle(workspaceSidebarName(s.workspace)), tr.NavigationDetachWorkspace()
		description = tr.NavigationDetachWorkspaceDescription()
	}
	options := u.AlertDialogOptions{Title: title, Description: description, AnimateHeight: true, AllowDismiss: func(u.DialogDismissReason) bool { return !s.busy || s.inspection == nil }}
	t.AlertDialogContent(ctx, &s.dialog, &s.open, options, func(n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() {
			t.AlertDialogTitle(ctx, options.Title)
			t.AlertDialogDescription(ctx, description)
			if s.workspace.Path != "" {
				n.Text(ctx, s.workspace.Path).Font(t.CodeFont).FontSize(t.UIFontSize).MaxWidthPercent(100).
					Wrap().Selectable().Background(t.Tokens.Color("muted")).
					Radius(t.UIFontSize*.375).Padding(t.UIFontSize*.125, t.UIFontSize*.375)
			}
		})
		blockers := []string{}
		if s.inspection != nil {
			if s.remoteHost == "" {
				n.Row(ctx).Gap(8).AlignItems(n.Center).Children(func() {
					t.Checkbox(ctx, &s.deleteWorktree, u.CheckboxOptions{Label: tr.NavigationDeleteWorktreeDirectory(), Disabled: s.busy})
					n.Text(ctx, tr.NavigationDeleteWorktreeDirectory())
				})
				if s.deleteWorktree == n.CheckOn && s.inspection.Branch != nil {
					n.Row(ctx).Gap(8).AlignItems(n.Center).Children(func() {
						t.Checkbox(ctx, &s.deleteBranch, u.CheckboxOptions{Label: tr.NavigationDeleteLocalBranch(), Disabled: s.busy})
						n.Text(ctx, tr.NavigationDeleteLocalBranch())
					})
				} else {
					s.deleteBranch = n.CheckOff
				}
				if s.deleteBranch == n.CheckOn && s.inspection.MergeStatus == "unmerged" {
					t.FieldError(ctx, tr.NavigationUnmergedBranchWarning())
				}
			}
			for _, blocker := range s.inspection.Blockers {
				if s.remoteHost != "" || blocker != "dirty-files" || s.deleteWorktree == n.CheckOn {
					blockers = append(blockers, blocker)
				}
			}
			if len(blockers) > 0 {
				message := tr.NavigationRemovalBlocked(strings.Join(blockers, ", "))
				if s.remoteHost != "" {
					message = tr.NavigationDetachWorkspaceBlocked()
				}
				t.FieldError(ctx, message)
			}
		} else if s.busy {
			n.Row(ctx).FillWidth().MinHeight(24).Center().Children(func() {
				t.Spinner(ctx, tr.NavigationInspectingRemoval())
			})
		}
		if s.err != nil {
			t.FieldError(ctx, tr.UserError(s.err, "userErrors.project"))
		}
		t.AlertDialogFooter(ctx, options).Children(func() {
			refresh := t.Button(ctx, u.ButtonOptions{Label: tr.CommonRefresh(), Variant: u.ButtonOutline, Disabled: s.busy})
			if width, _ := ctx.Size(); width >= 640 {
				n.Box(ctx).Grow(1).AccessHidden(true)
			} else {
				refresh.AlignSelf(n.Start)
			}
			if refresh.Clicked() {
				d.inspectSidebarWorkspaceRemoval(s)
			}
			t.AlertDialogCancel(ctx, &s.open, options, u.ButtonOptions{Label: tr.CommonCancel(), Disabled: s.busy && s.inspection != nil})
			if t.AlertDialogAction(ctx, &s.open, options, u.ButtonOptions{Label: label, Variant: u.ButtonDestructive, Disabled: s.busy || s.inspection == nil || len(blockers) > 0 || d.workspaceWritePending(s.workspace.ID)}, true).Clicked() {
				d.commitSidebarWorkspaceRemoval(s)
			}
		})
	})
}

func (d *desktop) commitSidebarWorkspaceRemoval(s *sidebarWorkspaceRemoval) {
	if s.busy || d.workspaceWritePending(s.workspace.ID) || d.workspaceUnavailable(s.workspace.ID) {
		return
	}
	s.busy, s.err = true, nil
	in := c.WorkspaceRemoveInput{WorkspaceID: s.workspace.ID, DeleteWorktree: s.deleteWorktree == n.CheckOn, DeleteBranch: s.deleteBranch == n.CheckOn, ExpectedBranch: s.inspection.Branch}
	before := *d.data.Application
	readVersion := d.workspacePublicationVersion
	method, release := "workspace.remove", func() {}
	if s.remoteHost != "" {
		method, release = "workspace.detach", d.authorizeSSH([]string{s.remoteHost})
	}
	d.runCloseWork(func() {
		ctx := context.Background()
		var result c.WorkspaceRemoveResult
		err := d.client.Request(ctx, method, in, &result)
		var next *app.ActivatedProjects
		var sidebar *c.SidebarState
		if err == nil {
			if before.CurrentWorkspaceID != nil && *before.CurrentWorkspaceID == s.workspace.ID {
				next, err = d.owner.AfterWorkspaceRemoval(ctx, s.workspace.ID, before)
				if err != nil {
					// The removal is already committed. Keep the authoritative
					// standalone fallback if activating the next Workspace fails.
					next, _ = d.owner.Load(ctx)
				}
			}
			sidebar, _ = d.client.GetSidebarState(ctx)
		}
		mygo.RunOnMain(func() {
			release()
			s.busy, s.err = false, err
			if result.Projects != nil {
				if next != nil && d.data.Session != nil && d.data.Session.WorkspaceID == s.workspace.ID {
					next.Session = d.withoutRetiredTerminals(d.workspaceSessionAfterRead(next.Session, readVersion))
					if d.sidebarNavigating {
						d.navigationFallback = next
						d.data.Projects = result.Projects
					} else {
						d.data = next
					}
				} else {
					d.data.Projects = result.Projects
					if !d.sidebarNavigating && d.data.Session != nil && d.data.Session.WorkspaceID == s.workspace.ID {
						current := *d.data.Application
						current.CurrentProjectID, current.CurrentWorkspaceID = nil, nil
						current.CurrentView = "standalone-chat"
						d.data.Application, d.data.Session = &current, nil
					}
				}
				if sidebar != nil {
					d.sidebarState = sidebar
				}
				d.releaseRemovedWorkspaceViews(s.workspace.ID)
				if result.PreservedBranch != nil {
					d.toasts.Show(u.ToastWarning, d.tr.NavigationBranchPreservedWarning(result.PreservedBranch.BranchName), u.ToastOptions{})
				}
				if s.remoteHost != "" {
					d.toasts.Show(u.ToastSuccess, d.tr.NavigationWorkspaceDetached(workspaceSidebarName(s.workspace)), u.ToastOptions{})
				}
				if err != nil {
					d.toasts.Show(u.ToastError, d.tr.UserError(err, "userErrors.project"), u.ToastOptions{})
				}
				if d.collapsedWorkspaces[s.workspace.ID] {
					d.toggleSidebarDisclosure("workspace", s.workspace.ID)
				}
				s.open = false
				d.updateSSHAuthenticationScope()
			}
			d.window.Invalidate()
		})
	})
}
