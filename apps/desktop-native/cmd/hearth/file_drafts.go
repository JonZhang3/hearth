package main

import (
	"context"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
)

// persistFileDraft mirrors the source Working Copy action. The background
// transport can edit only recovery fields; it never freezes workbench input.
func (d *desktop) persistFileDraft(tab *c.FileTab, v *fileView, immediate ...bool) {
	d.fileClose.approved = false
	v.tab = tab
	content := v.content
	if v.result != nil && (v.result.Kind == "text" || tab.DirtyDraftContent == nil) && content == v.result.Content {
		tab.DirtyDraftContent, tab.DiskBaseline = nil, nil
	} else {
		tab.DirtyDraftContent = &content
	}
	if tab.DirtyDraftContent != nil && tab.DiskBaseline == nil && v.result != nil && !v.unbasedDraft {
		if v.diskMissing {
			tab.DiskBaseline = &c.FileDiskBaseline{Kind: "missing"}
		} else {
			baseline := fileBaseline(v.result)
			tab.DiskBaseline = &baseline
		}
	}
	v.draftRevision++
	v.draft = c.FileDraftUpdateInput{WorktreeID: tab.WorktreeID, TabID: tab.ID, OwnerID: v.draftOwner, Revision: int64(v.draftRevision), DirtyDraftContent: tab.DirtyDraftContent, DiskBaseline: tab.DiskBaseline}
	v.draftFailure = ""
	if len(immediate) > 0 && immediate[0] {
		d.flushWorktreeFileDrafts(tab.WorktreeID)
		return
	}
	if d.explorer.draftTimers == nil {
		d.explorer.draftTimers = map[string]*time.Timer{}
	}
	worktree := tab.WorktreeID
	d.stopFileDraftTimer(worktree)
	var timer *time.Timer
	timer = time.AfterFunc(400*time.Millisecond, func() {
		mygo.RunOnMain(func() {
			if d.explorer.draftTimers[worktree] == timer {
				d.flushWorktreeFileDrafts(worktree)
			}
		})
	})
	d.explorer.draftTimers[worktree] = timer
}
func (d *desktop) stopFileDraftTimer(worktree string) {
	if timer := d.explorer.draftTimers[worktree]; timer != nil {
		timer.Stop()
		delete(d.explorer.draftTimers, worktree)
	}
}
func (d *desktop) flushWorktreeFileDrafts(worktree string) {
	d.stopFileDraftTimer(worktree)
	for _, v := range d.explorer.files {
		if v.draft.WorktreeID == worktree {
			d.writeFileDraft(v)
		}
	}
}
func (d *desktop) writeFileDraft(v *fileView) {
	if d.fileClose.pending && d.fileClose.application || d.queuedFileCloses[worktreeTabTarget{v.draft.WorktreeID, v.draft.TabID}] || v.persisting || v.draft.Revision == 0 || v.savedDraftRevision >= v.draftRevision {
		return
	}
	input := v.draft
	v.persisting = true
	v.draftFailure = ""
	d.runCloseWork(func() {
		ack, err := d.client.UpdateFileDraft(context.Background(), input)
		mygo.RunOnMain(func() {
			v.persisting = false
			if d.explorer.files[input.TabID] != v {
				return
			}
			if err != nil {
				v.draftFailure = d.tr.UserError(err, "userErrors.files")
				d.toasts.Show(u.ToastError, v.draftFailure, u.ToastOptions{})
				if d.quitRequest != nil || d.explorer.closing {
					d.explorer.closing = false
					d.cancelApplicationClose(err)
				}
			} else {
				v.savedDraftRevision = max(v.savedDraftRevision, uint64(ack.Revision))
			}
			if err == nil && v.savedDraftRevision < v.draftRevision && d.explorer.draftTimers[input.WorktreeID] == nil {
				d.writeFileDraft(v)
			}
			if d.explorer.closing && !d.pendingFileDrafts() {
				d.explorer.closing = false
				d.resumeApplicationClose()
			}
			d.window.Invalidate()
		})
	})
}
func (d *desktop) pendingFileDrafts() bool {
	for _, v := range d.explorer.files {
		if v.notebook.dirty || v.persisting || v.draftRevision > v.savedDraftRevision {
			return true
		}
	}
	return false
}
func (d *desktop) flushFilesBeforeClose() bool {
	for _, v := range d.explorer.files {
		d.awaitNotebookDraft(v, nil)
	}
	if !d.pendingFileDrafts() {
		return false
	}
	d.explorer.closing = true
	worktrees := map[string]bool{}
	for _, v := range d.explorer.files {
		if v.draftRevision > v.savedDraftRevision {
			worktrees[v.draft.WorktreeID] = true
		}
	}
	for id := range worktrees {
		d.flushWorktreeFileDrafts(id)
	}
	return true
}

// releaseClosedFileViews runs only after metadata commit, retaining editor and
// undo owners throughout a close animation or failed close request.
// releaseClosedFileViews frees the editors of files the view closed, except
// those another Chat's view still shows: they keep their editor and draft.
func (d *desktop) releaseClosedFileViews(previous, next *c.WorktreeSession, shared []string) {
	if previous == nil || next == nil || previous.WorktreeID != next.WorktreeID {
		return
	}
	present := map[string]bool{}
	for _, tab := range next.Tabs {
		present[tab.TabIdentity().ID] = true
	}
	for _, id := range shared {
		present[id] = true
	}
	for _, tab := range previous.Tabs {
		if file, ok := tab.(*c.FileTab); ok && !present[file.ID] {
			if file.ExternalPath != nil {
				d.releaseTerminalFileAccess(file)
			}
			if v := d.explorer.files[file.ID]; v != nil {
				v.closeFilePDF()
				v.picture.closeView()
				if v.markdown.cancel != nil {
					v.markdown.cancel()
				}
				if v.autoSaveTimer != nil {
					v.autoSaveTimer.Stop()
					v.autoSaveTimer = nil
				}
			}
			delete(d.explorer.files, file.ID)
		}
	}
}
