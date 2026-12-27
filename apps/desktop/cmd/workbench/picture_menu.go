package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	n "github.com/egoist/mygo/ui"
)

const (
	// pictureReadTimeout bounds the lookup of a picture's file.
	pictureReadTimeout = 15 * time.Second
	// pictureVectorSide is the longest side, in pixels, an SVG is copied at.
	pictureVectorSide = 2048
)

// pictureSource is a picture on screen: what its context menu and the full
// preview act on.
type pictureSource struct {
	name string
	// load reads the full picture. It runs off the main thread.
	load func() ([]byte, error)
	// locate finds the picture's file on this computer, off the main thread.
	// Nil is for a picture without one, as from a website or an SSH host.
	locate func() (pictureFile, error)
	// chat returns the Chat that would take the picture, or nil when it cannot
	// take one now. A nil function leaves the action out.
	chat func() *chatView
}

// pictureFile is where a picture is on this computer.
type pictureFile struct {
	path string
	// private is a file only to be shown in its folder: the Chat's own copy,
	// which must not change, or a file that may no longer hold this picture.
	private bool
}

// pictureExtensions are the names other applications open as a picture. A file
// under any other name could be a program.
var pictureExtensions = []string{".png", ".apng", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".ico", ".tif", ".tiff", ".svg", ".avif", ".heic"}

func hasPictureExtension(name string) bool {
	return slices.Contains(pictureExtensions, strings.ToLower(filepath.Ext(name)))
}

