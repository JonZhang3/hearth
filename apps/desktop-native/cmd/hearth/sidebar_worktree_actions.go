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

type worktreeRenameState struct {
	worktree, name, remoteHost string
	open, saving               bool
	err                        error
	dialog                     u.DialogState
}

func worktreeSidebarName(w c.Worktree) string {
	if w.DisplayName != nil && *w.DisplayName != nil && **w.DisplayName != "" {
		return **w.DisplayName
	}
	if w.Branch != nil && *w.Branch != "" {
		return *w.Branch
	}
	return filepath.Base(w.Path)
}

func (d *desktop) worktreeRenameDialog(ctx *n.Context) {
	s, t, tr := &d.worktreeRename, d.theme, d.tr
	t.DialogContent(ctx, &s.dialog, &s.open, u.DialogOptions{Title: tr.NavigationRenameWorktree(), CloseLabel: tr.CommonClose(), AllowDismiss: func(u.DialogDismissReason) bool { return !s.saving }}, func(n.Element) {
		t.DialogTitle(ctx, tr.NavigationRenameWorktree())
		input := t.Input(ctx, &s.name, u.FieldOptions{Label: tr.NavigationRenameWorktree(), Disabled: s.saving}).MaxLength(160)
		if s.err != nil {
			t.FieldError(ctx, tr.UserError(s.err, "userErrors.project"))
		}
		t.DialogFooter(ctx).Children(func() {
			save := t.Button(ctx, u.ButtonOptions{Label: tr.WorktreeSave(), Disabled: s.saving || strings.TrimSpace(s.name) == ""}).Clicked()
			if !s.saving && (save || input.Submitted()) && strings.TrimSpace(s.name) != "" {
				d.commitWorktreeRename()
			}
		})
	})
}

func (d *desktop) commitWorktreeRename() {
	s := &d.worktreeRename
	input := c.WorktreeUpdateInput{WorktreeID: s.worktree, DisplayName: strings.TrimSpace(s.name)}
	s.saving, s.err = true, nil
	release := func() {}
	if s.remoteHost != "" {
		release = d.authorizeSSH([]string{s.remoteHost})
	}
	d.runCloseWork(func() {
		var result c.Worktree
		err := d.client.Request(context.Background(), "worktree.update", input, &result)
		mygo.RunOnMain(func() {
			release()
			s.saving, s.err = false, err
			if err == nil {
				for i := range d.data.Projects {
					for j := range d.data.Projects[i].Worktrees {
						if d.data.Projects[i].Worktrees[j].ID == result.ID {
							d.data.Projects[i].Worktrees[j] = result
						}
					}
				}
				s.open = false
				d.sidebarWorktreeFocus = input.WorktreeID
			}
			d.window.Invalidate()
		})
	})
}

