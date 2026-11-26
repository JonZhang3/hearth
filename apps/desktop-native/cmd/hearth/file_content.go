package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/editorappearance"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/fileicons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/google/uuid"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"
)

type fileView struct {
	tab                       *c.FileTab
	autoSaveTimer             *time.Timer
	autoSavePending           bool
	restoredDraft             bool
	conflict                  *fileConflict
	diskRead                  uint64
	diskMissing               bool
	diskRefreshPending        bool
	compare                   *editor.DiffState
	compareOpen               bool
	compareDialog             u.DialogState
	saveDone                  chan struct{}
	saveWorktree, savePath    string
	draftOwner                string
	draft                     c.FileDraftUpdateInput
	savedDraftRevision        uint64
	persisting, unbasedDraft  bool
	draftFailure, saveFailure string
	loading, saving           bool
	result                    *c.FileReadResult
	content, failure          string
	code                      *editor.State
	codeVersion               uint64
	languagePath              string
	draftRevision             uint64
	notebook                  fileNotebookState
	table                     fileTableState
	markdown                  fileMarkdownState
	editorWidth               float32
	location                  *editor.Pos
	pdf                       filePDFState
	picture                   filePictureState
}

func formatExplorerCount(n int) string { return fmt.Sprint(n) }
func (d *desktop) openExplorerFile(v *explorerView, p string) {
	d.openExplorerFileAt(v, p, 0, 0)
}

func (d *desktop) openExplorerFileAt(v *explorerView, p string, line, column int) {
	if v == nil || d.worktreeBusy(v.worktree) || d.data.Session == nil || d.data.Session.WorktreeID != v.worktree {
		return
	}
	for _, tab := range d.data.Session.Tabs {
		if file, ok := tab.(*c.FileTab); ok && file.RelativePath == p && file.ExternalPath == nil && !d.fileCloseQueued(file) {
			if line > 0 {
				view := d.fileView(file)
				view.location = &editor.Pos{Line: line - 1, Col: max(0, column-1)}
				if file.ViewMode == "preview" && hasFilePreview(p) {
					d.activateChatTab(file.ID)
					d.setMarkdownMode(file, view, "source")
					return
				}
			}
			d.activateChatTab(file.ID)
			return
		}
	}
	// Every Chat's view names this file's Tab the same way, so they share its
	// editor and unsaved draft.
	tab := &c.FileTab{WorktreeTabBase: c.WorktreeTabBase{ID: core.FileTabID(v.worktree, p), Kind: "file", Title: path.Base(p), CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Status: "ready"}, WorktreeID: v.worktree, RelativePath: p, ViewMode: "preview"}
	if line > 0 {
		tab.ViewMode = "source"
	}
	// Resolve the path again in the queue so two opens share one file tab.
	var opened *c.FileTab
	d.worktreeWrites = append(d.worktreeWrites, worktreeWrite{
		worktreeID: v.worktree,
		transform: func(current *c.WorktreeSession) (*c.WorktreeSession, error) {
			for _, item := range current.Tabs {
				if file, ok := item.(*c.FileTab); ok && file.RelativePath == p && file.ExternalPath == nil {
					opened = file
					return core.ActivateWorktreeTab(current, file.ID)
				}
			}
			opened = tab
			return core.InsertWorktreeTab(current, tab, "")
		},
		settled: func(err error) {
			if err != nil {
				d.explorerError(v, err)
			} else if opened != nil && line > 0 {
				view := d.fileView(opened)
				view.location = &editor.Pos{Line: line - 1, Col: max(0, column-1)}
				if opened.ViewMode == "preview" && isMarkdownFile(opened.RelativePath) {
					d.setMarkdownMode(opened, view, "source")
				}
			}
		},
	})
	d.flushWorktreeWrites()
}
func (d *desktop) fileHasDraft(tab *c.FileTab) bool {
	view := d.explorer.files[tab.ID]
	return tab.DirtyDraftContent != nil || view != nil && view.notebook.dirty
}

