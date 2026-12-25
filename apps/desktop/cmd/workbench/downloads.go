package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	"github.com/google/uuid"
)

type downloadPhase uint8

const (
	downloadConnecting downloadPhase = iota
	downloadTransferring
	downloadSaving
	downloadComplete
	downloadFailed
)

type downloadProgress struct {
	phase   downloadPhase
	written int64
	total   int64
}

type downloadTask struct {
	id, worktree, source, relativePath string
	target                             downloadDestination
	progress                           downloadProgress
	err                                error
	cancel                             context.CancelFunc
	stopping                           bool
	// browser is set for a download a browser page started.
	browser *browserDownload
	// folder is set for a download of a whole folder.
	folder bool
	// upload lists what goes to the SSH host. relativePath is then the folder
	// that takes it.
	upload []string
}

func (task *downloadTask) title() string {
	switch len(task.upload) {
	case 0:
		return path.Base(task.relativePath)
	case 1:
		return filepath.Base(task.upload[0])
	}
	return fmt.Sprintf("%s +%d", filepath.Base(task.upload[0]), len(task.upload)-1)
}

// The desktop owns downloads across Worktree switches and keeps their history for the current launch.
func (d *desktop) chooseDownloadDestination(worktree, relativePath string, folder bool, retry *downloadTask) {
	if d.quitRequest != nil || d.resourceRestartActive() {
		return
	}
	host, ok := d.chatWorktreeHost(worktree)
	if !ok || host.Kind != "ssh" {
		d.toasts.Show(u.ToastError, d.tr.DownloadsSourceUnavailable(), u.ToastOptions{})
		d.window.Invalidate()
		return
	}
	dialog := mygo.SaveDialogOptions{Parent: d.window, DefaultPath: path.Base(relativePath), Title: d.tr.SshDownload()}
	if folder {
		dialog.Title = d.tr.SshDownloadFolder()
	}
	d.runCloseWork(func() {
		var destination string
		var err error
		if folder {
			destination, err = chooseDownloadFolder(d.window, path.Base(relativePath), dialog.Title)
		} else {
			destination, err = mygo.Dialog.Save(dialog)
		}
		var target downloadDestination
		if err == nil && destination != "" {
			target, err = resolveDownloadDestination(destination)
		}
		mygo.RunOnMain(func() {
			if err != nil {
				d.toastError(d.tr.DownloadsFailed(), err, "userErrors.files")
				d.window.Invalidate()
				return
			}
			if destination != "" && d.quitRequest == nil && !d.resourceRestartActive() {
				d.startDownload(worktree, relativePath, folder, target, retry)
			}
		})
	})
}

// chooseDownloadFolder asks where a folder goes and names it there. A folder
// never replaces one, so a name that is taken gets a number.
func chooseDownloadFolder(parent *mygo.Window, name, title string) (string, error) {
	chosen, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: parent, Title: title, ButtonLabel: title, Directory: true, CreateDirectories: true})
	if err != nil || len(chosen) == 0 {
		return "", err
	}
	destination := filepath.Join(chosen[0], name)
	for number := 2; ; number++ {
		// The transfer reports whatever else is wrong with the name.
		if _, err := os.Lstat(destination); err != nil {
			return destination, nil
		}
		destination = filepath.Join(chosen[0], fmt.Sprintf("%s %d", name, number))
	}
}

func (v *downloadList) destinationInUse(target downloadDestination) bool {
	return slices.ContainsFunc(v.tasks, func(task *downloadTask) bool {
		return task.cancel != nil && task.upload == nil && task.target.sameFile(target)
	})
}

func (d *desktop) startDownload(worktree, relativePath string, folder bool, target downloadDestination, retry *downloadTask) {
	if d.downloads.destinationInUse(target) {
		d.toasts.Show(u.ToastError, d.tr.DownloadsDestinationBusy(), u.ToastOptions{})
		d.window.Invalidate()
		return
	}
	task := &downloadTask{worktree: worktree, relativePath: relativePath, target: target, folder: folder}
	d.startTransfer(task, retry, func(ctx context.Context, report func(downloadProgress)) error {
		request := d.client.RequestWithIndependentWrite
		if folder {
			return d.transferSSHFiles(ctx, c.FileTransferDownloadMethod, c.FileTransferRequest{ID: task.id, WorktreeID: worktree, RelativePath: relativePath, Destination: target.path}, report)
		}
		input := c.FileRequest{WorktreeID: worktree, RelativePath: relativePath, OwnerID: "download:" + task.id, Download: true}
		return transferSSHDownload(ctx, request, input, target.path, report)
	})
}