func (d *desktop) worktreeHoverDetails(ctx *n.Context, state *u.HoverCardState, anchor n.Element, project c.ProjectWithWorktrees, worktree c.Worktree, region string) {
	t, tr := d.theme, d.tr
	menu := d.worktreeMenus[region+":"+worktree.ID]
	t.HoverCard(ctx, state, anchor, nil, u.HoverCardOptions{Label: worktreeSidebarName(worktree), Width: 320, Side: u.SheetRight, SideOffset: 8, OpenDelay: 250 * time.Millisecond, CloseDelay: 100 * time.Millisecond, AlignStart: true, Suppressed: d.sidebarNavigating || menu != nil && menu.Open}, func(panel n.Element) {
		panel.Column().Gap(10).Children(func() {
			n.Row(ctx).FillWidth().AlignItems(n.Start).Gap(8).Children(func() {
				n.Text(ctx, worktreeSidebarName(worktree)).Grow(1).MinWidth(0).Wrap()
				if project.Project.VCS == "git" {
					label := tr.NavigationLinkedWorktree()
					if worktree.IsMainWorktree {
						label = tr.NavigationMainWorktree()
					}
					n.Text(ctx, label).Padding(2, 8).Radius(u.RadiusFull).Border(1, t.Tokens.Color("edge")).FontSize(t.CaptionFontSize())
				}
			})
			if project.Project.VCS == "git" {
				branch := tr.NavigationDetachedHead()
				if worktree.Branch != nil {
					branch = *worktree.Branch
				}
				d.worktreeDetailLine(ctx, "GitBranchIcon", tr.NavigationBranchName(), branch)
			}
			d.worktreeDetailLine(ctx, "Folder01Icon", tr.NavigationWorktreePath(), worktree.Path)
			if project.HostBindings != nil && worktree.BindingID != nil {
				for _, binding := range *project.HostBindings {
					if binding.ID != *worktree.BindingID || binding.Host.Kind != "ssh" || binding.Host.ConnectionProfileID == nil {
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

func (d *desktop) worktreeDetailLine(ctx *n.Context, icon, label, value string) {
	n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Start).Role(n.RoleGroup).Label(label).Children(func() {
		n.Icon(ctx, icons.Get(icon, false)).Size(14, 14).Shrink(0).TextColor(d.theme.Tokens.Color("muted-foreground"))
		n.Text(ctx, value).Wrap().Grow(1).MinWidth(0).Selectable()
	})
}

type sidebarWorktreeRemoval struct {
	remoteHost                   string
	open, busy                   bool
	worktree                     c.Worktree
	inspection                   *c.WorktreeRemoveInspection
	deleteWorktree, deleteBranch n.CheckState
	dialog                       u.DialogState
	err                          error
}

// releaseRemovedWorktreeViews runs after Runtime has retired the session.
func (d *desktop) releaseRemovedWorktreeViews(worktree string) {
	d.recordWorktreePublication(worktree, nil)
	for target := range d.retiredTerminalTabs {
		if target.worktree == worktree {
			delete(d.retiredTerminalTabs, target)
		}
	}
	delete(d.tabs, worktree)
	d.forgetSidebarWorktreeAgents(worktree)
	if view := d.explorer.views[worktree]; view != nil {
		d.stopExplorerView(view)
		view.loader.Close()
		delete(d.explorer.views, worktree)
	}
	d.explorer.order = slices.DeleteFunc(d.explorer.order, func(id string) bool { return id == worktree })
	if timer := d.explorer.draftTimers[worktree]; timer != nil {
		timer.Stop()
		delete(d.explorer.draftTimers, worktree)
	}
	for id, file := range d.explorer.files {
		if file.tab != nil && file.tab.WorktreeID == worktree {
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
		if view.worktreeID == worktree {
			if view.saveTimer != nil {
				view.saveTimer.Stop()
			}
			view.composerMenu.invalidateResources()
			delete(d.chat.views, id)
		}
	}
	delete(d.chat.externalFolders, worktree)
	for key := range d.chat.linkDirectories {
		if key[0] == worktree {
			delete(d.chat.linkDirectories, key)
		}
	}
	for id, terminal := range d.terminals {
		if terminal.worktreeID == worktree {
			d.releaseTerminalView(id)
		}
	}
	for key, page := range d.browser.pages {
		if key.worktree == worktree {
			d.releaseBrowserPage(key, page)
		}
	}
	for id, view := range d.sourceControl.diffs {
		if view.tab.WorktreeID == worktree {
			d.removeSourceDiff(id)
		}
	}
	delete(d.sourceControl.worktrees, worktree)
}

func (d *desktop) openSidebarWorktreeRemoval(w c.Worktree, host string) {
	s := &sidebarWorktreeRemoval{open: true, worktree: w, remoteHost: host}
	d.worktreeRemoval = s
	d.inspectSidebarWorktreeRemoval(s)
}

func (d *desktop) inspectSidebarWorktreeRemoval(s *sidebarWorktreeRemoval) {
	s.busy, s.err, s.inspection = true, nil, nil
	method, release := "worktree.remove.inspect", func() {}
	if s.remoteHost != "" {
		method, release = "worktree.detach.inspect", d.authorizeSSH([]string{s.remoteHost})
	}
	go func() {
		var result c.WorktreeRemoveInspection
		err := d.client.Request(context.Background(), method, c.WorktreeRemoveInput{WorktreeID: s.worktree.ID}, &result)
		mygo.RunOnMain(func() {
			release()
			if d.worktreeRemoval != s || !s.open {
				return
			}
			s.busy, s.err = false, err
			if err == nil {
				s.inspection = &result
				if result.Branch == nil || s.worktree.Branch == nil || *result.Branch != *s.worktree.Branch {
					s.deleteBranch = n.CheckOff
				}
				s.worktree.Branch = result.Branch
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) worktreeRemovalDialog(ctx *n.Context) {
	s := d.worktreeRemoval
	if s == nil {
		return
	}
	t, tr := d.theme, d.tr
	description := tr.NavigationRemoveWorktreeDescription()
	if s.deleteWorktree == n.CheckOn {
		description = tr.NavigationRemoveWorktreeDeleteDescription()
	}
	description = strings.NewReplacer("<worktreeName/>", worktreeSidebarName(s.worktree), "<worktreeName>", worktreeSidebarName(s.worktree), "</worktreeName>", "").Replace(description)
	title, label := tr.NavigationRemoveWorktree(), tr.NavigationRemoveWorktree()
	if s.remoteHost != "" {
		title, label = tr.NavigationDetachWorktreeTitle(worktreeSidebarName(s.worktree)), tr.NavigationDetachWorktree()
		description = tr.NavigationDetachWorktreeDescription()
	}
	options := u.AlertDialogOptions{Title: title, Description: description, AnimateHeight: true, AllowDismiss: func(u.DialogDismissReason) bool { return !s.busy || s.inspection == nil }}
	t.AlertDialogContent(ctx, &s.dialog, &s.open, options, func(n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() {
			t.AlertDialogTitle(ctx, options.Title)
			t.AlertDialogDescription(ctx, description)
			if s.worktree.Path != "" {
				n.Text(ctx, s.worktree.Path).Font(t.CodeFont).FontSize(t.UIFontSize).MaxWidthPercent(100).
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
					message = tr.NavigationDetachWorktreeBlocked()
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
				d.inspectSidebarWorktreeRemoval(s)
			}
			t.AlertDialogCancel(ctx, &s.open, options, u.ButtonOptions{Label: tr.CommonCancel(), Disabled: s.busy && s.inspection != nil})
			if t.AlertDialogAction(ctx, &s.open, options, u.ButtonOptions{Label: label, Variant: u.ButtonDestructive, Disabled: s.busy || s.inspection == nil || len(blockers) > 0 || d.worktreeWritePending(s.worktree.ID)}, true).Clicked() {
				d.commitSidebarWorktreeRemoval(s)
			}
		})
	})
}

func (d *desktop) commitSidebarWorktreeRemoval(s *sidebarWorktreeRemoval) {
	if s.busy || d.worktreeWritePending(s.worktree.ID) || d.worktreeUnavailable(s.worktree.ID) {
		return
	}
	s.busy, s.err = true, nil
	in := c.WorktreeRemoveInput{WorktreeID: s.worktree.ID, DeleteWorktree: s.deleteWorktree == n.CheckOn, DeleteBranch: s.deleteBranch == n.CheckOn, ExpectedBranch: s.inspection.Branch}
	before := *d.data.Application
	readVersion := d.worktreePublicationVersion
	method, release := "worktree.remove", func() {}
	if s.remoteHost != "" {
		method, release = "worktree.detach", d.authorizeSSH([]string{s.remoteHost})
	}
	d.runCloseWork(func() {
		ctx := context.Background()
		var result c.WorktreeRemoveResult
		err := d.client.Request(ctx, method, in, &result)
		var next *app.ActivatedProjects
		var sidebar *c.SidebarState
		if err == nil {
			if before.CurrentWorktreeID != nil && *before.CurrentWorktreeID == s.worktree.ID {
				next, err = d.owner.AfterWorktreeRemoval(ctx, s.worktree.ID, before)
				if err != nil {
					// The removal is already committed. Keep the authoritative
					// standalone fallback if activating the next Worktree fails.
					next, _ = d.owner.Load(ctx)
				}
			}
			sidebar, _ = d.client.GetSidebarState(ctx)
		}
		mygo.RunOnMain(func() {
			release()
			s.busy, s.err = false, err
			if result.Projects != nil {
				if next != nil && d.data.Session != nil && d.data.Session.WorktreeID == s.worktree.ID {
					next.Session = d.withoutRetiredTerminals(d.worktreeSessionAfterRead(next.Session, readVersion))
					if d.sidebarNavigating {
						d.navigationFallback = next
						d.data.Projects = result.Projects
					} else {
						d.data = next
					}
				} else {
					d.data.Projects = result.Projects
					if !d.sidebarNavigating && d.data.Session != nil && d.data.Session.WorktreeID == s.worktree.ID {
						current := *d.data.Application
						current.CurrentProjectID, current.CurrentWorktreeID = nil, nil
						current.CurrentView = "standalone-chat"
						d.data.Application, d.data.Session = &current, nil
					}
				}
				if sidebar != nil {
					d.sidebarState = sidebar
				}
				d.releaseRemovedWorktreeViews(s.worktree.ID)
				if result.PreservedBranch != nil {
					d.toasts.Show(u.ToastWarning, d.tr.NavigationBranchPreservedWarning(result.PreservedBranch.BranchName), u.ToastOptions{})
				}
				if s.remoteHost != "" {
					d.toasts.Show(u.ToastSuccess, d.tr.NavigationWorktreeDetached(worktreeSidebarName(s.worktree)), u.ToastOptions{})
				}
				if err != nil {
					d.toasts.Show(u.ToastError, d.tr.UserError(err, "userErrors.project"), u.ToastOptions{})
				}
				if d.collapsedWorktrees[s.worktree.ID] {
					d.toggleSidebarDisclosure("worktree", s.worktree.ID)
				}
				s.open = false
				d.updateSSHAuthenticationScope()
			}
			d.window.Invalidate()
		})
	})
}