func (d *desktop) fileTabIcon(ctx *n.Context, tab *c.FileTab) {
	n.Box(ctx).Size(16, 16).Children(func() {
		fileicons.Draw(ctx, tab.RelativePath, d.theme.Tokens.Dark)
		if d.fileHasDraft(tab) {
			n.Box(ctx).Absolute().Left(-2).Top(-2).Size(6, 6).Radius(u.RadiusFull).Background(d.theme.Tokens.Color("primary")).Border(2, d.theme.Tokens.Color("background")).AccessHidden(true).IgnoreInput(true)
		}
	})
}
func (d *desktop) fileView(tab *c.FileTab) *fileView {
	if d.explorer.files == nil {
		d.explorer.files = map[string]*fileView{}
	}
	v := d.explorer.files[tab.ID]
	if v != nil {
		v.tab = tab
		return v
	}
	v = &fileView{tab: tab, loading: true, draftOwner: uuid.NewString(), unbasedDraft: tab.DirtyDraftContent != nil && tab.DiskBaseline == nil}
	d.explorer.files[tab.ID] = v
	if tab.ExternalPath == nil && tab.DirtyDraftContent != nil {
		v.content = *tab.DirtyDraftContent
	}
	recoverText := tab.DirtyDraftContent != nil
	v.restoredDraft = recoverText
	readRevision := v.draftRevision
	go func() {
		var result *c.FileReadResult
		var err error
		if tab.ExternalPath != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var external c.FileReadResult
			err = d.client.Request(ctx, "nativeTerminal.link.read", terminalFileRequest(tab), &external)
			result = &external
		} else {
			result, err = d.client.ReadEditorFile(context.Background(), tab.WorktreeID, tab.RelativePath, recoverText)
		}
		mygo.RunOnMain(func() {
			if d.explorer.files[tab.ID] != v {
				return
			}
			v.loading = false
			if err != nil {
				if tab.ExternalPath == nil && tab.DirtyDraftContent != nil {
					v.result = &c.FileReadResult{Kind: "text", RelativePath: tab.RelativePath}
				} else {
					var runtimeError *c.RuntimeError
					if tab.ExternalPath != nil && errors.As(err, &runtimeError) && runtimeError.Code == "TERMINAL_LINK_REOPEN" {
						v.failure = d.tr.TerminalExternalFileReopen()
					} else {
						v.failure = d.tr.UserError(err, "userErrors.files")
					}
				}
			} else {
				if v.result == nil || v.draftRevision == readRevision {
					v.result = result
					if v.draftRevision == readRevision {
						v.content = result.Content
						if tab.ExternalPath == nil && tab.DirtyDraftContent != nil {
							v.content = *tab.DirtyDraftContent
						}
					}
				}
			}
			d.advanceFileSaveBatch()
			d.window.Invalidate()
		})
	}()
	return v
}
func (d *desktop) fileContent(ctx *n.Context, tab *c.FileTab) {
	v := d.fileView(tab)
	t := d.theme
	n.Column(ctx).Fill().MinWidth(0).Children(func() {
		if v.loading {
			t.Skeleton(ctx).FillWidth().Height(24)
			return
		}
		if v.failure != "" {
			n.Column(ctx).Fill().Center().Gap(8).Children(func() {
				n.Text(ctx, v.failure).TextColor(t.Tokens.Color("destructive"))
				if tab.ExternalPath != nil {
					if d.chatWorktreeIsLocal(tab.WorktreeID) && t.Button(ctx, u.ButtonOptions{Label: d.tr.EditorRetryFile(), Variant: u.ButtonOutline, Size: "sm"}).Clicked() {
						d.openExternalChatFile(tab.WorktreeID, chatPathTarget{full: *tab.ExternalPath}, "")
					}
					d.externalFileSystemButton(ctx, tab)
				}
				if tab.ExternalPath == nil && t.Button(ctx, u.ButtonOptions{Label: d.tr.EditorRetryFile(), Variant: u.ButtonOutline, Size: "sm"}).Clicked() {
					d.refreshFileFromDisk(tab, v)
				}
			})
			return
		}
		if v.result == nil {
			return
		}
		if v.result.Kind != "text" && (tab.DirtyDraftContent == nil || tab.ExternalPath != nil) {
			d.fileBinaryContent(ctx, tab, v)
			return
		}
		if v.code == nil {
			buffer := editor.NewBuffer(v.content)
			buffer.SetLanguage(editorappearance.FileLanguage(tab.RelativePath))
			v.code = &editor.State{Buffer: buffer}
			v.codeVersion = buffer.Version()
			v.languagePath = tab.RelativePath
		}
		if v.languagePath != tab.RelativePath {
			v.languagePath = tab.RelativePath
			v.code.Buffer.SetLanguage(editorappearance.FileLanguage(tab.RelativePath))
		}
		if v.location != nil && (!isMarkdownFile(tab.RelativePath) || tab.ViewMode != "preview" || len(v.content) > markdownPreviewLimit) {
			position := *v.location
			if position.Col > 0 && position.Line < v.code.Buffer.LineCount() {
				remaining := position.Col
				position.Col = 0
				for index, r := range v.code.Buffer.Line(position.Line) {
					width := utf16.RuneLen(r)
					if remaining < width {
						break
					}
					remaining -= width
					position.Col = index + len(string(r))
				}
			}
			v.code.GoTo(position)
			v.location = nil
		}
		v.code.Font = n.Font{Family: t.CodeFont, Size: t.CodeFontSize}
		v.code.ReadOnly = tab.ExternalPath != nil || d.fileClose.pending && d.fileClose.application || d.fileCloseQueued(tab)
		v.code.Label = tab.RelativePath
		v.code.Bindings = d.keymap.editor
		appearance := d.fileEditorTheme()
		if v.code.Theme == nil || *appearance != *v.code.Theme {
			v.code.Theme = appearance
		}
		v.code.RenderFindBar = func(c *n.Context, bar n.Element, find *editor.FindBar) {
			d.fileFindBar(c, bar, find, v.editorWidth)
		}
		d.fileEditorToolbar(ctx, tab, v)
		if v.conflict != nil {
			d.fileConflictBanner(ctx, tab, v)
		}
		d.fileConflictDialog(ctx, tab, v)
		d.fileEditorBody(ctx, tab, v)
		if v.saving {
			n.Text(ctx, d.tr.ChatLoading()).FontSize(t.CaptionFontSize())
		}
	})
}
func (d *desktop) saveFile(tab *c.FileTab, v *fileView) bool {
	if d.awaitNotebookDraft(v, func() { d.saveEncodedFile(d.latestFileTab(tab), v) }) {
		return true
	}
	return d.saveEncodedFile(tab, v)
}

