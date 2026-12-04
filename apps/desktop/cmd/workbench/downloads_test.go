package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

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

func TestDownloadListKeepsResultsAfterCanceledTransfer(t *testing.T) {
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	d.downloads.tasks = []*downloadTask{
		{id: "active", source: "SSH Worktree", relativePath: "large.pdf", cancel: func() {}, progress: downloadProgress{phase: downloadTransferring, total: 20, written: 10}},
		{id: "failed", source: "SSH Worktree", relativePath: "failed.png", err: errors.New("SSH connection lost"), progress: downloadProgress{phase: downloadFailed}},
		{id: "done", source: "SSH Worktree", relativePath: "finished.md", progress: downloadProgress{phase: downloadComplete}},
	}
	tester := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		n.Column(ctx).Fill().Children(func() {
			n.Box(ctx).Grow(1)
			d.workbenchStatus(ctx.Key("status"))
		})
	}, 430, 420)
	tester.SetPreferences(n.Preferences{ReduceMotion: true})
	if err := tester.Click(d.tr.DownloadsTitle() + ", 50%"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"large.pdf", "failed.png", "finished.md"} {
		if !tester.HasText(name) {
			t.Fatalf("download list omitted %s", name)
		}
	}
	active := d.downloads.tasks[0]
	if err := tester.Click(d.tr.CommonCancel()); err != nil {
		t.Fatal(err)
	}
	if !active.stopping || !tester.HasText(d.tr.DownloadsCanceling()) {
		t.Fatal("cancel should keep the running task visible while cleanup is pending")
	}
	d.finishDownload(active, context.Canceled, true)
	tester.Frame()
	if tester.HasText("large.pdf") || !tester.HasText("failed.png") || !tester.HasText("finished.md") {
		t.Fatal("settling a canceled transfer should preserve the other results")
	}
	if err := tester.Click(d.tr.DownloadsClearFinished()); err != nil {
		t.Fatal(err)
	}
	if d.downloads.open || len(d.downloads.tasks) != 0 {
		t.Fatal("clearing the finished transfers should dismiss the download list")
	}
	tester.Frame()
	if _, visible := tester.Find(d.tr.DownloadsTitle()); visible {
		t.Fatal("clearing the finished transfers should hide the bottom-bar button")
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
	d.handleApplicationClose(withPendingDraft)
	if !withPendingDraft.DefaultPrevented() || ctx.Err() != nil {
		t.Fatal("quit should resolve pending writes before canceling a download")
	}

	d.closeOperations = 0
	withPendingTerminal := &mygo.CloseEvent{}
	d.handleApplicationClose(withPendingTerminal)
	if !withPendingTerminal.DefaultPrevented() || ctx.Err() != nil {
		t.Fatal("quit should keep the download running until Terminal shutdown succeeds")
	}
	d.window = &mygo.Window{}
	d.completeTerminalShutdown(errors.New("Runtime unavailable"))
	d.window = nil
	if d.quitRequest != nil || ctx.Err() != nil || !d.downloads.meter().active {
		t.Fatal("failed Terminal shutdown should abort quit and leave the transfer running")
	}

	d.terminalShutdownStarted = true
	d.completeTerminalShutdown(nil)
	withPendingDownload := &mygo.CloseEvent{}
	d.handleApplicationClose(withPendingDownload)
	if !withPendingDownload.DefaultPrevented() || ctx.Err() != context.Canceled {
		t.Fatal("quit should cancel the download and wait for cleanup")
	}

	d.finishDownload(task, ctx.Err(), true)
	afterCleanup := &mygo.CloseEvent{}
	d.handleApplicationClose(afterCleanup)
	if afterCleanup.DefaultPrevented() {
		t.Fatal("settled download still blocked quit")
	}
}