// chooseUpload asks which files, or which folder, go into a folder of the
// Worktree's SSH host.
func (d *desktop) chooseUpload(worktree, relativePath string, folder bool) {
	if d.quitRequest != nil || d.resourceRestartActive() {
		return
	}
	title := d.tr.SshUploadFiles()
	if folder {
		title = d.tr.SshUploadFolder()
	}
	dialog := mygo.OpenDialogOptions{Parent: d.window, Title: title, ButtonLabel: title, Directory: folder, Multiple: true}
	d.runCloseWork(func() {
		paths, err := mygo.Dialog.Open(dialog)
		mygo.RunOnMain(func() {
			if err != nil {
				d.toastError(d.tr.DownloadsUploadFailed(), err, "userErrors.files")
				d.window.Invalidate()
				return
			}
			d.startUpload(worktree, relativePath, paths, nil)
		})
	})
}

func (d *desktop) startUpload(worktree, relativePath string, paths []string, retry *downloadTask) {
	if len(paths) == 0 || d.quitRequest != nil || d.resourceRestartActive() {
		return
	}
	task := &downloadTask{worktree: worktree, relativePath: relativePath, upload: paths}
	d.startTransfer(task, retry, func(ctx context.Context, report func(downloadProgress)) error {
		return d.transferSSHFiles(ctx, c.FileTransferUploadMethod, c.FileTransferRequest{ID: task.id, WorktreeID: worktree, RelativePath: relativePath, Paths: paths}, report)
	})
}

// transferSSHFiles has the Runtime make a transfer and reports how far it is.
func (d *desktop) transferSSHFiles(ctx context.Context, method string, input c.FileTransferRequest, report func(downloadProgress)) error {
	done := make(chan error, 1)
	var final c.FileTransferProgress
	go func() { done <- d.client.RequestWithIndependentWrite(ctx, method, input, &final) }()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			if err == nil {
				report(downloadProgress{phase: downloadSaving, written: final.Total, total: final.Total})
			}
			return err
		case <-ticker.C:
			var now c.FileTransferProgress
			if err := d.client.RequestWithIndependentWrite(ctx, "fileTransfer.progress", c.FileTransferRequest{ID: input.ID}, &now); err != nil || now.Total == 0 {
				continue
			}
			progress := downloadProgress{phase: downloadTransferring, written: now.Copied, total: now.Total}
			if now.Copied == now.Total {
				progress.phase = downloadSaving
			}
			report(progress)
		}
	}
}

