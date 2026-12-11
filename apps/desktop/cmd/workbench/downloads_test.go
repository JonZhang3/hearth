package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

func TestSSHDownloadsReserveDestinationUntilSettlement(t *testing.T) {
	dir := t.TempDir()
	first, err := resolveDownloadDestination(filepath.Join(dir, "Report.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	task := &downloadTask{target: first, cancel: cancel}
	d := &desktop{downloads: downloadList{tasks: []*downloadTask{task}}}
	check := func(t *testing.T, path string, want bool) {
		t.Helper()
		target, err := resolveDownloadDestination(path)
		if err != nil {
			t.Fatal(err)
		}
		if inUse := d.downloads.destinationInUse(target); inUse != want {
			t.Fatalf("destination %q occupied = %t, want %t", path, inUse, want)
		}
	}
	check(t, first.path, true)
	check(t, filepath.Join(t.TempDir(), "Report.pdf"), false)

	t.Run("filesystem case rules", func(t *testing.T) {
		probe := filepath.Join(dir, "CaseTest")
		if err := os.WriteFile(probe, nil, 0600); err != nil {
			t.Fatal(err)
		}
		_, err := os.Stat(filepath.Join(dir, "casetest"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		check(t, filepath.Join(dir, "report.pdf"), err == nil)
	})
	t.Run("aliased parent", func(t *testing.T) {
		alias := filepath.Join(t.TempDir(), "alias")
		if err := os.Symlink(dir, alias); err != nil {
			t.Skipf("cannot create a directory symlink: %v", err)
		}
		check(t, filepath.Join(alias, "Report.pdf"), true)
	})

	d.stopDownload(task)
	check(t, first.path, true)
	d.finishDownload(task, context.Canceled, true)
	check(t, first.path, false)
	if _, err := os.Stat(first.path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reserving a name must leave the selected file untouched: %v", err)
	}
}

func TestSSHDownloadReplacesDestinationOnlyAfterCompleteTransfer(t *testing.T) {
	payload := bytes.Repeat([]byte("data"), 320000)
	for _, scenario := range []string{"completed", "canceled", "canceled before saving", "interrupted"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			destination := filepath.Join(dir, "result.txt")
			original := []byte("existing local copy")
			if err := os.WriteFile(destination, original, 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			released := false
			input := c.FileRequest{WorktreeID: "ssh", RelativePath: "result.txt", OwnerID: "download:test", Download: true}
			request := func(ctx context.Context, method string, params, result any) error {
				file := params.(c.FileRequest)
				if file.OwnerID != input.OwnerID {
					t.Fatal("transfer changed preview owner")
				}
				switch method {
				case c.FilePreviewOpenMethod:
					if !file.Download || file.WorktreeID != input.WorktreeID || file.RelativePath != input.RelativePath {
						t.Fatalf("download opened the wrong remote file: %+v", file)
					}
					*result.(*c.FilePreviewResource) = c.FilePreviewResource{ResourceID: "resource", Version: "version", Size: int64(len(payload))}
				case c.FilePreviewReadMethod:
					if file.ResourceID != "resource" || file.Version != "version" {
						t.Fatalf("download read from the wrong resource: %+v", file)
					}
					if file.Offset > 0 && scenario == "canceled" {
						cancel()
						return ctx.Err()
					}
					if file.Offset > 0 && scenario == "interrupted" {
						return errors.New("SSH connection lost")
					}
					*result.(*[]byte) = payload[file.Offset : file.Offset+int64(file.Length)]
				case "files.preview.close":
					if file.ResourceID != "resource" || ctx.Err() != nil {
						t.Fatal("the download did not release the correct grant with a live context")
					}
					if _, ok := ctx.Deadline(); !ok {
						t.Fatal("remote cleanup can wait without a deadline")
					}
					released = true
				default:
					t.Fatalf("unexpected file operation %q", method)
				}
				return nil
			}
			var last downloadProgress
			err := transferSSHDownload(ctx, request, input, destination, func(progress downloadProgress) {
				if progress.written < last.written || progress.total != int64(len(payload)) {
					t.Fatalf("download reported inconsistent progress: %+v", progress)
				}
				last = progress
				if scenario == "canceled before saving" && progress.phase == downloadSaving {
					cancel()
				}
			})
			want := original
			if scenario == "completed" {
				want = payload
				if err != nil || last.phase != downloadSaving || last.written != int64(len(payload)) {
					t.Fatalf("completed transfer returned progress %+v and error %v", last, err)
				}
			} else if err == nil || ((scenario == "canceled" || scenario == "canceled before saving") && !errors.Is(err, context.Canceled)) {
				t.Fatalf("%s download returned %v", scenario, err)
			}
			data, readErr := os.ReadFile(destination)
			if readErr != nil || !bytes.Equal(data, want) {
				t.Fatalf("%s transfer left unexpected contents at the destination: %v", scenario, readErr)
			}
			entries, listErr := os.ReadDir(dir)
			if !released || listErr != nil || len(entries) != 1 {
				t.Fatalf("download leaked its grant or temporary file: released=%v entries=%v error=%v", released, entries, listErr)
			}
		})
	}
}

func TestQuitCancelsDownloadsAfterDraftsAreResolved(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := &desktop{
		terminalShutdownStarted: true,
		toasts:                  u.NewToastStore(func() {}),
		tr:                      i18n.Translator{Locale: "en"},
	}
	task := &downloadTask{cancel: cancel}
	d.downloads.tasks = []*downloadTask{task}

	d.closeOperations = 1
	withPendingDraft := &mygo.CloseEvent{}
	d.beginQuit()
	d.handleApplicationClose(withPendingDraft)
	if !withPendingDraft.DefaultPrevented() || ctx.Err() != nil {
		t.Fatal("quit should resolve pending writes before canceling a download")
	}

	d.closeOperations = 0
	withPendingTerminal := &mygo.CloseEvent{}
	d.beginQuit()
	d.handleApplicationClose(withPendingTerminal)
	if !withPendingTerminal.DefaultPrevented() || ctx.Err() != nil {
		t.Fatal("quit should keep the download running until Terminal shutdown succeeds")
	}
	d.window = &mygo.Window{}
	d.completeTerminalShutdown(errors.New("Runtime unavailable"))
	d.window = nil
	if d.quitRequest != nil || ctx.Err() != nil || !d.downloads.downloading() {
		t.Fatal("failed Terminal shutdown should abort quit and leave the transfer running")
	}

	d.terminalShutdownStarted = true
	d.completeTerminalShutdown(nil)
	withPendingDownload := &mygo.CloseEvent{}
	d.beginQuit()
	d.handleApplicationClose(withPendingDownload)
	if !withPendingDownload.DefaultPrevented() || ctx.Err() != context.Canceled {
		t.Fatal("quit should cancel the download and wait for cleanup")
	}

	d.finishDownload(task, ctx.Err(), true)
	afterCleanup := &mygo.CloseEvent{}
	d.beginQuit()
	d.handleApplicationClose(afterCleanup)
	if afterCleanup.DefaultPrevented() {
		t.Fatal("settled download still blocked quit")
	}
}

// Removing the last download from an open list must not crash the desktop,
// which would lose unsaved work. The list is still building that row.
func TestRemovingLastDownloadKeepsTheDesktopRunning(t *testing.T) {
	for _, action := range []string{"remove", "clear"} {
		for _, browser := range []bool{false, true} {
			d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
			task := &downloadTask{id: "done", relativePath: "report.pdf", progress: downloadProgress{phase: downloadComplete}}
			if browser {
				task.browser = &browserDownload{}
			}
			d.downloads = downloadList{tasks: []*downloadTask{task}}
			d.downloads.view(browser).open = true
			w := n.NewTester(func(ctx *n.Context) {
				d.theme.Apply(ctx)
				n.Row(ctx.Key("bar")).FillWidth().Height(39).Children(func() {
					n.Box(ctx).Grow(1)
					if browser {
						d.browserDownloadsButton(ctx.Key("downloads"))
					} else {
						d.downloadStatusButton(ctx.Key("downloads"))
					}
				})
			}, 520, 360)
			w.Advance(500 * time.Millisecond)
			label := d.tr.DownloadsRemove()
			if action == "clear" {
				label = d.tr.DownloadsClearFinished()
			}
			if err := w.Click(label); err != nil {
				t.Fatal(err)
			}
			w.Advance(500 * time.Millisecond)
			if len(d.downloads.tasks) != 0 || d.downloads.view(browser).open {
				t.Fatalf("%s left the emptied downloads list open", action)
			}
		}
	}
}

// Finished downloads stay listed after a restart, so the user can still find
// and open them; running ones are not presented as finished, files the user
// deleted are not offered, and a failed SSH download can still be retried.
func TestDownloadHistorySurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	saved := filepath.Join(dir, "report.pdf")
	deleted := filepath.Join(dir, "old.zip")
	for _, path := range []string{saved, deleted} {
		if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d := &desktop{downloads: downloadList{tasks: []*downloadTask{
		{relativePath: "running.bin", cancel: func() {}, browser: &browserDownload{}},
		{relativePath: "report.pdf", source: "example.com", target: downloadDestination{path: saved}, progress: downloadProgress{phase: downloadComplete, total: 4}, browser: &browserDownload{}},
		{relativePath: "old.zip", target: downloadDestination{path: deleted}, progress: downloadProgress{phase: downloadComplete, total: 4}, browser: &browserDownload{}},
		{worktree: "wt", relativePath: "logs/app.log", progress: downloadProgress{phase: downloadFailed}, err: errors.New("connection lost")},
	}}}
	path := filepath.Join(dir, "downloads.json")
	if err := writeDownloadHistory(path, d.downloadRecords()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(deleted); err != nil {
		t.Fatal(err)
	}

	records, err := readDownloadHistory(path)
	if err != nil {
		t.Fatal(err)
	}
	var restored []*downloadTask
	for _, record := range restorableDownloads(records) {
		restored = append(restored, restoredDownload(record))
	}
	if len(restored) != 2 {
		t.Fatalf("restored %d downloads, want the saved file and the failed transfer", len(restored))
	}
	report, failed := restored[0], restored[1]
	if report.target.path != saved || report.progress.phase != downloadComplete || report.browser == nil || report.source != "example.com" {
		t.Fatalf("restored completed download = %+v", report)
	}
	if failed.progress.phase != downloadFailed || failed.err == nil || failed.worktree != "wt" || failed.relativePath != "logs/app.log" || failed.browser != nil {
		t.Fatalf("restored failed download cannot be retried: %+v", failed)
	}
}
