package main

import (
	"context"
	"errors"

	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

type fileConflict struct {
	baseline *c.FileDiskBaseline
	reading  bool
}

func fileBaseline(disk *c.FileReadResult) c.FileDiskBaseline {
	return c.FileDiskBaseline{Kind: "existing", Mtime: &disk.Mtime, Size: &disk.Size, ETag: disk.ETag}
}

func (d *desktop) setFileConflict(v *fileView, baseline *c.FileDiskBaseline) {
	v.conflict = &fileConflict{baseline: baseline}
	v.compareOpen = false
	v.saveFailure = d.tr.EditorSaveConflict()
	v.autoSavePending = false
	if v.autoSaveTimer != nil {
		v.autoSaveTimer.Stop()
		v.autoSaveTimer = nil
	}
}

func (d *desktop) refreshFileFromDisk(tab *c.FileTab, v *fileView) {
	if tab.ExternalPath != nil {
		return
	}
	v.diskRead++
	generation := v.diskRead
	workspace, relative, id := tab.WorkspaceID, tab.RelativePath, tab.ID
	go func() {
		read, err := d.client.ReadFile(context.Background(), workspace, relative)
		mygo.RunOnMain(func() {
			tab := d.latestFileTab(v.tab)
			if d.explorer.files[id] != v || v.diskRead != generation || tab.RelativePath != relative || v.saving || tab.DirtyDraftContent != nil {
				return
			}
			if err != nil {
				v.failure = d.tr.UserError(err, "userErrors.files")
			} else {
				v.failure = ""
				d.replaceFileFromDisk(v, read)
			}
			d.window.Invalidate()
		})
	}()
}

// A reload is one undoable edit of the original buffer.
func (d *desktop) replaceFileFromDisk(v *fileView, read *c.FileReadResult) {
	v.result, v.content, v.diskMissing = read, read.Content, false
	if v.code != nil && read.Kind == "text" {
		if v.code.Buffer.String() != read.Content {
			v.code.Buffer.Set(read.Content)
		}
		v.codeVersion = v.code.Buffer.Version()
		v.code.Buffer.MarkSaved()
	}
}

func (d *desktop) readFileConflict(tab *c.FileTab, v *fileView, revert bool) {
	conflict := v.conflict
	if conflict == nil || conflict.reading || v.saving {
		return
	}
	conflict.reading = true
	revision := v.draftRevision
	workspace, relative, id := tab.WorkspaceID, tab.RelativePath, tab.ID
	go func() {
		disk, err := d.client.ReadFile(context.Background(), workspace, relative)
		mygo.RunOnMain(func() {
			conflict.reading = false
			defer d.window.Invalidate()
			tab := d.latestFileTab(v.tab)
			if d.explorer.files[id] != v || v.conflict != conflict || tab.RelativePath != relative || v.saving {
				return
			}
			if revert && v.draftRevision != revision {
				return
			}
			var fileError *c.RuntimeError
			missing := errors.As(err, &fileError) && fileError.Code == "FILE_NOT_FOUND"
			if missing {
				disk = &c.FileReadResult{Kind: "text", RelativePath: relative}
				conflict.baseline = &c.FileDiskBaseline{Kind: "missing"}
			} else if err != nil {
				d.toasts.Show(u.ToastError, d.tr.UserError(err, "userErrors.files"), u.ToastOptions{})
				return
			} else {
				baseline := fileBaseline(disk)
				conflict.baseline = &baseline
			}
			if revert {
				v.conflict, v.compareOpen, v.saveFailure, v.unbasedDraft = nil, false, "", false
				d.replaceFileFromDisk(v, disk)
				v.diskMissing = missing
				d.persistFileDraft(tab, v, true)
				return
			}
			language := v.code.Buffer.Language()
			old, draft := editor.NewBuffer(disk.Content), editor.NewBuffer(v.content)
			old.SetLanguage(language)
			draft.SetLanguage(language)
			v.compare = &editor.DiffState{Old: old, New: draft}
			v.compareOpen = true
		})
	}()
}

func (d *desktop) overwriteFileConflict(tab *c.FileTab, v *fileView) {
	if conflict := v.conflict; conflict != nil && conflict.baseline != nil && !conflict.reading {
		d.writeFile(tab, v, *conflict.baseline)
	}
}

func (d *desktop) fileConflictBanner(ctx *n.Context, tab *c.FileTab, v *fileView) {
	t, tr := d.theme, d.tr
	n.Row(ctx).FillWidth().Shrink(0).MinWidth(0).Padding(4, 8).Gap(6).AlignItems(n.Center).
		Background(t.Tokens.Color("muted")).BorderWidth(0, 0, 1, 0).BorderColor(t.Tokens.Color("edge")).Children(func() {
		n.Text(ctx, tr.EditorSaveConflict()).MinWidth(0).Grow(1).Wrap().FontSize(t.UIFontSize - 1)
		if t.Button(ctx, u.ButtonOptions{Label: tr.EditorCompareConflict(), Variant: u.ButtonOutline, Size: "sm", Disabled: v.conflict.reading || v.saving}).Clicked() {
			d.readFileConflict(tab, v, false)
		}
		d.fileConflictActions(ctx, tab, v)
	})
}

func (d *desktop) fileConflictActions(ctx *n.Context, tab *c.FileTab, v *fileView) {
	t, tr := d.theme, d.tr
	conflict := v.conflict
	if conflict == nil {
		return
	}
	disabled := conflict.reading || v.saving
	if t.Button(ctx, u.ButtonOptions{Label: tr.EditorOverwriteConflict(), Variant: u.ButtonOutline, Size: "sm", Disabled: disabled || conflict.baseline == nil}).Clicked() {
		d.overwriteFileConflict(tab, v)
	}
	if t.Button(ctx, u.ButtonOptions{Label: tr.EditorRevertConflict(), Variant: u.ButtonGhost, Size: "sm", Disabled: disabled}).Clicked() {
		d.readFileConflict(tab, v, true)
	}
}

func (d *desktop) fileConflictDialog(ctx *n.Context, tab *c.FileTab, v *fileView) {
	if v == nil || v.compare == nil {
		return
	}
	t, tr := d.theme, d.tr
	w, h := ctx.Size()
	t.DialogContent(ctx, &v.compareDialog, &v.compareOpen, u.DialogOptions{
		Title: tr.EditorDiskChanged(), Description: tr.EditorDiskComparison(), Width: min(w*.9, 1024), CloseLabel: tr.CommonClose(),
	}, func(panel n.Element) {
		panel.Height(h * .8)
		t.DialogHeader(ctx).Children(func() {
			t.DialogTitle(ctx, tr.EditorDiskChanged())
			t.DialogDescription(ctx, tr.EditorDiskComparison())
		})
		v.compare.Font = n.Font{Family: t.CodeFont, Size: t.CodeFontSize}
		v.compare.Theme = d.fileEditorTheme()
		editor.DiffView(ctx, v.compare).Grow(1).FillWidth().MinHeight(0)
		t.DialogFooter(ctx).Children(func() {
			d.fileConflictActions(ctx, tab, v)
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonClose(), Variant: u.ButtonOutline, Size: "sm"}).Clicked() {
				v.compareOpen = false
			}
		})
	})
}