func (d *desktop) startTransfer(task, retry *downloadTask, transfer func(context.Context, func(downloadProgress)) error) {
	worktree := task.worktree
	source := d.tr.ViewFiles()
	if project, work := d.worktreeByID(worktree); work != nil {
		source = composerWorktreeName(*project, *work)
		if name := d.projectName(*project); name != "" && name != source {
			source = name + " · " + source
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	task.id, task.source, task.cancel, task.progress = uuid.NewString(), source, cancel, downloadProgress{phase: downloadConnecting}
	release := func() {}
	if host, ok := d.chatWorktreeHost(worktree); ok && host.ConnectionProfileID != nil {
		release = d.authorizeSSH([]string{*host.ConnectionProfileID})
	}
	d.downloads.tasks = slices.DeleteFunc(d.downloads.tasks, func(current *downloadTask) bool { return current == retry })
	d.downloads.tasks = slices.Insert(d.downloads.tasks, 0, task)
	d.saveDownloadHistory()
	d.window.Invalidate()

	go func() {
		err := transfer(ctx, func(progress downloadProgress) {
			mygo.RunOnMain(func() {
				if task.progress == progress {
					return
				}
				before := d.downloads.meter(false)
				task.progress = progress
				if d.downloads.files.open || before != d.downloads.meter(false) {
					d.window.Invalidate()
				}
			})
		})
		canceled := err != nil && ctx.Err() == context.Canceled
		cancel()
		mygo.RunOnMain(func() {
			release()
			d.finishDownload(task, err, canceled)
		})
	}()
}

func (d *desktop) stopDownload(task *downloadTask) {
	if task.cancel != nil && !task.stopping {
		task.stopping = true
		task.cancel()
	}
}

func (d *desktop) finishDownload(task *downloadTask, err error, canceled bool) {
	task.cancel = nil
	d.removeDownload(task)
	if !canceled {
		task.err = d.transferFailure(err)
		task.progress.phase = downloadComplete
		if err != nil {
			task.progress.phase = downloadFailed
		}
		if v := d.explorer.views[task.worktree]; v != nil && task.upload != nil && err == nil {
			d.loadExplorerDirectory(v, task.relativePath, true)
		}
		// Finished rows are ordered by settlement time, independently of start time.
		d.downloads.tasks = slices.Insert(d.downloads.tasks, 0, task)
	}
	d.downloadsChanged()
	if d.quitRequest != nil && !d.downloads.downloading() {
		d.resumeApplicationClose()
	}
}

// transferFailure is what the list says about a failed transfer. The history
// keeps it as text, so a name that this computer cannot store is named here.
func (d *desktop) transferFailure(err error) error {
	var failure *c.RuntimeError
	if errors.As(err, &failure) {
		name, _ := failure.Details["name"].(string)
		// The list already names the folder that was downloaded.
		if _, inside, ok := strings.Cut(name, "/"); ok {
			name = inside
		}
		switch failure.Code {
		case c.FileNameUnsupported:
			return errors.New(d.tr.DownloadsNameUnsupported(name))
		case c.FileNameTaken:
			return errors.New(d.tr.DownloadsNameTaken(name))
		}
	}
	if err == nil {
		return nil
	}
	log.Printf("Transfer: %v", err)
	return errors.New(d.tr.UserError(err, "userErrors.files"))
}

func (d *desktop) removeDownload(task *downloadTask) {
	d.downloads.tasks = slices.DeleteFunc(d.downloads.tasks, func(current *downloadTask) bool { return current == task })
}

func (d *desktop) downloadsChanged() {
	// Close a list that emptied, but keep its state: the list can be
	// building the row whose button removed its last download.
	for _, browser := range []bool{false, true} {
		if len(d.downloads.scoped(browser)) == 0 {
			d.downloads.view(browser).open = false
		}
	}
	d.saveDownloadHistory()
	if d.window != nil {
		d.window.Invalidate()
	}
}

// Quit reaches this after Browser saves and Terminal shutdown have succeeded. Keep the Runtime alive until
// the canceled transfers have discarded their temporary files and released their remote grants.
func (d *desktop) cancelDownloadsBeforeClose() bool {
	active := false
	for _, task := range d.downloads.tasks {
		if task.cancel != nil {
			active = true
			d.stopDownload(task)
		}
	}
	return active
}

func transferSSHDownload(ctx context.Context, request func(context.Context, string, any, any) error, input c.FileRequest, destination string, report func(downloadProgress)) error {
	var resource c.FilePreviewResource
	if err := request(ctx, c.FilePreviewOpenMethod, input, &resource); err != nil {
		return err
	}
	defer func() {
		// The transfer context can already be canceled. Releasing the grant must not delay quit.
		release, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = request(release, "files.preview.close", c.FileRequest{OwnerID: input.OwnerID, ResourceID: resource.ResourceID}, nil)
	}()
	if resource.Size < 0 {
		return errors.New("Invalid download size")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	out, err := os.CreateTemp(filepath.Dir(destination), ".hearth-download-*")
	if err != nil {
		return err
	}
	temporary := out.Name()
	defer func() { _ = os.Remove(temporary) }()
	defer func() { _ = out.Close() }()

	progress := downloadProgress{phase: downloadTransferring, total: resource.Size}
	report(progress)
	lastReport := time.Now()
	for progress.written < progress.total {
		if err := ctx.Err(); err != nil {
			return err
		}
		length := int(min(1024*1024, progress.total-progress.written))
		read := c.FileRequest{OwnerID: input.OwnerID, ResourceID: resource.ResourceID, Version: resource.Version, Offset: progress.written, Length: length}
		var bytes []byte
		if err := request(ctx, c.FilePreviewReadMethod, read, &bytes); err != nil {
			return err
		}
		if len(bytes) != length {
			return io.ErrUnexpectedEOF
		}
		if _, err := out.Write(bytes); err != nil {
			return err
		}
		progress.written += int64(length)
		if time.Since(lastReport) >= 125*time.Millisecond && progress.written < progress.total {
			report(progress)
			lastReport = time.Now()
		}
	}
	progress.phase = downloadSaving
	report(progress)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(temporary, destination)
}
