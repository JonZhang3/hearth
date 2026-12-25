package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/editorappearance"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	md "github.com/egoist/mygo/ui/markdown"
	"github.com/google/uuid"
)

func isNotebook(name string) bool { return strings.EqualFold(path.Ext(name), ".ipynb") }

type fileNotebookState struct {
	source, description       string
	loaded, parsing           bool
	doc                       *core.Notebook
	list                      n.ListState
	editing                   string
	buffer                    *editor.State
	bufferVersion             uint64
	editors                   map[string]*editor.State
	waiters                   []notebookDraftWaiter
	runID                     string
	confirm                   bool
	pending, pendingPath      string
	confirmedCode             core.NotebookPython
	rowKeys                   []string
	dirty, sourceStale        bool
	revision, encodedRevision uint64
	encodeTimer               *time.Timer
	encoding                  bool
	dialog                    u.DialogState
}

func (s *fileNotebookState) key(i int) string {
	if i < 0 || i >= len(s.rowKeys) {
		return fmt.Sprintf("removed:%d", i)
	}
	return s.rowKeys[i]
}

func (s *fileNotebookState) install(doc *core.Notebook) {
	s.doc = doc
	s.rowKeys = nil
	s.editors = make(map[string]*editor.State)
	s.editing, s.buffer = "", nil
	if doc != nil {
		s.description = doc.Description()
		s.rowKeys = make([]string, len(doc.Cells))
		for i := range s.rowKeys {
			s.rowKeys[i] = strconv.Itoa(i)
		}
	}
}

func (d *desktop) commitNotebook(tab *c.FileTab, v *fileView) {
	if tab.ExternalPath != nil || v.code.ReadOnly {
		return
	}
	s := &v.notebook
	s.dirty = true
	if v.autoSaveTimer != nil {
		v.autoSaveTimer.Stop()
		v.autoSaveTimer = nil
	}
	s.revision++
	d.fileClose.approved = false
	if s.encodeTimer == nil && !s.encoding {
		s.encodeTimer = time.AfterFunc(200*time.Millisecond, func() {
			mygo.RunOnMain(func() {
				s.encodeTimer = nil
				if d.explorer.files[tab.ID] != v || !s.dirty || s.encoding {
					return
				}
				d.encodeNotebookDraft(v)
			})
		})
	}
	d.window.Invalidate()
}

type notebookDraftWaiter struct {
	revision uint64
	action   func()
}

// Operations consume the first completed snapshot covering their requested edit.
// The live document may already contain later edits, which stay dirty.
func (d *desktop) awaitNotebookDraft(v *fileView, action func()) bool {
	if v == nil || !v.notebook.dirty {
		return false
	}
	s := &v.notebook
	if action != nil {
		s.waiters = append(s.waiters, notebookDraftWaiter{s.revision, action})
	}
	if !s.encoding {
		d.encodeNotebookDraft(v)
	}
	return true
}

func (d *desktop) encodeNotebookDraft(v *fileView) {
	s := &v.notebook
	doc, revision := s.doc.Snapshot(), s.revision
	s.encoding = true
	go func() {
		source := doc.Encode()
		mygo.RunOnMain(func() {
			s.encoding = false
			if d.explorer.files[v.tab.ID] != v {
				return
			}
			s.encodedRevision = revision
			s.dirty = revision < s.revision
			s.sourceStale = true
			s.source, v.content = source, source
			tab := d.latestFileTab(v.tab)
			d.persistFileDraft(tab, v, true)
			if !s.dirty {
				d.scheduleFileAutoSave(v)
			}
			pending := s.waiters
			s.waiters = nil
			for _, wait := range pending {
				if wait.revision <= revision {
					wait.action()
				} else {
					s.waiters = append(s.waiters, wait)
				}
			}
			if s.dirty && !s.encoding {
				d.encodeNotebookDraft(v)
			}
			d.advanceFileSaveBatch()
			d.advanceFileClose()
			d.window.Invalidate()
		})
	}()
}

// Expose the source editor only after its latest preview snapshot is available.
func (d *desktop) syncNotebookSource(v *fileView) bool {
	if d.awaitNotebookDraft(v, nil) {
		return false
	}
	if v.notebook.sourceStale {
		v.code.Buffer.Set(v.content)
		v.codeVersion = v.code.Buffer.Version()
		v.notebook.sourceStale = false
	}
	return true
}

func (d *desktop) notebookButton(ctx *n.Context, label, icon string, disabled bool) bool {
	button := d.theme.Button(ctx.Key(icon), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-sm", MutedForeground: true, Disabled: disabled, Children: func() {
		n.Icon(ctx, icons.Get(icon, false)).Size(16, 16)
	}})
	return d.theme.Tooltip(ctx, button, label).Clicked()
}

