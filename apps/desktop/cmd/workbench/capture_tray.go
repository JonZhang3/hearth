package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	mygo "github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// capturePreviewPixels bounds a tray preview: a card's long side at 2x.
const capturePreviewPixels = 320

// captureTray keeps the main window's recent captures in its corner.
func (d *desktop) captureTray(ctx *n.Context) {
	d.watchCaptures()
	tr := d.tr
	d.theme.CaptureTray(ctx, &d.captures, u.CaptureTrayOptions{
		Label: tr.CaptureTrayLabel(), CloseLabel: tr.CaptureTrayCloseAll(), BottomInset: u.WorkbenchStatusHeight,
		Actions: func(items []u.CaptureItem) []u.ContextMenuAction {
			// A capture still being saved has no file to offer yet.
			saving := slices.ContainsFunc(items, func(item u.CaptureItem) bool { return item.Path == "" })
			return []u.ContextMenuAction{
				{ID: "copyPath", Label: tr.CaptureTrayCopyPath(), Icon: "CopyLinkIcon", Disabled: saving},
				{ID: "addToChat", Label: tr.CaptureTrayAddToChat(), Icon: "Attachment01Icon", Disabled: saving || d.captureChat() == nil},
				{ID: "reveal", Label: revealFileLabel(tr), Icon: "FolderViewIcon", Disabled: saving},
				{},
				{ID: "close", Label: tr.CaptureTrayClose(), Icon: "CancelSquareIcon"},
				{ID: "trash", Label: tr.CaptureTrayTrash(), Icon: "Delete02Icon", Destructive: true, Disabled: saving},
			}
		},
		OnAction: d.captureAction,
		Hold:     d.captureLightbox.Showing(),
		Open: func(item u.CaptureItem) {
			if item.Kind == u.CaptureVideo {
				var poster n.ImageSource
				if item.Preview != nil {
					poster = item.Preview
				}
				d.captureLightbox.OpenVideo(filepath.Base(item.Path), poster, item.Path)
				return
			}
			var thumbnail n.ImageSource
			if item.Preview != nil {
				thumbnail = item.Preview
			}
			image := d.pictureLightboxItem(item.ID, filepath.Base(item.Path), thumbnail, pictureSource{
				name: filepath.Base(item.Path), chat: d.captureChat,
				load:   func() ([]byte, error) { return os.ReadFile(item.Path) },
				locate: func() (pictureFile, error) { return pictureFile{path: item.Path}, nil },
			})
			// The capture is a file already.
			image.Save = nil
			d.openImageLightbox(&d.captureLightbox, image, true)
		},
		Away: func(item u.CaptureItem, card n.Element) bool {
			return item.Kind != u.CaptureVideo && item.Preview != nil && d.captureLightbox.Source(ctx, item.ID, card, item.Preview, n.Cover, u.RadiusLG)
		},
	})
	d.imageLightbox(ctx, &d.captureLightbox)
}

// captureChat is the Chat whose Composer takes captures: the presented view's.
func (d *desktop) captureChat() *chatView {
	v := d.presentedChatView()
	if v == nil {
		return nil
	}
	view := d.viewChat(v, false)
	if !chatTakesFiles(view) {
		return nil
	}
	return view
}

func (d *desktop) captureAction(id string, items []u.CaptureItem) {
	paths, ids := make([]string, len(items)), make([]string, len(items))
	for i, item := range items {
		paths[i], ids[i] = item.Path, item.ID
	}
	switch id {
	case "copyPath":
		mygo.Clipboard.WriteText(strings.Join(paths, "\n"))
	case "addToChat":
		if view := d.captureChat(); view != nil {
			d.importComposerAttachments(view, paths, nil, false)
		}
	case "reveal":
		// One Finder window for each folder, showing its newest capture.
		folders := []string{}
		for _, path := range paths {
			if folder := filepath.Dir(path); !slices.Contains(folders, folder) {
				folders = append(folders, folder)
				mygo.Shell.ShowItemInFolder(path)
			}
		}
	case "close":
		d.captures.Remove(ids...)
	case "trash":
		tr := d.tr
		d.runCloseWork(func() {
			var trashed []string
			var failures error
			for i, path := range paths {
				if err := mygo.Shell.TrashItem(path); err != nil {
					failures = errors.Join(failures, errors.New(tr.CaptureTrayTrashFailed(filepath.Base(path))))
				} else {
					trashed = append(trashed, ids[i])
				}
			}
			mygo.RunOnMain(func() {
				d.captures.Remove(trashed...)
				if failures != nil {
					d.toasts.Show(u.ToastError, failures.Error(), u.ToastOptions{})
				}
				d.window.Invalidate()
			})
		})
	}
	d.window.Invalidate()
}

// watchCaptures follows the files of the captures in the tray: a capture
// whose file is deleted, trashed or moved away in Finder leaves the tray.
func (d *desktop) watchCaptures() {
	live := map[string]bool{}
	for _, item := range d.captures.Items() {
		if item.Path != "" {
			live[item.Path] = true
		}
	}
	for path, cancel := range d.captureWatches {
		if !live[path] {
			cancel()
			delete(d.captureWatches, path)
		}
	}
	for path := range live {
		if _, ok := d.captureWatches[path]; ok {
			continue
		}
		if d.captureWatches == nil {
			d.captureWatches = map[string]context.CancelFunc{}
		}
		ctx, cancel := context.WithCancel(context.Background())
		d.captureWatches[path] = cancel
		go d.watchCapture(ctx, path)
	}
}

// captureWatchPoll is how often a capture is looked for where its file
// cannot be watched.
const captureWatchPoll = 2 * time.Second

func (d *desktop) watchCapture(ctx context.Context, path string) {
	watcher, err := mygo.WatchFiles(ctx, path, mygo.FileWatchOptions{})
	if err == nil {
		defer func() { _ = watcher.Close() }()
	}
	for {
		// Look after the watch starts, so a file gone before it is seen.
		if _, statErr := os.Stat(path); errors.Is(statErr, fs.ErrNotExist) {
			mygo.RunOnMain(func() { d.closeCaptures([]string{path}) })
			return
		}
		if err == nil {
			_, err = watcher.Next(ctx)
		} else {
			// The watch failed or stopped: look now and then instead.
			select {
			case <-time.After(captureWatchPoll):
			case <-ctx.Done():
			}
		}
		if ctx.Err() != nil {
			return
		}
	}
}

// closeCaptures takes the captures of paths out of the tray. Their files stay.
func (d *desktop) closeCaptures(paths []string) {
	var ids []string
	for _, item := range d.captures.Items() {
		if item.Path != "" && slices.Contains(paths, item.Path) {
			ids = append(ids, item.ID)
		}
	}
	if len(ids) > 0 {
		d.captures.Remove(ids...)
		d.window.Invalidate()
	}
}
