package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/fileicons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) historyFileCard(ctx *n.Context, in c.HistoryFileRequest) {
	t := d.theme
	n.Row(ctx).AlignItems(n.Center).MaxWidth(320).Radius(u.RadiusLG).Background(t.Tokens.Color("well")).Border(1, t.Tokens.Color("edge")).Children(func() {
		if t.Button(ctx.Key("open"), u.ButtonOptions{Label: in.Name, Variant: u.ButtonGhost, Children: func() {
			fileicons.Draw(ctx, in.Name, t.Tokens.Dark).Size(16, 16)
			n.Text(ctx, in.Name).SingleLine().MinWidth(0)
		}}).MinWidth(0).Clicked() {
			d.openHistoryAttachment(in, false)
		}
		if t.Button(ctx.Key("save"), u.ButtonOptions{Label: d.tr.ChatHistoryFilesSaveAs(), Variant: u.ButtonGhost, Size: "icon", Children: func() { n.Icon(ctx, icons.Get("Download01Icon", false)).Size(16, 16) }}).Shrink(0).Clicked() {
			d.openHistoryAttachment(in, true)
		}
	})
}

func (d *desktop) openHistoryAttachment(in c.HistoryFileRequest, save bool) {
	visible := d.beginChatPathOpen(in.WorktreeID, !save)
	if visible == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var result c.HistoryFileContent
		err := d.client.Request(ctx, "chat.history.readFile", in, &result)
		source := result.Path
		if err == nil && result.OriginalUnavailable {
			choice, e := mygo.Dialog.Message(mygo.MessageOptions{Parent: d.window, Type: mygo.MessageWarning, Title: in.Name, Message: d.tr.ChatHistoryFilesUseCurrent(), Detail: strconv.QuoteToGraphic(source), Buttons: []string{d.tr.CommonConfirm(), d.tr.CommonCancel()}, CancelButton: 1, DefaultButton: 1})
			if e == nil && choice.Button != 0 {
				return
			}
			err = e
		}
		if err == nil && result.Data == nil && source != "" {
			mygo.RunOnMain(func() {
				if !visible() {
					return
				}
				root := d.chatWorktreePath(in.WorktreeID)
				if root == "" || !d.chatWorktreeIsLocal(in.WorktreeID) {
					d.toastError(d.tr.ErrorTitlesOpenAttachment(), errors.New(d.tr.UserErrorsAttachmentUnavailable()), "userErrors.files")
					return
				}
				full := filepath.Clean(source)
				if !filepath.IsAbs(full) {
					if !filepath.IsLocal(full) {
						d.toastError(d.tr.ErrorTitlesOpenAttachment(), errors.New(d.tr.UserErrorsAttachmentUnavailable()), "userErrors.files")
						return
					}
					full = filepath.Join(root, full)
				}
				target := chatPathTarget{full: full}
				if rel, e := filepath.Rel(root, full); e == nil && filepath.IsLocal(rel) {
					target.inside = true
					target.relative = filepath.ToSlash(rel)
				}
				if !save {
					d.openChatPath(in.WorktreeID, target)
				} else {
					d.openExternalChatFile(in.WorktreeID, target, "saveAs", true)
				}
			})
			return
		}
		if err == nil && result.Data == nil {
			err = errors.New(d.tr.UserErrorsAttachmentUnavailable())
		}
		var dir, preview string
		if err == nil && save {
			err = d.exportHistoryFile(in.Name, func(out *os.File) error { _, e := out.Write(result.Data); return e })
		}
		if err == nil && !save {
			dir, err = os.MkdirTemp("", "hearth-preview-*")
			if err == nil {
				name := filepath.Base(in.Name)
				if !filepath.IsLocal(name) || name == "." {
					name = "document"
				}
				preview = filepath.Join(dir, name)
				err = os.WriteFile(preview, result.Data, 0600)
			}
		}
		mygo.RunOnMain(func() {
			if err != nil || !visible() {
				if dir != "" {
					_ = os.RemoveAll(dir)
				}
				if err != nil && visible() {
					d.toastError(d.tr.ErrorTitlesOpenAttachment(), err, "userErrors.files")
				}
				return
			}
			if preview != "" {
				if runtime.GOOS == "darwin" {
					if e := mygo.Shell.PreviewItem(preview); e != nil {
						_ = os.RemoveAll(dir)
						d.toastError(d.tr.ErrorTitlesOpenAttachment(), e, "userErrors.files")
						return
					}
					for _, previous := range d.historyPreviewDirs {
						_ = os.RemoveAll(previous)
					}
					d.historyPreviewDirs = []string{dir}
					return
				}
				d.historyPreviewDirs = append(d.historyPreviewDirs, dir)
				d.openExternalChatFile(in.WorktreeID, chatPathTarget{full: preview}, "openHistoryPreview", true)
			}
		})
	}()
}

// Replace the destination only after writing and closing the complete attachment.
func (d *desktop) exportHistoryFile(name string, write func(*os.File) error) error {
	destination, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: d.window, DefaultPath: filepath.Base(name), Title: d.tr.ChatHistoryFilesSaveAs()})
	if err != nil || destination == "" {
		return err
	}
	out, err := os.CreateTemp(filepath.Dir(destination), ".hearth-download-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(out.Name()) }()
	err = write(out)
	if e := out.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(out.Name(), destination)
}