func (d *desktop) fileNotebook(ctx *n.Context, tab *c.FileTab, v *fileView) {
	s := &v.notebook
	if !s.loaded || s.source != v.content {
		source, id := v.content, tab.ID
		s.source, s.loaded, s.parsing, s.doc, s.buffer = source, true, true, nil, nil
		s.editing = ""
		s.confirm = false
		go func() {
			doc, _ := core.ParseNotebook(source)
			mygo.RunOnMain(func() {
				if d.explorer.files[id] == v && s.source == source {
					s.install(doc)
					s.parsing = false
					d.window.Invalidate()
				}
			})
		}()
	}
	if s.parsing {
		d.theme.Skeleton(ctx).Height(32).FillWidth()
		return
	}
	if s.doc == nil {
		n.Text(ctx, d.tr.UserErrorsNotebook())
		return
	}
	doc := s.doc
	readonly := v.code.ReadOnly
	local := d.chatWorktreeIsLocal(tab.WorktreeID)
	t := d.theme
	n.Row(ctx).FillWidth().AlignItems(n.Center).Gap(8).Padding(4, 14).BorderWidth(0, 0, 1, 0).BorderColor(t.Tokens.Color("edge")).Children(func() {
		n.Icon(ctx, icons.Get("Notebook01Icon", false)).Size(16, 16).TextColor(t.Tokens.Color("icon"))
		count := fmt.Sprintf("%d cells", len(doc.Cells))
		if strings.HasPrefix(d.tr.Locale, "zh") {
			count = fmt.Sprintf("%d 个单元格", len(doc.Cells))
		} else if len(doc.Cells) == 1 {
			count = "1 cell"
		}
		n.Text(ctx, count+"  ·  "+s.description).SingleLine().MinWidth(0).Grow(1).FontFeatures("tnum").FontSize(t.SmallFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
		if !local && !readonly {
			hint := "Python runs in local worktrees only"
			if strings.HasPrefix(d.tr.Locale, "zh") {
				hint = "仅本地工作区支持运行 Python"
			}
			n.Text(ctx, hint).SingleLine().MinWidth(0).TextColor(d.theme.Tokens.Color("muted-foreground"))
		}
		if d.notebookButton(ctx, d.tr.CommonAdd(), "Add01Icon", readonly) {
			cell := core.NotebookCell{}
			cell.Set("metadata", map[string]any{})
			cell.Set("cell_type", "code")
			cell.Set("source", []string{})
			cell.Set("outputs", []any{})
			cell.Set("execution_count", nil)
			doc.Cells = append(doc.Cells, cell)
			s.rowKeys = append(s.rowKeys, uuid.NewString())
			doc.SetCellID(len(doc.Cells)-1, uuid.NewString())
			s.description = doc.Description()
			d.commitNotebook(tab, v)
			s.list.ScrollTo(len(doc.Cells)-1, n.End)
		}
	})
	s.list.Key = func(i int) any { return s.key(i) }
	n.List(ctx.Key(tab.ID), &s.list, len(doc.Cells)).Grow(1).FillWidth().MinHeight(0).Rows(func(r n.ListRow) {
		i := r.Index
		if i >= len(doc.Cells) {
			return
		}
		cell := doc.Cells[i]
		key := s.key(i)
		rc := r.Context
		r.Element().Padding(6, 12).Children(func() {
			n.Column(rc.Key(key)).FillWidth().MinWidth(0).Border(1, t.Tokens.Color("edge")).Radius(u.RadiusMD).Clip().Background(t.Tokens.Color("sunken")).Children(func() {
				kind := cell.Text("cell_type")
				var structure func()
				n.Row(rc).FillWidth().AlignItems(n.Center).Gap(2).Padding(2, 6).Background(t.Tokens.Color("muted")).Children(func() {
					if kind == "code" && d.notebookButton(rc, d.tr.ChatResponseRun(), "PlayIcon", readonly || !local || s.runID != "" || v.saving || v.conflict != nil) {
						id := cell.Text("id")
						if doc.UniqueCell(id) != i {
							id = uuid.NewString()
							doc.SetCellID(i, id)
							s.description = doc.Description()
							d.commitNotebook(tab, v)
						}
						if code, err := doc.PythonThrough(id); err == nil {
							s.pending, s.pendingPath, s.confirmedCode, s.confirm = id, tab.RelativePath, code, true
						}
					}

					choices := []u.SelectOption{{Value: "code", Label: "Code"}, {Value: "markdown", Label: "Markdown"}, {Value: "raw", Label: "Raw"}}
					d.theme.SelectChoiceWithOptions(rc, &kind, choices, u.SelectChoiceOptions{Small: true, Ghost: true, Inline: true, Label: "Cell type", Disabled: readonly, Controlled: true, OnValueChange: func(values []string) {
						if readonly || len(values) == 0 {
							return
						}
						cell.Set("cell_type", values[0])
						if ed := s.editors[key]; ed != nil {
							var lang *editor.Language
							if values[0] == "code" {
								lang = editorappearance.FileLanguage("cell.py")
							}
							ed.Buffer.SetLanguage(lang)
						}
						if values[0] == "code" {
							cell.Set("outputs", []any{})
							cell.Set("execution_count", nil)
						} else {
							delete(cell, "outputs")
							delete(cell, "execution_count")
						}
						s.editing = ""
						s.buffer = nil
						d.commitNotebook(tab, v)
					}})
					if count := string(cell["execution_count"]); kind == "code" && count != "" && count != "null" {
						n.Text(rc, "["+count+"]").Font(t.CodeFont).FontSize(t.CaptionFontSize()).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
					}
					n.Box(rc).Grow(1)
					if d.notebookButton(rc, d.tr.NavigationMoveUp(), "ArrowUp01Icon", readonly || i == 0) {
						structure = func() {
							doc.Cells[i], doc.Cells[i-1] = doc.Cells[i-1], doc.Cells[i]
							s.rowKeys[i], s.rowKeys[i-1] = s.rowKeys[i-1], s.rowKeys[i]
						}
					}
					if d.notebookButton(rc, d.tr.NavigationMoveDown(), "ArrowDown01Icon", readonly || i+1 == len(doc.Cells)) {
						structure = func() {
							doc.Cells[i], doc.Cells[i+1] = doc.Cells[i+1], doc.Cells[i]
							s.rowKeys[i], s.rowKeys[i+1] = s.rowKeys[i+1], s.rowKeys[i]
						}
					}
					if d.notebookButton(rc, d.tr.CommonDelete(), "Delete02Icon", readonly) {
						structure = func() {
							delete(s.editors, key)
							doc.Cells = slices.Delete(doc.Cells, i, i+1)
							s.rowKeys = slices.Delete(s.rowKeys, i, i+1)
						}
					}
				})
				source := cell.Text("source")
				if s.editing == key && s.buffer != nil {
					s.buffer.Font = n.Font{Family: d.theme.CodeFont, Size: d.theme.CodeFontSize}
					s.buffer.ReadOnly = readonly
					s.buffer.Theme = v.code.Theme
					height := float32(min(s.buffer.Buffer.LineCount(), 12)+1) * (t.CodeFontSize + 6)
					input := editor.View(rc.Key("cell-source"), s.buffer).Height(max(42, height)).FillWidth()
					if input.Focused() && !readonly {
						d.keymap.editorFocusSeen = true
					}
					if !readonly && input.Focused() && !d.settings.open {
						d.explorer.autoSave.rendered = v
					}
					if !readonly && s.buffer.Buffer.Version() != s.bufferVersion {
						s.bufferVersion = s.buffer.Buffer.Version()
						cell.Set("source", s.buffer.Buffer.String())
						d.commitNotebook(tab, v)
					}
				} else {
					view := n.Column(rc.Key("cell-body")).FillWidth().MinHeight(40).Padding(9, 12).Focusable().Cursor(t.ActionCursor(false)).Role(n.RoleButton).Label(fmt.Sprintf("Cell %d", i+1))
					view.Children(func() {
						if kind == "markdown" {
							theme := md.DefaultTheme(rc.Theme())
							theme.FontSize = d.theme.UIFontSize
							md.View(rc, source, &md.Options{Theme: theme}).FillWidth()
						} else {
							n.Text(rc, source).Wrap().Font(d.theme.CodeFont).FontSize(d.theme.CodeFontSize)
						}
					})
					if view.Clicked() || view.Submitted() {
						s.editing = key
						ed := s.editors[key]
						if ed == nil {
							b := editor.NewBuffer(source)
							if kind == "code" {
								b.SetLanguage(editorappearance.FileLanguage("cell.py"))
							}
							ed = &editor.State{Buffer: b}
							s.editors[key] = ed
						}
						ed.Label = fmt.Sprintf("Cell %d", i+1)
						s.buffer, s.bufferVersion = ed, ed.Buffer.Version()
						d.window.Invalidate()
					}
				}
				d.notebookOutputs(rc, cell)
				if structure != nil {
					// Finish this frame with the captured row order intact.
					action := structure
					go mygo.RunOnMain(func() {
						if d.explorer.files[tab.ID] != v || s.doc != doc || v.code.ReadOnly || i >= len(doc.Cells) || s.key(i) != key {
							return
						}
						action()
						s.editing = ""
						s.buffer = nil
						d.commitNotebook(tab, v)
					})
				}
			})
		})
	})
	if saved, _ := d.contextShortcut(ctx, shortcuts.FileSave); saved {
		d.saveFile(tab, v)
	}
	title := d.tr.ChatResponseRun() + " Python"
	d.theme.AlertDialogContent(ctx, &s.dialog, &s.confirm, u.AlertDialogOptions{Title: title}, func(n.Element) {
		d.theme.AlertDialogTitle(ctx, title)
		description := "Run this cell and all preceding code cells in the notebook folder?"
		if strings.HasPrefix(d.tr.Locale, "zh") {
			description = "在 Notebook 所在目录运行当前单元格及之前的所有代码单元格？"
		}
		d.theme.AlertDialogDescription(ctx, description)
		d.theme.DialogFooter(ctx).Children(func() {
			if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.CommonCancel(), Variant: u.ButtonOutline}).Clicked() {
				s.confirm = false
			}
			if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.CommonConfirm(), Disabled: !s.confirm || readonly || !local}).Clicked() {
				s.confirm = false
				d.runNotebookCell(tab, v, s.pending)
			}
		})
	})
}

