package main

import (
	"context"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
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

func (d *desktop) worktreeRenameDialog(ctx *n.Context) {
	s, t, tr := &d.worktreeRename, d.theme, d.tr
	t.DialogContent(ctx, &s.dialog, &s.open, u.DialogOptions{Title: tr.NavigationRenameWorktree(), CloseLabel: tr.CommonClose(), AllowDismiss: func(u.DialogDismissReason) bool { return !s.saving }}, func(n.Element) {
		t.DialogTitle(ctx, tr.NavigationRenameWorktree())
		input := t.Input(ctx, &s.name, u.FieldOptions{Label: tr.NavigationRenameWorktree(), Disabled: s.saving}).MaxLength(160)
		if s.err != nil {
			d.errorNotice(ctx, s.err, "userErrors.project")
		}
		t.DialogFooter(ctx).Children(func() {
			save := t.Button(ctx, u.ButtonOptions{Label: tr.ViewSave(), Disabled: s.saving || strings.TrimSpace(s.name) == ""}).Clicked()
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
			}
			d.window.Invalidate()
		})
	})
}

type sidebarWorktreeRemoval struct {
	remoteHost                   string
	open, busy                   bool
	worktree                     c.Worktree
	inspection                   *c.WorktreeRemoveInspection
	deleteWorktree, deleteBranch n.CheckState
	dialog                       u.DialogState
}

// releaseRemovedChatViews runs after Runtime has retired the session.
func (d *desktop) releaseRemovedChatViews(worktree string) {
	for tabID, state := range d.simulators {
		if state.worktreeID == worktree {
			d.releaseSimulatorView(tabID, state)
		}
	}
	d.recordViewPublication(worktree, nil)
	for target := range d.retiredTerminalTabs {
		if target.worktree == worktree {
			delete(d.retiredTerminalTabs, target)
		}
	}
	d.releaseViewTabs(worktree, "")
	// The Worktree's Chats outlive it as read-only transcripts; reload them
	// with their new origin instead of dropping them from the list.
	d.forgetSidebarWorktreeAgents(worktree)
	d.invalidateSidebarHistory(worktree)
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
			file.closePreviews()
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
			d.releaseChatView(id)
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
	for key := range d.browser.popupProfiles {
		if key.worktree == worktree {
			d.releasePrivateProfile(key)
		}
	}
	for id, view := range d.sourceControl.diffs {
		if view.tab.WorktreeID == worktree {
			d.removeSourceDiff(id)
		}
	}
	delete(d.sourceControl.worktrees, worktree)
}

func (d *desktop) inspectSidebarWorktreeRemoval(s *sidebarWorktreeRemoval) {
	s.busy, s.inspection = true, nil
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
			s.busy = false
			if err != nil {
				d.toastError(d.tr.ErrorTitlesInspectWorktree(), err, "userErrors.project")
			} else {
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
	description = strings.NewReplacer("<worktreeName/>", worktreeName(s.worktree), "<worktreeName>", worktreeName(s.worktree), "</worktreeName>", "").Replace(description)
	title, label := tr.NavigationRemoveWorktree(), tr.NavigationRemoveWorktree()
	if s.remoteHost != "" {
		title, label = tr.NavigationDetachWorktreeTitle(worktreeName(s.worktree)), tr.NavigationDetachWorktree()
		description = tr.NavigationDetachWorktreeDescription()
	}
	options := u.AlertDialogOptions{Title: title, Description: description, AnimateHeight: true, AllowDismiss: func(u.DialogDismissReason) bool { return !s.busy || s.inspection == nil }}
	var blockers []string
	// Failures show as a toast rather than inline: the dialog keeps its
	// size, so a failed submit doesn't resize it under the pointer.
	options.Footer = func() {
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
	}
	t.AlertDialogContent(ctx, &s.dialog, &s.open, options, func(n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() {
			t.AlertDialogTitle(ctx, options.Title)
			t.AlertDialogDescription(ctx, description)
			if s.worktree.Path != "" {
				path := s.worktree.Path
				if s.remoteHost == "" {
					path = homeRelativePath(worktreeFolder(s.worktree))
				}
				n.Text(ctx, path).Font(t.CodeFont).FontSize(t.UIFontSize).MaxWidthPercent(100).
					Wrap().Selectable().Background(t.Tokens.Color("muted")).
					Radius(t.UIFontSize*.375).Padding(t.UIFontSize*.125, t.UIFontSize*.375)
			}
		})
		if s.inspection != nil {
			if s.remoteHost == "" {
				n.Row(ctx).Gap(8).AlignItems(n.Center).Children(func() {
					t.Checkbox(ctx, &s.deleteWorktree, u.CheckboxOptions{Label: tr.NavigationDeleteWorktreeDirectory(), Disabled: s.busy}).
						LabelledBy(n.Text(ctx, tr.NavigationDeleteWorktreeDirectory()).Unselectable().Cursor(t.ActionCursor(s.busy)))
				})
				if s.deleteWorktree == n.CheckOn && s.inspection.Branch != nil {
					n.Row(ctx).Gap(8).AlignItems(n.Center).Children(func() {
						t.Checkbox(ctx, &s.deleteBranch, u.CheckboxOptions{Label: tr.NavigationDeleteLocalBranch(), Disabled: s.busy}).
							LabelledBy(n.Text(ctx, tr.NavigationDeleteLocalBranch()).Unselectable().Cursor(t.ActionCursor(s.busy)))
					})
				} else {
					s.deleteBranch = n.CheckOff
				}
				if s.deleteBranch == n.CheckOn && s.inspection.MergeStatus == "unmerged" {
					t.FieldError(ctx, tr.NavigationUnmergedBranchWarning())
				}
			}
			// Dirty files and a lock only stop deleting the directory, so leaving
			// it in place lets the Worktree go.
			locked := false
			for _, blocker := range s.inspection.Blockers {
				if s.remoteHost == "" && (blocker == "dirty-files" || blocker == "locked") && s.deleteWorktree != n.CheckOn {
					continue
				}
				if blocker == "locked" && s.remoteHost == "" {
					locked = true
				} else {
					blockers = append(blockers, blocker)
				}
			}
			if locked {
				t.FieldError(ctx, tr.NavigationWorktreeLocked())
			}
			if len(blockers) > 0 {
				if s.remoteHost != "" {
					t.FieldError(ctx, tr.NavigationDetachWorktreeBlocked())
				} else {
					var dirty []string
					// Only a Project with several folders has to tell which one it is.
					if project, _ := d.worktreeByID(s.worktree.ID); project != nil && len(localFolders(*project)) > 1 {
						for _, checkout := range s.inspection.DirtyCheckouts {
							dirty = append(dirty, d.checkoutName(checkout))
						}
					}
					d.removalBlockers(ctx, blockers, dirty)
				}
			}
			if locked {
				blockers = append(blockers, "locked")
			}
		} else if s.busy {
			n.Row(ctx).FillWidth().MinHeight(24).Center().Children(func() {
				t.Spinner(ctx, tr.NavigationInspectingRemoval())
			})
		}
	})
}

