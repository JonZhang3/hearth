package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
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
}

// The desktop owns downloads across Worktree switches and keeps their history for the current launch.
func (d *desktop) chooseDownloadDestination(worktree, relativePath string, retry *downloadTask) {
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
	d.runCloseWork(func() {
		destination, err := mygo.Dialog.Save(dialog)
		var target downloadDestination
		if err == nil && destination != "" {
			target, err = resolveDownloadDestination(destination)
		}
		mygo.RunOnMain(func() {
			if err != nil {
				d.toasts.Show(u.ToastError, d.tr.DownloadsFailed(), u.ToastOptions{Description: err.Error()})
				d.window.Invalidate()
				return
			}
			if destination != "" && d.quitRequest == nil && !d.resourceRestartActive() {
				d.startDownload(worktree, relativePath, target, retry)
			}
		})
	})
}

func (v *downloadList) destinationInUse(target downloadDestination) bool {
	return slices.ContainsFunc(v.tasks, func(task *downloadTask) bool {
		return task.cancel != nil && task.target.sameFile(target)
	})
}

func (d *desktop) startDownload(worktree, relativePath string, target downloadDestination, retry *downloadTask) {
	if d.downloads.destinationInUse(target) {
		d.toasts.Show(u.ToastError, d.tr.DownloadsDestinationBusy(), u.ToastOptions{})
		d.window.Invalidate()
		return
	}
	source := d.tr.WorktreeFiles()
	if project, work := d.worktreeByID(worktree); work != nil {
		source = composerWorktreeName(*project, *work)
		if name := project.Project.Name; name != "" && name != source {
			source = name + " · " + source
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	task := &downloadTask{
		id: uuid.NewString(), worktree: worktree, source: source, relativePath: relativePath,
		target: target, cancel: cancel, progress: downloadProgress{phase: downloadConnecting},
	}
	d.downloads.tasks = slices.DeleteFunc(d.downloads.tasks, func(current *downloadTask) bool { return current == retry })
	d.downloads.tasks = slices.Insert(d.downloads.tasks, 0, task)
	d.saveDownloadHistory()
	d.window.Invalidate()

	request := d.client.RequestWithIndependentWrite
	input := c.FileRequest{WorktreeID: worktree, RelativePath: relativePath, OwnerID: "download:" + task.id, Download: true}
	go func() {
		err := transferSSHDownload(ctx, request, input, target.path, func(progress downloadProgress) {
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
		mygo.RunOnMain(func() { d.finishDownload(task, err, canceled) })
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
		task.err = err
		task.progress.phase = downloadComplete
		if err != nil {
			task.progress.phase = downloadFailed
		}
		// Finished rows are ordered by settlement time, independently of start time.
		d.downloads.tasks = slices.Insert(d.downloads.tasks, 0, task)
	}
	d.downloadsChanged()
	if d.quitRequest != nil && !d.downloads.downloading() {
		d.resumeApplicationClose()
	}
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