func (d *desktop) runNotebookCell(tab *c.FileTab, v *fileView, id string) {
	s := &v.notebook
	if !d.chatWorktreeIsLocal(tab.WorktreeID) || v.code.ReadOnly || v.conflict != nil || v.saving || s.doc == nil || s.source != v.content || tab.RelativePath != s.pendingPath || s.runID != "" {
		return
	}
	confirmedSource, err := s.doc.PythonThrough(id)
	if err != nil || confirmedSource != s.confirmedCode {
		return
	}
	if d.awaitNotebookDraft(v, func() {
		if s.pending == id && s.confirmedCode == confirmedSource {
			d.runNotebookCell(d.latestFileTab(tab), v, id)
		}
	}) {
		return
	}
	if tab.DirtyDraftContent != nil && !d.saveFile(tab, v) {
		return
	}
	s.runID = id
	done := v.saveDone
	original := v.content
	file := *tab
	go func() {
		if done != nil {
			<-done
		}
		var etag string
		mygo.RunOnMain(func() {
			if d.explorer.files[file.ID] == v && v.saveFailure == "" && !s.dirty && v.result.Content == original && v.content == original && v.tab.RelativePath == file.RelativePath {
				etag = v.result.ETag
			}
		})
		var result c.NotebookRunResult
		var err error
		if etag != "" {
			// Allow process-tree cleanup and transport of the final captured output.
			ctx, cancel := context.WithTimeout(context.Background(), c.NotebookRunTimeout+15*time.Second)
			defer cancel()
			err = d.client.Request(ctx, c.FileRunNotebookCell, c.FileRequest{WorktreeID: file.WorktreeID, RelativePath: file.RelativePath, CellID: id, ETag: etag}, &result)
		}
		mygo.RunOnMain(func() {
			s.runID = ""
			d.window.Invalidate()
			if etag == "" || d.explorer.files[file.ID] != v {
				return
			}
			if err != nil {
				d.toasts.Show(u.ToastError, d.tr.UserError(err, "userErrors.notebook"), u.ToastOptions{})
				return
			}
			tab := d.latestFileTab(v.tab)
			if tab.ViewMode == "source" {
				d.captureFileEditorDraft(tab, v)
			}
			doc := s.doc
			if doc == nil || s.source != v.content || s.parsing {
				var err error
				doc, err = core.ParseNotebook(v.content)
				if err != nil {
					return
				}
			}
			i := doc.UniqueCell(id)
			currentSource, changed := doc.PythonThrough(id)
			if changed != nil || currentSource != confirmedSource || v.conflict != nil || v.tab.RelativePath != file.RelativePath {
				return
			}
			cell := doc.Cells[i]
			outputs := []map[string]any{}
			if result.Stdout != "" {
				outputs = append(outputs, map[string]any{"output_type": "stream", "name": "stdout", "text": result.Stdout})
			}
			if result.TimedOut {
				if result.Stderr != "" {
					outputs = append(outputs, map[string]any{"output_type": "stream", "name": "stderr", "text": result.Stderr})
				}
				outputs = append(outputs, map[string]any{"output_type": "error", "ename": "TimeoutError", "evalue": "Python cell timed out.", "traceback": []string{}})
			} else if result.ExitCode != 0 {
				outputs = append(outputs, map[string]any{"output_type": "error", "ename": "PythonError", "evalue": result.Stderr, "traceback": []string{}})
			} else if result.Stderr != "" {
				outputs = append(outputs, map[string]any{"output_type": "stream", "name": "stderr", "text": result.Stderr})
			}
			cell.Set("outputs", outputs)
			var count int
			_ = json.Unmarshal(cell["execution_count"], &count)
			cell.Set("execution_count", count+1)
			s.parsing = false
			if s.doc != doc {
				s.install(doc)
				s.source = v.content
			}
			d.commitNotebook(tab, v)
			if tab.ViewMode == "source" {
				d.awaitNotebookDraft(v, nil)
			}
		})
	}()
}