func (d *desktop) commitSidebarWorktreeRemoval(s *sidebarWorktreeRemoval) {
	if s.busy || d.worktreeWritePending(s.worktree.ID) || d.worktreeBusy(s.worktree.ID) {
		return
	}
	s.busy = true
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
			s.busy = false
			if err != nil && result.Projects == nil {
				d.toastError(d.tr.ErrorTitlesRemoveWorktree(), err, "userErrors.project")
			}
			if result.Projects != nil {
				if next != nil && d.data.Session != nil && d.data.Session.WorktreeID == s.worktree.ID {
					next.Session = d.withoutRetiredTerminals(d.chatViewAfterRead(next.Session, readVersion))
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
				d.releaseRemovedChatViews(s.worktree.ID)
				if result.PreservedBranch != nil {
					d.toasts.Show(u.ToastWarning, d.tr.NavigationBranchPreservedWarning(result.PreservedBranch.BranchName), u.ToastOptions{})
				}
				if s.remoteHost != "" {
					d.toasts.Show(u.ToastSuccess, d.tr.NavigationWorktreeDetached(worktreeName(s.worktree)), u.ToastOptions{})
				}
				if err != nil {
					d.toastError(d.tr.ErrorTitlesRemoveWorktree(), err, "userErrors.project")
				}
				s.open = false
				d.updateSSHAuthenticationScope()
			}
			d.window.Invalidate()
		})
	})
}

// removalBlockers lists what stops a Worktree or Project from being removed,
// one readable line per Runtime blocker code. dirty names the repositories with uncommitted
// changes where that is not clear from the place.
func (d *desktop) removalBlockers(ctx *n.Context, blockers, dirty []string) {
	t, tr := d.theme, d.tr
	n.Column(ctx).FillWidth().Gap(2).Role(n.RoleAlert).Children(func() {
		t.FieldError(ctx, tr.NavigationRemovalBlockedTitle()).Role(n.RoleNone)
		for _, blocker := range blockers {
			text := blocker
			switch blocker {
			case "main-worktree":
				text = tr.NavigationBlockerMainWorktree()
			case "dirty-files":
				text = tr.NavigationBlockerDirtyFiles()
				if len(dirty) > 0 {
					text = tr.NavigationBlockerDirtyRepositories(strings.Join(dirty, ", "))
				}
			case "dirty-draft":
				text = tr.NavigationBlockerDirtyDraft()
			case "running-terminal":
				text = tr.NavigationBlockerRunningTerminal()
			case "running-agent":
				text = tr.NavigationBlockerRunningAgent()
			case "locked":
				text = tr.NavigationWorktreeLocked()
			}
			t.FieldError(ctx, "· "+text).Role(n.RoleNone)
		}
	})
}
