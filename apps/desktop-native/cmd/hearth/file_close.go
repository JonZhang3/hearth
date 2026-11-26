package main

import (
	"context"
	"fmt"
	"slices"

	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type fileCloseState struct {
	waiting, saveChoice                             bool
	open, pending, application, approved, finishing bool
	tabID                                           string
	files                                           []*c.FileTab
	unlockPath                                      func()
	dialog                                          u.DialogState
}

func (d *desktop) fileCloseQueued(file *c.FileTab) bool {
	return d.queuedFileCloses[worktreeTabTarget{file.WorktreeID, file.ID}]
}

func (d *desktop) confirmDirtyFileClose(file *c.FileTab) {
	if d.fileClose.open || d.fileClose.pending || d.fileClose.finishing {
		return
	}
	d.fileClose = fileCloseState{open: true, tabID: file.ID, files: []*c.FileTab{file}, dialog: d.fileClose.dialog}
}

func (d *desktop) closeFileTab(file *c.FileTab) {
	if d.resourceRestartActive() || d.fileCloseQueued(file) || file.ExternalPath == nil && d.explorerMutationLocked(file.WorktreeID, file.RelativePath) {
		return
	}
	d.captureFileEditorDraft(file, d.explorer.files[file.ID])
	if d.fileHasDraft(file) {
		// Another Chat that shows the file keeps its unsaved edits; only a
		// file no other Chat shows asks to save or discard them.
		d.removeSharedTab(file.WorktreeID, file.ID, func() { d.confirmDirtyFileClose(file) })
		return
	}
	d.lockFileClose(file)
	d.enqueueFileClose(file, false, false, nil)
}

// removeSharedTab takes a file out of the presented Chat's view when another
// Chat's view still shows it, leaving that view its editor and draft.
// exclusive runs instead when no other view shows it.
func (d *desktop) removeSharedTab(worktree, id string, exclusive func()) {
	shared := false
	d.worktreeWrites = append(d.worktreeWrites, worktreeWrite{worktreeID: worktree,
		transform: func(current *c.WorktreeSession) (*c.WorktreeSession, error) {
			if !slices.Contains(current.SharedTabIDs, id) {
				return current, nil
			}
			shared = true
			return core.RemoveWorktreeTabFromSession(current, id)
		},
		settled: func(err error) {
			if err != nil {
				d.reportWorktreeError(err, "worktree.errors.generic")
			} else if !shared {
				exclusive()
			}
		},
	})
	d.flushWorktreeWrites()
}

func (d *desktop) lockFileClose(file *c.FileTab) {
	target := worktreeTabTarget{file.WorktreeID, file.ID}
	if d.queuedFileCloses == nil {
		d.queuedFileCloses = make(map[worktreeTabTarget]bool)
	}
	d.queuedFileCloses[target] = true
	if view := d.explorer.files[file.ID]; view != nil && view.code != nil {
		view.code.ReadOnly = true
	}
}

func (d *desktop) enqueueFileClose(file *c.FileTab, confirmed, save bool, unlockPath func()) {
	target := worktreeTabTarget{file.WorktreeID, file.ID}
	var dirty *c.FileTab
	var saved *c.FileReadResult
	var conflict *c.FileDiskBaseline
	var saveConflict bool
	d.worktreeWrites = append(d.worktreeWrites, worktreeWrite{worktreeID: target.worktree,
		transform: func(current *c.WorktreeSession) (*c.WorktreeSession, error) {
			// A file another Chat still shows leaves only this view; its
			// draft stays with that Chat.
			if slices.Contains(current.SharedTabIDs, target.tab) {
				return core.RemoveWorktreeTabFromSession(current, target.tab)
			}
			for _, item := range current.Tabs {
				if stored, ok := item.(*c.FileTab); ok && stored.ID == target.tab {
					var draft *c.FileTab
					if !confirmed || save {
						mygo.RunOnMain(func() { draft = d.fileDraftAtClose(stored) })
					}
					if draft != nil {
						if !confirmed {
							dirty = draft
							return current, nil
						}
						var err error
						saved, conflict, saveConflict, err = d.saveFileForClose(draft)
						if err != nil {
							return nil, err
						}
					}
					return core.RemoveWorktreeTabFromSession(current, target.tab)
				}
			}
			return current, nil
		},
		settled: func(err error) {
			if unlockPath != nil {
				unlockPath()
			}
			d.unlockFileClose(file)
			if dirty != nil {
				d.confirmDirtyFileClose(dirty)
				d.flushWorktreeFileDrafts(target.worktree)
			} else if err != nil {
				if view := d.explorer.files[file.ID]; view != nil {
					if saved != nil {
						view.result, view.diskMissing, view.unbasedDraft = saved, false, false
						if view.code != nil {
							view.code.Buffer.MarkSaved()
						}
						d.persistFileDraft(d.latestFileTab(file), view, true)
					} else if saveConflict {
						d.setFileConflict(view, conflict)
					}
				}
				if saveConflict {
					d.toasts.Show(u.ToastError, d.tr.EditorSaveConflict(), u.ToastOptions{})
				} else {
					d.reportWorktreeError(err, "userErrors.files")
				}
				d.flushWorktreeFileDrafts(target.worktree)
			}
		},
	})
	d.flushWorktreeWrites()
}

func (d *desktop) unlockFileClose(file *c.FileTab) {
	delete(d.queuedFileCloses, worktreeTabTarget{file.WorktreeID, file.ID})
	if view := d.explorer.files[file.ID]; view != nil && view.code != nil {
		view.code.ReadOnly = file.ExternalPath != nil || d.fileClose.application && d.fileClose.pending
	}
}

func (d *desktop) saveFileForClose(file *c.FileTab) (*c.FileReadResult, *c.FileDiskBaseline, bool, error) {
	if file.DiskBaseline == nil {
		return nil, nil, true, fmt.Errorf("Missing file baseline; recovery data retained")
	}
	var response struct {
		Status   string              `json:"status"`
		Result   *c.FileReadResult   `json:"result"`
		Baseline *c.FileDiskBaseline `json:"baseline"`
	}
	err := d.client.Request(context.Background(), "files.writeTextConditional", c.FileRequest{WorktreeID: file.WorktreeID, RelativePath: file.RelativePath, Content: *file.DirtyDraftContent, Baseline: file.DiskBaseline}, &response)
	if err != nil {
		return nil, nil, false, err
	}
	if response.Status != "saved" || response.Result == nil {
		return nil, response.Baseline, true, fmt.Errorf("File changed on disk; recovery data retained")
	}
	response.Result.Kind, response.Result.Content = "text", *file.DirtyDraftContent
	return response.Result, nil, false, nil
}

// fileDraftAtClose reads both the committed draft and the live editor on the
// main thread. The per-tab close lock stays held until the write has settled.
func (d *desktop) fileDraftAtClose(stored *c.FileTab) *c.FileTab {
	view := d.explorer.files[stored.ID]
	copy := *stored
	d.captureFileEditorDraft(&copy, view)
	if view != nil && view.draft.Revision > 0 {
		copy.DirtyDraftContent, copy.DiskBaseline = view.draft.DirtyDraftContent, view.draft.DiskBaseline
	}
	if copy.DirtyDraftContent != nil {
		return &copy
	}
	return nil
}

// inspectFilesBeforeClose includes inactive Worktree drafts. Runtime remains
// alive until the user's save/discard choice and session persistence complete.
func (d *desktop) inspectFilesBeforeClose() bool {
	s := &d.fileClose
	if s.approved {
		return false
	}
	if s.open || s.pending || s.finishing {
		return true
	}
	if d.data == nil {
		return false
	}
	ids := []string{}
	for _, project := range d.data.Projects {
		for _, worktree := range project.Worktrees {
			ids = append(ids, worktree.ID)
		}
	}
	request := d.quitRequest
	s.pending, s.application = true, true
	go func() {
		refs := []*c.FileTab{}
		var failure error
		for _, id := range ids {
			session, err := d.client.GetWorktreeTabs(context.Background(), id)
			if err != nil {
				failure = err
				break
			}
			for _, tab := range session.Tabs {
				if file, ok := tab.(*c.FileTab); ok && file.DirtyDraftContent != nil {
					refs = append(refs, file)
				}
			}
		}
		mygo.RunOnMain(func() {
			s.pending = false
			if d.quitRequest != request {
				d.resumeApplicationClose()
				return
			}
			if failure != nil {
				d.cancelApplicationClose(failure)
				d.failure = d.tr.UserError(failure, "userErrors.files")
			} else if len(refs) == 0 {
				s.approved = true
				d.resumeApplicationClose()
			} else {
				s.files, s.open = refs, true
				d.window.Show()
				d.window.Focus()
			}
			d.window.Invalidate()
		})
	}()
	return true
}
func (d *desktop) advanceFileClose() {
	s := &d.fileClose
	if s.waiting {
		ready := true
		for _, file := range s.files {
			if view := d.explorer.files[file.ID]; view != nil && (view.saving || view.notebook.dirty) {
				ready = false
				break
			}
		}
		if ready {
			s.waiting = false
			s.pending = false
			d.confirmFileClose(s.saveChoice)
		}
	}
	if s.finishing && !d.worktreeWriting && len(d.worktreeWrites) == 0 && !d.pendingFileDrafts() {
		s.finishing = false
		if s.application && d.quitRequest != nil {
			s.approved = true
			d.resumeApplicationClose()
		}
	}
}

func (d *desktop) fileCloseDialog(ctx *n.Context) {
	s := &d.fileClose
	t, tr := d.theme, d.tr
	description := tr.WorktreeUnsavedTabDescription()
	if s.application {
		description = tr.WorktreeUnsavedApplicationDescription()
	}
	t.DialogContent(ctx, &s.dialog, &s.open, u.DialogOptions{Title: tr.WorktreeUnsavedTitle(), Description: description, CloseLabel: tr.CommonClose(), AllowDismiss: func(u.DialogDismissReason) bool {
		if s.pending {
			return false
		}
		if s.application {
			d.cancelApplicationClose(nil)
		} else {
			d.resumeApplicationClose()
		}
		return true
	}}, func(n.Element) {
		t.DialogHeader(ctx).Children(func() { t.DialogTitle(ctx, tr.WorktreeUnsavedTitle()); t.DialogDescription(ctx, description) })
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: s.pending}).Clicked() {
				s.open = false
				if s.application {
					d.cancelApplicationClose(nil)
				} else {
					d.resumeApplicationClose()
				}
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.WorktreeDiscard(), Variant: u.ButtonDestructive, Disabled: s.pending}).Clicked() {
				d.confirmFileClose(false)
			}
			saveBlocked := s.pending
			if !s.application && s.unlockPath == nil && len(s.files) != 0 {
				file := d.latestFileTab(s.files[0])
				saveBlocked = saveBlocked || file.ExternalPath == nil && d.explorerMutationLocked(file.WorktreeID, file.RelativePath)
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.WorktreeSave(), Disabled: saveBlocked}).Clicked() {
				d.confirmFileClose(true)
			}
		})
	})
}
func (d *desktop) confirmFileClose(save bool) {
	state := &d.fileClose
	if d.resourceRestartActive() || state.pending || len(state.files) == 0 {
		return
	}
	application := state.application
	target := d.latestFileTab(state.files[0])
	if !application {
		if save && target.ExternalPath == nil && state.unlockPath == nil {
			state.unlockPath = d.reserveExplorerMutation(target.WorktreeID, target.RelativePath)
			if state.unlockPath == nil {
				return
			}
		}
		d.lockFileClose(target)
	}
	for _, file := range state.files {
		view := d.explorer.files[file.ID]
		if view == nil {
			continue
		}
		if d.awaitNotebookDraft(view, nil) || view.saving {
			state.waiting, state.pending, state.saveChoice = true, true, save
			return
		}
		if save && view.conflict != nil {
			if !application {
				if state.unlockPath != nil {
					state.unlockPath()
					state.unlockPath = nil
				}
				d.unlockFileClose(target)
			}
			state.open = false
			if application {
				d.cancelApplicationClose(fmt.Errorf("file changed on disk"))
			}
			d.toasts.Show(u.ToastError, d.tr.EditorSaveConflict(), u.ToastOptions{})
			return
		}
	}
	if !application {
		// Removing the tab prunes its recovery draft in Runtime. Keep the
		// editor and draft intact until that removal is accepted.
		state.open = false
		unlockPath := state.unlockPath
		state.unlockPath = nil
		d.enqueueFileClose(target, true, save, unlockPath)
		return
	}
	refs := []*c.FileTab{}
	for _, file := range state.files {
		copy := *file
		if view := d.explorer.files[file.ID]; view != nil && view.draft.Revision > 0 {
			copy.DirtyDraftContent, copy.DiskBaseline = view.draft.DirtyDraftContent, view.draft.DiskBaseline
		}
		if copy.DirtyDraftContent != nil {
			refs = append(refs, &copy)
		}
	}
	if len(refs) == 0 {
		state.open, state.finishing = false, true
		defer d.advanceFileClose()
		for _, file := range state.files {
			d.flushWorktreeFileDrafts(file.WorktreeID)
		}
		return
	}
	state.pending = true
	clearInputs := map[string]c.FileDraftUpdateInput{}
	original := map[string]string{}
	for _, file := range refs {
		original[file.ID] = *file.DirtyDraftContent
		view := d.fileView(file)
		view.draftRevision++
		clearInputs[file.ID] = c.FileDraftUpdateInput{WorktreeID: file.WorktreeID, TabID: file.ID, OwnerID: view.draftOwner, Revision: int64(view.draftRevision)}
		if timer := d.explorer.draftTimers[file.WorktreeID]; timer != nil {
			timer.Stop()
			delete(d.explorer.draftTimers, file.WorktreeID)
		}
	}
	go func() {
		saved := map[string]*c.FileReadResult{}
		cleared := map[string]uint64{}
		var failure error
		var conflictFile *c.FileTab
		var conflictBaseline *c.FileDiskBaseline
		for _, file := range refs {
			if save {
				result, baseline, conflict, err := d.saveFileForClose(file)
				if err != nil {
					if conflict {
						conflictFile, conflictBaseline = file, baseline
					}
					failure = err
					break
				}
				saved[file.ID] = result
			}
			ack, err := d.client.UpdateFileDraft(context.Background(), clearInputs[file.ID])
			if err != nil {
				failure = err
				break
			}
			cleared[file.ID] = uint64(ack.Revision)
		}
		mygo.RunOnMain(func() {
			state.pending = false
			for _, file := range refs {
				view := d.explorer.files[file.ID]
				if view == nil {
					continue
				}
				if result := saved[file.ID]; result != nil {
					view.result = result
					view.diskMissing, view.unbasedDraft = false, false
					file.DiskBaseline = &c.FileDiskBaseline{Kind: "existing", Mtime: &result.Mtime, Size: &result.Size, ETag: result.ETag}
					if view.code != nil {
						view.code.Buffer.MarkSaved()
					}
				}
				if cleared[file.ID] > 0 && (failure == nil || save) {
					view.draft = clearInputs[file.ID]
					view.savedDraftRevision = cleared[file.ID]
					view.draftFailure = ""
					file.DirtyDraftContent, file.DiskBaseline = nil, nil
					if !save && view.result != nil {
						view.content = view.result.Content
						if view.code != nil {
							view.code.Buffer.Set(view.content)
							view.codeVersion = view.code.Buffer.Version()
							view.code.Buffer.MarkSaved()
						}
					}
				} else {
					// A rejected close remains recoverable, including an
					// ambiguous durability failure after the host accepted clear.
					value := original[file.ID]
					file.DirtyDraftContent = &value
					d.persistFileDraft(file, view, true)
				}
				if d.data.Session != nil && d.data.Session.WorktreeID == file.WorktreeID {
					for _, tab := range d.data.Session.Tabs {
						if current, ok := tab.(*c.FileTab); ok && current.ID == file.ID {
							current.DirtyDraftContent, current.DiskBaseline = file.DirtyDraftContent, file.DiskBaseline
						}
					}
				}
			}
			if failure != nil {
				d.cancelApplicationClose(failure)
				d.failure = d.tr.UserError(failure, "userErrors.files")
				if conflictFile != nil {
					d.failure = d.tr.EditorSaveConflict()
					if view := d.explorer.files[conflictFile.ID]; view != nil {
						d.setFileConflict(view, conflictBaseline)
					}
				}
				d.toasts.Show(u.ToastError, d.failure, u.ToastOptions{})
				state.open = false
				state.approved = false
				for _, file := range refs {
					d.flushWorktreeFileDrafts(file.WorktreeID)
				}
				d.window.Invalidate()
				return
			}
			state.open, state.finishing = false, true
			defer d.advanceFileClose()
			drafts := make(map[string]map[string]bool)
			for _, file := range refs {
				if drafts[file.WorktreeID] == nil {
					drafts[file.WorktreeID] = make(map[string]bool)
				}
				drafts[file.WorktreeID][file.ID] = true
			}
			for worktree, ids := range drafts {
				d.reconcileWorktreeSession(worktree, func(current *c.WorktreeSession) *c.WorktreeSession {
					next := *current
					next.Tabs = slices.Clone(current.Tabs)
					for i, tab := range next.Tabs {
						if file, ok := tab.(*c.FileTab); ok && ids[file.ID] {
							copy := *file
							copy.DirtyDraftContent, copy.DiskBaseline = nil, nil
							next.Tabs[i] = &copy
						}
					}
					return &next
				}, nil)
			}
			d.window.Invalidate()
		})
	}()
}