func (d *desktop) saveEncodedFile(tab *c.FileTab, v *fileView) bool {
	if tab.ExternalPath != nil || v.conflict != nil || tab.DirtyDraftContent == nil {
		return false
	}
	if v.saving {
		v.autoSavePending = true
		return true
	}
	if tab.DiskBaseline == nil {
		d.setFileConflict(v, nil)
		return false
	}
	return d.writeFile(tab, v, *tab.DiskBaseline)
}

func (d *desktop) writeFile(tab *c.FileTab, v *fileView, baseline c.FileDiskBaseline) bool {
	if d.resourceRestartActive() || tab.ExternalPath != nil || d.fileCloseQueued(tab) || v.saving || v.loading || v.result == nil || (v.result.Kind != "text" && tab.DirtyDraftContent == nil) || d.fileClose.pending && d.fileClose.application || d.explorerMutationLocked(tab.WorktreeID, tab.RelativePath) {
		return false
	}
	v.saving = true
	v.diskRead++
	v.autoSavePending = false
	v.saveDone = make(chan struct{})
	v.saveWorktree, v.savePath = tab.WorktreeID, tab.RelativePath
	v.saveFailure = ""
	content := v.content
	id, relative := tab.WorktreeID, tab.RelativePath
	d.runCloseWork(func() {
		var response struct {
			Status   string              `json:"status"`
			Result   *c.FileReadResult   `json:"result"`
			Baseline *c.FileDiskBaseline `json:"baseline"`
		}
		err := d.client.Request(context.Background(), "files.writeTextConditional", c.FileRequest{WorktreeID: id, RelativePath: relative, Content: content, Baseline: &baseline}, &response)
		mygo.RunOnMain(func() {
			done := v.saveDone
			defer close(done)
			v.saving = false
			if err != nil {
				v.saveFailure = d.tr.UserError(err, "userErrors.files")
			} else if response.Status == "conflict" {
				d.setFileConflict(v, response.Baseline)
			} else if response.Result != nil {
				v.conflict, v.compareOpen = nil, false
				saved := *v.result
				saved.Mtime, saved.Size, saved.ModifiedAt, saved.ETag = response.Result.Mtime, response.Result.Size, response.Result.ModifiedAt, response.Result.ETag
				saved.Kind, saved.Content = "text", content
				v.result, v.diskMissing, v.unbasedDraft = &saved, false, false
				if d.data.Session != nil && d.data.Session.WorktreeID == id {
					for _, current := range d.data.Session.Tabs {
						if file, ok := current.(*c.FileTab); ok && file.ID == tab.ID {
							tab = file
							break
						}
					}
				}
				tab.DiskBaseline = &c.FileDiskBaseline{Kind: "existing", Mtime: &response.Result.Mtime, Size: &response.Result.Size, ETag: response.Result.ETag}
				if !v.notebook.dirty && v.content == content {
					if v.restoredDraft {
						v.diskRefreshPending = true
						v.restoredDraft = false
					}
					tab.DirtyDraftContent = nil
					tab.DiskBaseline = nil
					if v.code != nil {
						v.code.Buffer.MarkSaved()
					}
				}
				if !v.notebook.dirty || content != v.content {
					d.persistFileDraft(tab, v, true)
				}
			}
			if v.diskRefreshPending {
				v.diskRefreshPending = false
				if v.saveFailure == "" {
					d.refreshFileFromDisk(tab, v)
				}
			}
			if d.quitRequest != nil && (err != nil || response.Status == "conflict") {
				d.cancelApplicationClose(err)
			}
			if v.saveFailure != "" {
				d.toasts.Show(u.ToastError, v.saveFailure, u.ToastOptions{})
			}
			if v.autoSavePending && v.saveFailure == "" {
				d.autoSaveFile(v)
			}
			d.advanceFileSaveBatch()
			d.window.Invalidate()
		})
	})
	return true
}
func (d *desktop) fileBinaryContent(ctx *n.Context, tab *c.FileTab, v *fileView) {
	if tab.ExternalPath != nil && v.result.Kind == "binary-preview" {
		d.fileEditorToolbar(ctx, tab, v)
	}
	if v.result.MimeType == "application/pdf" {
		d.filePDF(ctx, tab, v)
		return
	}
	if v.result.Kind == "binary-preview" && strings.HasPrefix(v.result.MimeType, "image/") {
		d.filePicture(ctx, tab, v)
		return
	}
	n.Column(ctx).Fill().Center().Gap(8).Children(func() {
		d.fileTabIcon(ctx, tab)
		n.Text(ctx, tab.Title)
		if tab.ExternalPath != nil {
			n.Text(ctx, d.tr.UserErrorsPreview())
			d.externalFileSystemButton(ctx, tab)
			return
		}
		if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.FileExplorerOpenContainingFolder(), Variant: u.ButtonGhost}).Clicked() {
			d.explorerAction(d.explorerView(), &c.DirectoryEntry{Name: tab.Title, RelativePath: tab.RelativePath, Kind: "file"}, "reveal")
		}
	})
}