// pictureName is a safe file name for the picture's contents. A name from a
// website or an agent gets a picture's extension unless it already has one.
func pictureName(name string, data []byte) string {
	name = strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, path.Base(strings.ReplaceAll(name, `\`, "/")))
	if !filepath.IsLocal(name) || name == "." {
		name = "image"
	}
	if hasPictureExtension(name) {
		return name
	}
	switch http.DetectContentType(data) {
	case "image/jpeg":
		return name + ".jpg"
	case "image/gif":
		return name + ".gif"
	case "image/webp":
		return name + ".webp"
	case "image/bmp":
		return name + ".bmp"
	case "image/x-icon":
		return name + ".ico"
	case "text/xml; charset=utf-8", "text/plain; charset=utf-8", "text/html; charset=utf-8":
		return name + ".svg"
	}
	return name + ".png"
}

// pictureMenu gives a picture its context menu. source is only called while the
// menu is open.
func (d *desktop) pictureMenu(ctx *n.Context, state *u.ContextMenuState, trigger n.Element, source func() pictureSource) {
	action := d.theme.SecondaryContextMenuDynamic(ctx, state, trigger, func(bool) []u.ContextMenuAction { return d.pictureActions(source()) })
	if action != "" {
		d.pictureAction(action, source())
	}
}

// localPictureMenu is pictureMenu for a picture whose element keeps the state.
func (d *desktop) localPictureMenu(ctx *n.Context, trigger n.Element, source func() pictureSource) {
	d.pictureMenu(ctx, n.Local(trigger, "picture-menu", func() u.ContextMenuState { return u.ContextMenuState{} }), trigger, source)
}

func (d *desktop) pictureActions(source pictureSource) []u.ContextMenuAction {
	tr := d.tr
	preview := tr.TerminalOpenFileWithDefaultApp()
	if runtime.GOOS == "darwin" {
		preview = tr.ChatImagePreviewQuickLook()
	}
	actions := []u.ContextMenuAction{
		{ID: "copy", Label: tr.ToolCopyImage(), Icon: "Copy01Icon"},
		{ID: "download", Label: tr.ChatImagePreviewDownload(), Icon: "Download01Icon"},
		{ID: "preview", Label: preview, Icon: "ViewIcon"},
	}
	if source.chat != nil {
		actions = append(actions, u.ContextMenuAction{ID: "addToChat", Label: tr.CaptureTrayAddToChat(), Icon: "Attachment01Icon", Disabled: source.chat() == nil})
	}
	if source.locate != nil {
		actions = append(actions, u.ContextMenuAction{ID: "reveal", Label: revealFileLabel(tr), Icon: "FolderViewIcon"})
	}
	return actions
}

// nativePictureMenu is the menu of a picture in a web view, which only shows
// the system's menus.
func (d *desktop) nativePictureMenu(source pictureSource) *mygo.Menu {
	var items []*mygo.MenuItem
	for _, action := range d.pictureActions(source) {
		items = append(items, &mygo.MenuItem{Label: action.Label, Disabled: action.Disabled, Click: func(*mygo.MenuItem, *mygo.Window) { d.pictureAction(action.ID, source) }})
	}
	return mygo.NewMenu(items)
}

func (d *desktop) pictureAction(id string, source pictureSource) {
	switch id {
	case "copy":
		go d.copyPicture(source)
	case "download":
		go d.savePicture(source)
	case "preview":
		go d.previewPicture(source)
	case "addToChat":
		d.addPictureToChat(source)
	case "reveal":
		go func() {
			file, err := source.locate()
			if err == nil {
				_, err = os.Stat(file.path)
			}
			if err != nil {
				mygo.RunOnMain(func() { d.toastError(d.tr.ErrorTitlesOpenFile(), err, "userErrors.files") })
				return
			}
			mygo.Shell.ShowItemInFolder(file.path)
		}()
	}
}

// pictureLightboxItem is the picture as the full preview shows it. key is the
// one its place on screen passes to ImageLightboxState.Source.
func (d *desktop) pictureLightboxItem(key any, title string, thumbnail n.ImageSource, source pictureSource) u.ImageLightboxItem {
	return u.ImageLightboxItem{Key: key, Title: title, Thumbnail: thumbnail, Load: source.load,
		Save:    func() { go d.savePicture(source) },
		Actions: func() []u.ContextMenuAction { return d.pictureActions(source) },
		OnAction: func(id string) bool {
			d.pictureAction(id, source)
			// The preview covers the Composer that takes the picture.
			return id == "addToChat"
		},
	}
}

// pictureFailure reports a failed action. It is safe off the main thread.
func (d *desktop) pictureFailure(title func(i18n.Translator) string, err error) {
	if err != nil {
		mygo.RunOnMain(func() { d.toastError(title(d.tr), err, "userErrors.attachment") })
	}
}

// copyPicture puts the full picture on the clipboard as PNG, which every
// application that pastes pictures reads.
func (d *desktop) copyPicture(source pictureSource) {
	data, err := source.load()
	if err == nil && http.DetectContentType(data) != "image/png" {
		var picture image.Image
		if picture, err = decodePicture(data); err == nil {
			var out bytes.Buffer
			err = png.Encode(&out, picture)
			data = out.Bytes()
		}
	}
	if err == nil {
		err = mygo.Clipboard.Write(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, data))))
	}
	d.pictureFailure(i18n.Translator.ErrorTitlesCopy, err)
}

func (d *desktop) savePicture(source pictureSource) {
	data, err := source.load()
	if err == nil {
		// A name alone opens the dialog in the working directory, which is the
		// disk's root for an application started from the Finder.
		suggested := pictureName(source.name, data)
		if downloads, e := mygo.App.Path(mygo.PathDownloads); e == nil {
			suggested = filepath.Join(downloads, suggested)
		}
		var destination string
		destination, err = mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: d.window, DefaultPath: suggested})
		if err == nil && destination != "" {
			err = os.WriteFile(destination, data, 0600)
		}
	}
	d.pictureFailure(i18n.Translator.ErrorTitlesSaveImage, err)
}

// previewPicture shows the picture in Quick Look, or in the default application
// of a system without it.
func (d *desktop) previewPicture(source pictureSource) {
	path, err := d.pictureForOthers(source)
	if err == nil {
		if runtime.GOOS == "darwin" {
			err = mygo.Shell.PreviewItem(path)
		} else {
			err = mygo.Shell.OpenPath(path)
		}
	}
	d.pictureFailure(i18n.Translator.ErrorTitlesOpenFile, err)
}

func (d *desktop) addPictureToChat(source pictureSource) {
	go func() {
		path, err := d.pictureForOthers(source)
		if err != nil {
			d.pictureFailure(i18n.Translator.ErrorTitlesAddAttachment, err)
			return
		}
		mygo.RunOnMain(func() {
			view := source.chat()
			if view == nil {
				d.toasts.Show(u.ToastError, d.tr.ChatComposerDraftBusy(), u.ToastOptions{})
				return
			}
			d.importComposerAttachments(view, []string{path}, nil, false)
			d.showPictureChat(view)
		})
	}()
}

// showPictureChat brings the Chat forward when another tab, such as the
// picture's own, covers it.
func (d *desktop) showPictureChat(view *chatView) {
	session := d.presentedChatView()
	active := mainViewActiveTab(session)
	if active == nil {
		return
	}
	for _, tab := range session.Tabs {
		if chat, ok := tab.(*c.ChatTab); ok && chat.ThreadID == view.snapshot.Thread.ID && chat.ThreadID == session.ViewID && chat.ID != *active {
			d.activateChatTab(chat.ID)
			return
		}
	}
}

// pictureForOthers returns a file to hand to a Chat or another application: the
// picture's own, or a copy that lasts until Hearth quits.
func (d *desktop) pictureForOthers(source pictureSource) (string, error) {
	if source.locate != nil {
		if file, err := source.locate(); err == nil && !file.private {
			// A link's own name says nothing about what it opens.
			if path, err := filepath.EvalSymlinks(file.path); err == nil && hasPictureExtension(path) {
				return path, nil
			}
		}
	}
	data, err := source.load()
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "hearth-preview-*")
	if err != nil {
		return "", err
	}
	mygo.RunOnMain(func() { d.pictureCopies = append(d.pictureCopies, dir) })
	path := filepath.Join(dir, pictureName(source.name, data))
	return path, os.WriteFile(path, data, 0600)
}

// worktreePicture locates a picture of a Worktree on this computer.
func (d *desktop) worktreePicture(worktree, relative string) func() (pictureFile, error) {
	if !d.chatWorktreeIsLocal(worktree) {
		return nil
	}
	return func() (pictureFile, error) {
		ctx, cancel := context.WithTimeout(context.Background(), pictureReadTimeout)
		defer cancel()
		target, err := d.client.FileTarget(ctx, worktree, relative, "open")
		if err != nil {
			return pictureFile{}, err
		}
		return pictureFile{path: target.AbsolutePath}, nil
	}
}

// attachmentPicture is a picture attached to a Chat: the person's own file, or
// the copy the Chat keeps.
func (d *desktop) attachmentPicture(worktree, thread string, item c.ChatAttachment) pictureSource {
	source := pictureSource{name: item.Name, load: func() ([]byte, error) { return d.readChatAttachmentImage(worktree, thread, item) }}
	if item.ID == "" || !d.chatWorktreeIsLocal(worktree) {
		return source
	}
	unavailable := errors.New(d.tr.UserErrorsAttachmentUnavailable())
	source.locate = func() (pictureFile, error) {
		ctx, cancel := context.WithTimeout(context.Background(), pictureReadTimeout)
		defer cancel()
		var state c.ChatAttachmentState
		err := d.client.Request(ctx, c.ChatAttachmentStateMethod, c.ChatImageReadInput{ThreadID: thread, WorktreeID: worktree, Image: item}, &state)
		if err == nil && !state.Available {
			err = unavailable
		}
		return pictureFile{path: state.Path, private: state.Version == ""}, err
	}
	return source
}

// pictureChat returns the Chat that takes a picture shown in view: view itself,
// or the presented one for a transcript that takes no messages.
func (d *desktop) pictureChat(view *chatView) func() *chatView {
	return func() *chatView {
		if chatReadOnly(view) {
			return d.captureChat()
		}
		if chatTakesFiles(view) {
			return view
		}
		return nil
	}
}

func chatReadOnly(view *chatView) bool {
	return view == nil || view.agentTranscript || view.snapshot == nil || view.draft == nil || view.snapshot.Execution.TranscriptOnly() ||
		view.snapshot.Thread.ArchivedAt != nil || view.snapshot.Thread.SideMode == c.ChatSideModeReadOnly
}

// chatTakesFiles reports whether the view's Composer takes files now.
func chatTakesFiles(view *chatView) bool {
	return !chatReadOnly(view) && !view.sending && !view.queueBusy && !view.composerHeld && !view.composerMenu.importing
}

// decodePicture decodes any picture Hearth shows, upright, or the first frame of
// an animated one.
func decodePicture(data []byte) (image.Image, error) {
	picture, _, err := image.Decode(bytes.NewReader(data))
	if err == nil {
		return uprightPicture(picture, u.ExifOrientation(data)), nil
	}
	var largest image.Image
	for _, entry := range iconImages(data) {
		if icon := decodeIcon(entry); icon != nil && (largest == nil || icon.Bounds().Dx() > largest.Bounds().Dx()) {
			largest = icon
		}
	}
	if largest != nil {
		return largest, nil
	}
	if svg, e := n.ParseSVG(data); e == nil {
		if w, h := svg.Size(); w > 0 && h > 0 {
			scale := min(2, pictureVectorSide/max(w, h))
			return svg.Image(max(1, int(w*scale)), max(1, int(h*scale)), nil), nil
		}
	}
	return nil, err
}

// uprightPicture turns a photo as its EXIF orientation, 2 to 8, says.
func uprightPicture(from image.Image, orientation int) image.Image {
	if orientation < 2 || orientation > 8 {
		return from
	}
	b := from.Bounds()
	w, h := b.Dx(), b.Dy()
	size := image.Rect(0, 0, w, h)
	if orientation >= 5 {
		size = image.Rect(0, 0, h, w)
	}
	to := image.NewRGBA(size)
	for y := range h {
		for x := range w {
			// Where the stored pixel belongs in the upright picture.
			var at image.Point
			switch orientation {
			case 2:
				at = image.Pt(w-1-x, y)
			case 3:
				at = image.Pt(w-1-x, h-1-y)
			case 4:
				at = image.Pt(x, h-1-y)
			case 5:
				at = image.Pt(y, x)
			case 6:
				at = image.Pt(h-1-y, x)
			case 7:
				at = image.Pt(h-1-y, w-1-x)
			case 8:
				at = image.Pt(y, w-1-x)
			}
			to.Set(at.X, at.Y, from.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return to
}
