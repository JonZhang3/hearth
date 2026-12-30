package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/editorappearance"
	"github.com/JonZhang3/hearth/apps/desktop/internal/fileicons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/google/uuid"
	"path"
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
	content                   string
	failure                   i18n.UserMessage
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
	video                     fileVideoState
}

func formatExplorerCount(n int) string { return fmt.Sprint(n) }
func (d *desktop) openExplorerFile(v *explorerView, p string) {
	d.openExplorerFileAt(v, p, 0, 0, false)
}

// openExplorerFileAt opens the file in the main area, or with sidebar in the
// right Sidebar, beside what asked for it. Outside the Sidebar, a file that is
// already open shows where it is.
func (d *desktop) openExplorerFileAt(v *explorerView, p string, line, column int, sidebar bool) {
	if v == nil || d.worktreeBusy(v.worktree) || !d.viewShows(v.worktree) {
		return
	}
	worktree := d.data.Session.WorktreeID
	shows := func(tab c.ViewTab) (*c.FileTab, bool) {
		file, ok := tab.(*c.FileTab)
		return file, ok && file.RelativePath == p && file.ExternalPath == nil && file.In() == v.worktree
	}
	for _, tab := range d.data.Session.Tabs {
		if file, ok := shows(tab); ok && !d.fileCloseQueued(file) {
			show := func() { d.activateChatTab(file.ID) }
			if sidebar && !containsTool(d.data.Session.Sidebar.TabIDs, file.ID) {
				show = func() {
					d.changeChatView(worktree, func(current *c.ChatView) (*c.ChatView, error) {
						return core.OpenViewSidebarTab(current, file)
					})
				}
			}
			if line > 0 {
				view := d.fileView(file)
				view.location = &editor.Pos{Line: line - 1, Col: max(0, column-1)}
				if file.ViewMode == "preview" && hasFilePreview(p) {
					show()
					d.setMarkdownMode(file, view, "source")
					return
				}
			}
			show()
			return
		}
	}
	// Every Chat's view names this file's Tab the same way, so they share its
	// editor and unsaved draft.
	checkout, identity := d.checkoutBeside(v.worktree), p
	if checkout != "" {
		identity = checkout + "\x00" + p
	}
	tab := &c.FileTab{ViewTabBase: c.ViewTabBase{ID: core.FileTabID(worktree, identity), Kind: "file", Title: path.Base(p), CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Status: "ready"}, WorktreeID: worktree, Checkout: checkout, RelativePath: p, ViewMode: "preview"}
	if line > 0 {
		tab.ViewMode = "source"
	}
	// Resolve the path again in the queue so two opens share one file tab.
	var opened *c.FileTab
	d.worktreeWrites = append(d.worktreeWrites, viewWrite{
		worktreeID: worktree,
		transform: func(current *c.ChatView) (*c.ChatView, error) {
			for _, item := range current.Tabs {
				if file, ok := shows(item); ok {
					opened = file
					if sidebar {
						return core.OpenViewSidebarTab(current, file)
					}
					return core.ActivateViewTab(current, file.ID)
				}
			}
			opened = tab
			if sidebar {
				return core.InsertViewSidebarTab(current, tab)
			}
			return core.InsertViewTab(current, tab, "")
		},
		settled: func(err error) {
			if err != nil {
				d.explorerError(d.tr.ErrorTitlesOpenFile(), err)
				return
			}
			if opened == nil {
				return
			}
			d.revealOpenedTab(worktree, opened.ID)
			if line > 0 {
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

// fileInSidebar reports whether the file shows in the right Sidebar, where the
// files it links to open too.
func (d *desktop) fileInSidebar(tab *c.FileTab) bool {
	session := d.presentedChatView()
	return session != nil && containsTool(session.Sidebar.TabIDs, tab.ID)
}

func (d *desktop) fileHasDraft(tab *c.FileTab) bool {
	view := d.explorer.files[tab.ID]
	return tab.DirtyDraftContent != nil || view != nil && view.notebook.dirty
}

func (d *desktop) fileTabIcon(ctx *n.Context, tab *c.FileTab) {
	n.Box(ctx).Size(16, 16).Children(func() {
		fileicons.Draw(ctx, tab.RelativePath, d.theme.Tokens.Dark)
		if d.fileHasDraft(tab) {
			n.Box(ctx).Absolute().Left(-2).Top(-2).Size(6, 6).Radius(6/2.0).Background(d.theme.Tokens.Color("primary")).Border(2, d.theme.Tokens.Color("background")).AccessHidden(true).IgnoreInput(true)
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
			err = d.client.Request(ctx, "terminal.link.read", terminalFileRequest(tab), &external)
			result = &external
		} else {
			result, err = d.client.ReadEditorFile(context.Background(), tab.In(), tab.RelativePath, recoverText)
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
						v.failure = i18n.UserMessage{Text: d.tr.TerminalExternalFileReopen()}
					} else {
						v.failure = d.tr.ExplainError(err, "userErrors.files")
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
		if v.failure.Text != "" {
			n.Column(ctx).Fill().Center().Gap(8).Children(func() {
				d.failureNotice(ctx, d.tr.ErrorTitlesOpenFile(), v.failure).MaxWidth(420)
				if tab.ExternalPath != nil {
					if d.chatWorktreeIsLocal(tab.WorktreeID) && t.Button(ctx, u.ButtonOptions{Label: d.tr.EditorRetryFile(), Variant: u.ButtonOutline, Size: "sm"}).Clicked() {
						d.openExternalChatFile(tab.WorktreeID, chatPathTarget{full: *tab.ExternalPath}, "", false)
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
	if d.resourceRestartActive() || tab.ExternalPath != nil || d.fileCloseQueued(tab) || v.saving || v.loading || v.result == nil || (v.result.Kind != "text" && tab.DirtyDraftContent == nil) || d.fileClose.pending && d.fileClose.application || d.explorerMutationLocked(tab.In(), tab.RelativePath) {
		return false
	}
	v.saving = true
	v.diskRead++
	v.autoSavePending = false
	v.saveDone = make(chan struct{})
	v.saveWorktree, v.savePath = tab.In(), tab.RelativePath
	v.saveFailure = ""
	content := v.content
	id, checkout, relative := tab.WorktreeID, tab.In(), tab.RelativePath
	d.runCloseWork(func() {
		var response struct {
			Status   string              `json:"status"`
			Result   *c.FileReadResult   `json:"result"`
			Baseline *c.FileDiskBaseline `json:"baseline"`
		}
		err := d.client.Request(context.Background(), "files.writeTextConditional", c.FileRequest{WorktreeID: checkout, RelativePath: relative, Content: content, Baseline: &baseline}, &response)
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
				d.toastError(d.tr.ErrorTitlesSaveFile(), err, "userErrors.files")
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
	if v.result.Kind == "binary-preview" && strings.HasPrefix(v.result.MimeType, "video/") {
		d.fileVideo(ctx, tab, v)
		return
	}
	d.fileWithoutPreview(ctx, tab, tab.ExternalPath != nil)
}

// fileWithoutPreview offers the file outside Hearth. explain says why, for a
// file that was expected to show.
func (d *desktop) fileWithoutPreview(ctx *n.Context, tab *c.FileTab, explain bool) {
	n.Column(ctx).Fill().Center().Gap(8).Children(func() {
		d.fileTabIcon(ctx, tab)
		n.Text(ctx, tab.Title)
		if explain {
			n.Text(ctx, d.tr.UserErrorsPreview())
		}
		if tab.ExternalPath != nil {
			d.externalFileSystemButton(ctx, tab)
			return
		}
		if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.FileExplorerOpenContainingFolder(), Variant: u.ButtonGhost}).Clicked() {
			d.explorerAction(d.explorerViewOf(tab.In()), &c.DirectoryEntry{Name: tab.Title, RelativePath: tab.RelativePath, Kind: "file"}, "reveal")
		}
	})
}

func (d *desktop) externalFileSystemButton(ctx *n.Context, tab *c.FileTab) {
	if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.TerminalOpenFileWithDefaultApp(), Variant: u.ButtonOutline, Size: "sm"}).Clicked() {
		d.openExternalTerminalFileInSystem(tab)
	}
}

func (d *desktop) refreshWatchedFiles(v *explorerView, changes []app.ExplorerWatchChange) {
	if d.data.Session == nil {
		return
	}
	changed := make(app.ExplorerSubtrees, len(changes))
	for _, change := range changes {
		changed[change.Path] = true
	}
	for _, tab := range d.data.Session.Tabs {
		file, ok := tab.(*c.FileTab)
		if !ok || file.ExternalPath != nil || file.In() != v.worktree {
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
