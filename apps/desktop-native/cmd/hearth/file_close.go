package main

import (
	"context"
	"fmt"

	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type fileCloseState struct {
	waiting, saveChoice                             bool
	open, pending, application, approved, finishing bool
	tabID                                           string
	files                                           []*c.FileTab
	dialog                                          u.DialogState
}

// inspectFilesBeforeClose includes inactive Workspace drafts. Runtime remains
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
		for _, workspace := range project.Workspaces {
			ids = append(ids, workspace.ID)
		}
	}
	s.pending, s.application = true, true
	d.busy = true
	go func() {
		refs := []*c.FileTab{}
		var failure error
		for _, id := range ids {
			session, err := d.client.GetWorkspaceSession(context.Background(), id)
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
			s.pending, d.busy = false, false
			if failure != nil {
				d.failure = d.tr.UserError(failure, "userErrors.files")
			} else if len(refs) == 0 {
				s.approved = true
				d.window.Close()
			} else {
				s.files, s.open = refs, true
			}
			d.window.Invalidate()
		})
	}()
	return true
}
func (d *desktop) fileCloseDialog(ctx *n.Context) {
	s := &d.fileClose
	if s.waiting {
		ready := true
		for _, file := range s.files {
			if view := d.explorer.files[file.ID]; view != nil && view.saving {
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
	if s.finishing && !d.workspaceWriting && len(d.workspaceWrites) == 0 && !d.busy && !d.pendingFileDrafts() {
		s.finishing = false
		if s.application {
			s.approved = true
			d.window.Close()
		}
	}
	t, tr := d.theme, d.tr
	description := tr.WorkspaceUnsavedTabDescription()
	if s.application {
		description = tr.WorkspaceUnsavedApplicationDescription()
	}
	t.DialogContent(ctx, &s.dialog, &s.open, u.DialogOptions{Title: tr.WorkspaceUnsavedTitle(), Description: description, CloseLabel: tr.CommonClose(), AllowDismiss: func(u.DialogDismissReason) bool { return !s.pending }}, func(n.Element) {
		t.DialogHeader(ctx).Children(func() { t.DialogTitle(ctx, tr.WorkspaceUnsavedTitle()); t.DialogDescription(ctx, description) })
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: s.pending}).Clicked() {
				s.open = false
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.WorkspaceDiscard(), Variant: u.ButtonDestructive, Disabled: s.pending}).Clicked() {
				d.confirmFileClose(false)
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.WorkspaceSave(), Disabled: s.pending}).Clicked() {
				d.confirmFileClose(true)
			}
		})
	})
}
func (d *desktop) confirmFileClose(save bool) {
	state := &d.fileClose
	if state.pending {
		return
	}
	for _, file := range state.files {
		view := d.explorer.files[file.ID]
		if view == nil {
			continue
		}
		if view.saving {
			state.waiting, state.pending, state.saveChoice = true, true, save
			return
		}
		if save && view.conflict != nil {
			state.open = false
			d.toasts.Show(u.ToastError, d.tr.EditorSaveConflict(), u.ToastOptions{})
			return
		}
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
		state.open = false
		for _, file := range state.files {
			d.flushWorkspaceFileDrafts(file.WorkspaceID)
		}
		if state.application {
			state.finishing = true
		} else {
			d.removeWorkspaceTab(state.files[0].WorkspaceID, state.tabID)
		}
		return
	}
	state.pending, d.busy = true, true
	clearInputs := map[string]c.FileDraftUpdateInput{}
	original := map[string]string{}
	for _, file := range refs {
		original[file.ID] = *file.DirtyDraftContent
		view := d.fileView(file)
		view.draftRevision++
		clearInputs[file.ID] = c.FileDraftUpdateInput{WorkspaceID: file.WorkspaceID, TabID: file.ID, OwnerID: view.draftOwner, Revision: int64(view.draftRevision)}
		if timer := d.explorer.draftTimers[file.WorkspaceID]; timer != nil {
			timer.Stop()
			delete(d.explorer.draftTimers, file.WorkspaceID)
		}
	}
	go func() {
		sessions := map[string]*c.WorkspaceSession{}
		saved := map[string]*c.FileReadResult{}
		cleared := map[string]uint64{}
		var failure error
		var conflictFile *c.FileTab
		var conflictBaseline *c.FileDiskBaseline
		for _, file := range refs {
			if save {
				if file.DiskBaseline == nil {
					conflictFile = file
					failure = fmt.Errorf("Missing file baseline; recovery data retained")
					break
				}
				var response struct {
					Status   string              `json:"status"`
					Result   *c.FileReadResult   `json:"result"`
					Baseline *c.FileDiskBaseline `json:"baseline"`
				}
				err := d.client.Request(context.Background(), "files.writeTextConditional", c.FileRequest{WorkspaceID: file.WorkspaceID, RelativePath: file.RelativePath, Content: original[file.ID], Baseline: file.DiskBaseline}, &response)
				if err == nil && (response.Status != "saved" || response.Result == nil) {
					conflictFile, conflictBaseline = file, response.Baseline
					err = fmt.Errorf("File changed on disk; recovery data retained")
				}
				if err != nil {
					failure = err
					break
				}
				result := *response.Result
				result.Kind = "text"
				result.Content = original[file.ID]
				saved[file.ID] = &result
			}
			ack, err := d.client.UpdateFileDraft(context.Background(), clearInputs[file.ID])
			if err != nil {
				failure = err
				break
			}
			cleared[file.ID] = uint64(ack.Revision)
			if sessions[file.WorkspaceID] == nil {
				session, err := d.client.GetWorkspaceSession(context.Background(), file.WorkspaceID)
				if err != nil {
					failure = err
					break
				}
				sessions[file.WorkspaceID] = session
			}
		}
		mygo.RunOnMain(func() {
			state.pending, d.busy = false, false
			for _, file := range refs {
				view := d.explorer.files[file.ID]
				if view == nil {
					continue
				}
				if result := saved[file.ID]; result != nil {
					view.result = result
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
				if d.data.Session != nil && d.data.Session.WorkspaceID == file.WorkspaceID {
					for _, tab := range d.data.Session.Tabs {
						if current, ok := tab.(*c.FileTab); ok && current.ID == file.ID {
							current.DirtyDraftContent, current.DiskBaseline = file.DirtyDraftContent, file.DiskBaseline
						}
					}
				}
			}
			if failure != nil {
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
					d.flushWorkspaceFileDrafts(file.WorkspaceID)
				}
				d.window.Invalidate()
				return
			}
			for _, file := range refs {
				session := sessions[file.WorkspaceID]
				for _, tab := range session.Tabs {
					if current, ok := tab.(*c.FileTab); ok && current.ID == file.ID {
						current.DirtyDraftContent, current.DiskBaseline = nil, nil
					}
				}
				if d.data.Session != nil && d.data.Session.WorkspaceID == file.WorkspaceID {
					sessions[file.WorkspaceID] = d.data.Session
				}
			}
			state.open, state.finishing = false, true
			if state.application {
				for _, session := range sessions {
					d.saveChatWorkspace(session)
				}
			} else {
				d.removeWorkspaceTab(state.files[0].WorkspaceID, state.tabID)
			}
			d.window.Invalidate()
		})
	}()
}