func (d *desktop) externalFileSystemButton(ctx *n.Context, tab *c.FileTab) {
	if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.TerminalOpenFileWithDefaultApp(), Variant: u.ButtonOutline, Size: "sm"}).Clicked() {
		d.openExternalTerminalFileInSystem(tab)
	}
}
func (d *desktop) downloadExplorerFile(v *explorerView, p string) {
	go func() {
		destination, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: d.window, DefaultPath: path.Base(p), Title: d.tr.SshDownload()})
		if err != nil || destination == "" {
			if err != nil {
				mygo.RunOnMain(func() { d.explorerError(v, err); d.window.Invalidate() })
			}
			return
		}
		owner := "download:" + uuid.NewString()
		var resource c.FilePreviewResource
		client := d.client
		err = client.Request(context.Background(), "files.preview.open", c.FileRequest{WorktreeID: v.worktree, RelativePath: p, OwnerID: owner, Download: true}, &resource)
		if err == nil {
			defer func() {
				// The transfer already owns its success or failure outcome.
				_ = client.Request(context.Background(), "files.preview.close", c.FileRequest{OwnerID: owner, ResourceID: resource.ResourceID}, nil)
			}()
			var out *os.File
			out, err = os.CreateTemp(filepath.Dir(destination), ".hearth-download-*")
			if err == nil {
				temporary := out.Name()
				defer func() { _ = os.Remove(temporary) }()
				for offset := int64(0); offset < resource.Size && err == nil; {
					length := int(min(int64(1024*1024), resource.Size-offset))
					var bytes []byte
					err = client.Request(context.Background(), "files.preview.read", c.FileRequest{OwnerID: owner, ResourceID: resource.ResourceID, Version: resource.Version, Offset: offset, Length: length}, &bytes)
					if err != nil {
						break
					}
					if len(bytes) != length {
						err = io.ErrUnexpectedEOF
						break
					}
					_, err = out.Write(bytes)
					offset += int64(len(bytes))
				}
				if err == nil {
					err = out.Sync()
				}
				closeErr := out.Close()
				if err == nil {
					err = closeErr
				}
				if err == nil {
					err = os.Rename(temporary, destination)
				}
			}
		}
		mygo.RunOnMain(func() { d.explorerError(v, err); d.window.Invalidate() })
	}()
}

func (d *desktop) refreshWatchedFiles(v *explorerView, changes []app.ExplorerWatchChange) {
	if d.data.Session == nil || d.data.Session.WorktreeID != v.worktree {
		return
	}
	changed := make(app.ExplorerSubtrees, len(changes))
	for _, change := range changes {
		changed[change.Path] = true
	}
	for _, tab := range d.data.Session.Tabs {
		file, ok := tab.(*c.FileTab)
		if !ok || file.ExternalPath != nil {
			continue
		}
		view := d.explorer.files[file.ID]
		if view == nil || view.loading || view.notebook.dirty || file.DirtyDraftContent != nil && !view.saving {
			continue
		}
		if !changed.Contains(file.RelativePath) {
			continue
		}
		if view.saving {
			view.diskRefreshPending = true
		} else {
			d.refreshFileFromDisk(file, view)
		}
	}
}
