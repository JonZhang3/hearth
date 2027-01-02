package runtime

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestSourceControlChangesMoreThanAThousandSelectedPaths(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	paths := make([]string, 0, 1_201)
	for i := range 1_201 {
		name := fmt.Sprintf("%04d.txt", i)
		if i%4 == 0 {
			name = strings.Repeat("字", 45) + " " + name
		}
		write(name, "selected\n")
		paths = append(paths, name)
	}
	write("outside.txt", "outside the selection\n")
	for _, action := range []string{"stage", "unstage"} {
		if err := mutateSource(ctx, root, "git.change", c.SourceControlRequest{Action: action, Paths: paths}); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		staged := strings.Split(strings.TrimSuffix(git("diff", "--cached", "--name-only", "-z"), "\x00"), "\x00")
		if action == "stage" && (len(staged) != len(paths) || slices.Contains(staged, "outside.txt")) {
			t.Fatalf("staged %d paths, or included an unselected path", len(staged))
		}
		if action == "unstage" && !slices.Equal(staged, []string{""}) {
			t.Fatalf("selected files remained staged")
		}
	}
	// Mix an unstaged tracked edit into the same confirmed discard.
	write("tracked.txt", "working copy\n")
	in := c.SourceControlRequest{Action: "discard", DiscardTargets: []c.ExplorerGitDecoration{
		{Path: "tracked.txt", Area: "unstaged", Status: "modified"},
	}}
	for _, path := range paths {
		in.DiscardTargets = append(in.DiscardTargets, c.ExplorerGitDecoration{Path: path, Area: "untracked", Status: "added"})
	}
	last := paths[len(paths)-1]
	git("add", "--", last)
	if err := mutateSource(ctx, root, "git.change", in); err != errSourceDiscardStale {
		t.Fatalf("stale path at the end of the selection: %v", err)
	}
	if data, err := root.ReadFile("tracked.txt"); err != nil || string(data) != "working copy\n" {
		t.Fatalf("stale selection changed the working copy: %q, %v", data, err)
	}
	if _, err := root.Lstat(paths[0]); err != nil {
		t.Fatalf("stale selection removed an earlier file: %v", err)
	}
	git("restore", "--staged", "--", last)
	if err := mutateSource(ctx, root, "git.change", in); err != nil {
		t.Fatal(err)
	}
	if got := git("status", "--porcelain"); got != "?? outside.txt\n" {
		t.Fatalf("discard did not preserve the exact selection scope: %q", got)
	}
}

func TestSourceControlReportsPartialStageAndStopsLaterBatches(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	var paths []string
	for i := range 760 {
		name := fmt.Sprintf("%s%04d.txt", strings.Repeat("a", 150), i)
		paths = append(paths, name)
		if i != 300 {
			write(name, "fixture\n")
		}
	}
	err := mutateSource(ctx, root, "git.change", c.SourceControlRequest{Action: "stage", Paths: paths})
	var outcome *c.RuntimeError
	if !errors.As(err, &outcome) || outcome.Code != "GIT_CHANGE_PARTIAL" {
		t.Fatalf("expected partial result after Git rejected a missing path: %v", err)
	}
	if git("ls-files", "--", paths[0]) == "" || git("ls-files", "--", paths[len(paths)-1]) != "" {
		t.Fatal("earlier changes must remain staged and later batches must not run")
	}
}

func sourceTestRepo(t *testing.T) (context.Context, *os.Root, func(...string) string, func(string, string)) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	git := func(args ...string) string {
		t.Helper()
		out, err := sourceGit(ctx, dir, args...)
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return out
	}
	write := func(path, data string) {
		t.Helper()
		if err := root.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-b", "main")
	git("config", "user.name", "Hearth Test")
	git("config", "user.email", "hearth@example.invalid")
	// Git for Windows converts line endings and refuses long paths by default.
	git("config", "core.autocrlf", "false")
	git("config", "core.longpaths", "true")
	write("tracked.txt", "first\nsecond\n")
	git("add", "--", "tracked.txt")
	git("commit", "-m", "initial")
	return ctx, root, git, write
}

// A recovery action must resolve only the operation Git reports and keep the
// user's staged resolution when continuing, or restore the original worktree.
func TestSourceControlRecoversAllSupportedConflicts(t *testing.T) {
	t.Parallel()
	for _, operation := range []string{"merge", "rebase", "cherry-pick", "revert"} {
		for _, action := range []string{"continue", "abort"} {
			t.Run(operation+"/"+action, func(t *testing.T) {
				ctx, root, git, write := sourceTestRepo(t)
				git("switch", "-c", "side")
				write("tracked.txt", "side\nsecond\n")
				git("commit", "-am", "side edit")
				git("switch", "main")
				write("tracked.txt", "main\nsecond\n")
				git("commit", "-am", "main edit")
				before := strings.TrimSpace(git("rev-parse", "HEAD"))
				args := []string{operation, "side"}
				if operation == "merge" || operation == "revert" {
					args = []string{operation, "--no-edit", "side"}
				}
				if _, err := sourceGit(ctx, root.Name(), args...); err == nil || sourceOperation(ctx, root.Name()) != operation {
					t.Fatalf("expected an active %s conflict, err %v", operation, err)
				}
				wanted := "main\nsecond\n"
				if action == "continue" {
					wanted = "resolved\nsecond\n"
					write("tracked.txt", wanted)
					git("add", "--", "tracked.txt")
				}
				if err := mutateSource(ctx, root, "git.recover", c.SourceControlRequest{Operation: operation, Action: action}); err != nil {
					t.Fatal(err)
				}
				got, err := root.ReadFile("tracked.txt")
				if err != nil || string(got) != wanted || sourceOperation(ctx, root.Name()) != "none" || git("status", "--porcelain") != "" {
					t.Fatalf("recovery did not finish cleanly with the expected content: %q, %v", got, err)
				}
				if action == "abort" && strings.TrimSpace(git("rev-parse", "HEAD")) != before {
					t.Fatal("aborting did not restore the original HEAD")
				}
			})
		}
	}
}

func TestSourceControlKeepsIndexWhenDiscardingWorkingChanges(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	write("tracked.txt", "staged\nsecond\n")
	git("add", "--", "tracked.txt")
	write("tracked.txt", "staged\nworking\n")
	status, err := readSourceStatus(ctx, root.Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, area := range []string{"staged", "unstaged"} {
		if !slices.ContainsFunc(status.Entries, func(row c.SourceControlChange) bool { return row.Path == "tracked.txt" && row.Area == area }) {
			t.Fatalf("missing %s version: %#v", area, status.Entries)
		}
	}
	staged, err := readSourceDiff(ctx, root, c.GitDiffSource{Kind: "status", Area: "staged", Path: "tracked.txt"})
	if err != nil || staged.Original != "first\nsecond\n" || staged.Modified != "staged\nsecond\n" {
		t.Fatalf("staged diff: %#v, %v", staged, err)
	}
	working, err := readSourceDiff(ctx, root, c.GitDiffSource{Kind: "status", Area: "unstaged", Path: "tracked.txt"})
	if err != nil || working.Original != staged.Modified || working.Modified != "staged\nworking\n" {
		t.Fatalf("working diff: %#v, %v", working, err)
	}
	in := c.SourceControlRequest{Action: "discard", Area: "untracked", Paths: []string{"tracked.txt"}}
	if err := mutateSource(ctx, root, "git.change", in); err == nil {
		t.Fatal("untracked discard removed a tracked file")
	}
	in.Area = "unstaged"
	if err := mutateSource(ctx, root, "git.change", in); err != nil {
		t.Fatal(err)
	}
	out, err := root.ReadFile("tracked.txt")
	if err != nil || string(out) != staged.Modified || git("show", ":tracked.txt") != staged.Modified {
		t.Fatalf("discard failed to preserve staged content: %q, %v", out, err)
	}
}

func TestSourceControlRejectsDiscardWhenAConfirmedPathChangesArea(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	write("tracked.txt", "keep this worktree edit\n")
	write("new.txt", "keep this addition\n")
	status, err := readSourceStatus(ctx, root.Name())
	if err != nil {
		t.Fatal(err)
	}
	in := c.SourceControlRequest{Action: "discard"}
	for _, entry := range status.Entries {
		in.DiscardTargets = append(in.DiscardTargets, entry.ExplorerGitDecoration)
	}
	git("add", "-N", "--", "new.txt")
	if err := mutateSource(ctx, root, "git.change", in); err != errSourceDiscardStale {
		t.Fatalf("discard after a path moved returned %v, want stale", err)
	}
	for path, want := range map[string]string{"tracked.txt": "keep this worktree edit\n", "new.txt": "keep this addition\n"} {
		if content, err := root.ReadFile(path); err != nil || string(content) != want {
			t.Fatalf("%s changed after stale confirmation: %q, %v", path, content, err)
		}
	}
}

func TestSourceControlDiscardsUnstagedRenameAndKeepsStagedContent(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	write("tracked.txt", "staged contents\n")
	write("other.txt", "other staged file\n")
	git("add", "--", "tracked.txt", "other.txt")
	if err := root.Rename("tracked.txt", "renamed.txt"); err != nil {
		t.Fatal(err)
	}
	git("add", "-N", "--", "renamed.txt")
	status, err := readSourceStatus(ctx, root.Name())
	if err != nil {
		t.Fatal(err)
	}
	rename := c.ExplorerGitDecoration{Area: "unstaged", Status: "renamed", Path: "renamed.txt", PreviousPath: "tracked.txt"}
	if !slices.ContainsFunc(status.Entries, func(entry c.SourceControlChange) bool { return entry.ExplorerGitDecoration == rename }) {
		t.Fatalf("fixture has no unstaged rename: %+v", status.Entries)
	}
	if err := mutateSource(ctx, root, "git.change", c.SourceControlRequest{Action: "discard", DiscardTargets: []c.ExplorerGitDecoration{rename}}); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Lstat("renamed.txt"); !os.IsNotExist(err) {
		t.Fatalf("renamed destination is still present: %v", err)
	}
	if out := git("ls-files", "--", "renamed.txt"); out != "" {
		t.Fatalf("intent-to-add entry survived: %q", out)
	}
	if data, err := root.ReadFile("tracked.txt"); err != nil || string(data) != "staged contents\n" {
		t.Fatalf("could not restore the staged contents: %q, %v", data, err)
	}
	if got := git("show", ":tracked.txt"); got != "staged contents\n" {
		t.Fatalf("discard changed the staged source: %q", got)
	}
	if got := git("show", ":other.txt"); got != "other staged file\n" {
		t.Fatalf("discard changed unrelated staged content: %q", got)
	}
}

func TestSourceControlCollectionPatchAppliesBothLayersAndUntracked(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	write("tracked.txt", "staged\nsecond\n")
	git("add", "--", "tracked.txt")
	write("tracked.txt", "staged\nworking\n")
	write("[literal].txt", "new\n")
	apply := func(dir, collection string) {
		t.Helper()
		export, err := exportSourcePatch(ctx, root, c.SourceControlRequest{Collection: collection})
		if err != nil || export.State != "ready" {
			t.Fatalf("export: %#v, %v", export, err)
		}
		patch := filepath.Join(t.TempDir(), "export.patch")
		if err := os.WriteFile(patch, []byte(export.Patch), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := sourceGit(ctx, dir, "apply", "--", patch); err != nil {
			t.Fatalf("apply %s: %v\n%s", collection, err, export.Patch)
		}
	}
	// The staged and the unstaged patch together make the same change as the whole one.
	for _, collections := range [][]string{{"uncommitted"}, {"staged", "unstaged"}} {
		clone := filepath.Join(t.TempDir(), "clone")
		git("clone", "-c", "core.autocrlf=false", "--", root.Name(), clone)
		for _, collection := range collections {
			apply(clone, collection)
		}
		for name, want := range map[string]string{"tracked.txt": "staged\nworking\n", "[literal].txt": "new\n"} {
			got, err := os.ReadFile(filepath.Join(clone, name))
			if err != nil || string(got) != want {
				t.Fatalf("%v: %s = %q (%v)", collections, name, got, err)
			}
		}
	}
	write("oversized.txt", strings.Repeat("a payload line\n", 450000))
	export, err := exportSourcePatch(ctx, root, c.SourceControlRequest{Collection: "uncommitted"})
	if err != nil || export.State != "unavailable" || export.Reason != "tooLarge" || export.Patch != "" {
		t.Fatalf("oversized export must explain the limit without returning a partial patch: %s %s (%v)", export.State, export.Reason, err)
	}
}

func TestSavedCommittedDiffShowsItsWholeGroup(t *testing.T) {
	t.Parallel()
	const saved = `{"id":"tab","kind":"git-diff","title":"a.txt","status":"ready","createdAt":"2026-12-01T00:00:00Z","worktreeId":"worktree","source":{"kind":"committed","target":"refs/remotes/origin/main","path":"a.txt"}}`
	tab, err := c.ParseGitDiffTab([]byte(saved))
	if err != nil || tab.Collection == nil || *tab.Collection != "committed" {
		t.Fatalf("tab = %+v, %v", tab, err)
	}
}

func TestSourceHistoryLeavesOutTheCommitsOfTheTarget(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	git("branch", "target")
	var want []string
	for _, text := range []string{"one\n", "two\n"} {
		write("tracked.txt", text)
		git("commit", "-am", "change")
		want = append([]string{strings.TrimSpace(git("rev-parse", "HEAD"))}, want...)
	}
	history, err := sourceHistory(ctx, root.Name(), c.SourceControlRequest{Target: "refs/heads/target"})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, commit := range history.Items {
		got = append(got, commit.ID)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("commits = %v, want %v", got, want)
	}
}

func TestSourceControlPushToRejectsStaleSourceAndPreservesTracking(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	remote := filepath.Join(t.TempDir(), "remote.git")
	git("init", "--bare", remote)
	run := func(in c.SourceControlRequest) {
		t.Helper()
		if _, err := mutateSourceRemote(ctx, root.Name(), in); err != nil {
			t.Fatal(err)
		}
	}
	run(c.SourceControlRequest{Action: "add", Remote: "origin", URL: remote})
	run(c.SourceControlRequest{Action: "publish", Remote: "origin"})
	initial := strings.TrimSpace(git("rev-parse", "HEAD"))
	write("tracked.txt", "new commit\n")
	git("commit", "-am", "next")
	current := strings.TrimSpace(git("rev-parse", "HEAD"))
	in := c.SourceControlRequest{Action: "push-to", Remote: "origin", Branch: "review/test", ExpectedSource: &c.SourceControlPushSource{Branch: "main", Head: initial}}
	if _, err := mutateSourceRemote(ctx, root.Name(), in); err == nil {
		t.Fatal("pushed after the source branch moved")
	}
	if got := git("ls-remote", "origin", "refs/heads/review/test"); got != "" {
		t.Fatalf("remote ref unexpectedly exists: %s", got)
	}
	in.ExpectedSource.Head = current
	run(in)
	if got := git("ls-remote", "origin", "refs/heads/review/test"); !strings.HasPrefix(got, current+"\t") {
		t.Fatalf("pushed wrong commit: %s", got)
	}
	if got := strings.TrimSpace(git("rev-parse", "--abbrev-ref", "@{upstream}")); got != "origin/main" {
		t.Fatalf("push-to silently changed upstream: %s", got)
	}
	run(c.SourceControlRequest{Action: "edit", Remote: "origin", URL: remote})
	run(c.SourceControlRequest{Action: "rename", Remote: "origin", NewName: "review"})
	if got := strings.TrimSpace(git("rev-parse", "--abbrev-ref", "@{upstream}")); got != "review/main" {
		t.Fatalf("renaming remote lost upstream: %s", got)
	}
}

// A repository deleted on its host must not read as a broken Git operation or
// as a wrong password, and failing to reach it must not drop the remote.
func TestSourceControlTellsAMissingRemoteFromARefusedOne(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("NO_PROXY", "127.0.0.1")
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/deleted"):
			http.Error(w, "Repository not found.", http.StatusNotFound)
		case strings.HasPrefix(r.URL.Path, "/private"):
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(http.StatusUnauthorized)
		default:
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer host.Close()
	for name, tc := range map[string]struct{ url, code string }{
		"deleted on the host": {host.URL + "/deleted.git", "GIT_REMOTE_NOT_FOUND"},
		"deleted folder":      {filepath.Join(t.TempDir(), "deleted.git"), "GIT_REMOTE_NOT_FOUND"},
		"sign-in required":    {host.URL + "/private.git", "GIT_AUTHENTICATION_FAILED"},
		"access refused":      {host.URL + "/refused.git", "GIT_AUTHENTICATION_FAILED"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, root, git, _ := sourceTestRepo(t)
			git("remote", "add", "origin", tc.url)
			for _, in := range []c.SourceControlRequest{{Action: "fetch"}, {Action: "push", Remote: "origin", Branch: "main"}} {
				_, err := mutateSourceRemote(ctx, root.Name(), in)
				var failure *c.RuntimeError
				if !errors.As(err, &failure) || failure.Code != tc.code {
					t.Errorf("%s = %v, want %s", in.Action, err, tc.code)
				}
			}
			if got := strings.TrimSpace(git("remote")); got != "origin" {
				t.Errorf("remotes = %q after the failure", got)
			}
		})
	}
}

func TestSourceControlDivergentPullRespectsStrategyAndSyncPushesAfterPull(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, tc := range []struct {
		name, action string
		rebase       bool
	}{
		{name: "pull falls back to merge", action: "pull"},
		{name: "sync pushes merged commits", action: "sync"},
		{name: "fast-forward leaves divergent history intact", action: "fast-forward"},
		{name: "pull preserves configured rebase", action: "pull", rebase: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, root, git, write := sourceTestRepo(t)
			remote := filepath.Join(t.TempDir(), "remote.git")
			git("init", "--bare", remote)
			git("remote", "add", "origin", remote)
			git("push", "-u", "origin", "main")
			git("switch", "-c", "remote-change")
			write("remote.txt", "remote\n")
			git("add", "remote.txt")
			git("commit", "-m", "remote change")
			remoteHead := strings.TrimSpace(git("rev-parse", "HEAD"))
			git("push", "origin", "HEAD:refs/heads/main")
			git("switch", "main")
			write("local.txt", "local\n")
			git("add", "local.txt")
			git("commit", "-m", "local change")
			localHead := strings.TrimSpace(git("rev-parse", "HEAD"))
			if tc.rebase {
				git("config", "pull.rebase", "true")
			}
			_, err := mutateSourceRemote(ctx, root.Name(), c.SourceControlRequest{Action: tc.action})
			if tc.action == "fast-forward" {
				if err == nil || strings.TrimSpace(git("rev-parse", "HEAD")) != localHead {
					t.Fatalf("fast-forward changed divergent local history, err = %v", err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				parents := strings.Fields(git("show", "-s", "--format=%P", "HEAD"))
				want := []string{localHead, remoteHead}
				if tc.rebase {
					want = []string{remoteHead}
				}
				if !slices.Equal(parents, want) {
					t.Fatalf("parents = %v, want %v", parents, want)
				}
			}
			wantRemote := remoteHead
			if tc.action == "sync" {
				wantRemote = strings.TrimSpace(git("rev-parse", "HEAD"))
			}
			if got := strings.Fields(git("ls-remote", "origin", "refs/heads/main")); len(got) != 2 || got[0] != wantRemote {
				t.Fatalf("remote ref = %v, want %s", got, wantRemote)
			}
		})
	}
}

func TestSourceCommitGenerationInputTracksDraftedPatch(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	read := func() sourceCommitInput {
		t.Helper()
		input, err := readSourceCommitInput(func(_ string, request c.SourceControlRequest, out any) error {
			switch value := out.(type) {
			case *c.SourceControlStatus:
				status, err := readSourceStatus(ctx, root.Name())
				*value = status
				return err
			case *c.SourceControlPatch:
				patch, err := exportSourcePatch(ctx, root, request)
				*value = patch
				return err
			default:
				t.Fatalf("unexpected Git response: %T", out)
				return nil
			}
		}, "test", "auto")
		if err != nil {
			t.Fatal(err)
		}
		return input
	}
	write("tracked.txt", "first change\n")
	git("add", "tracked.txt")
	initial := read()
	write("tracked.txt", "second change\n")
	if got := read(); got != initial {
		t.Fatal("unstaged edit invalidated a message based on the index")
	}
	git("add", "tracked.txt")
	if got := read(); got == initial || got.summary != initial.summary {
		t.Fatal("replacing staged content must invalidate generation even when the file summary stays identical")
	}
}

func TestSourceControlMergeConflictOnlyAbortsTheActiveOperation(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	git("switch", "-c", "side")
	write("tracked.txt", "side\n")
	git("commit", "-am", "side")
	git("switch", "main")
	write("tracked.txt", "main\n")
	git("commit", "-am", "main")
	head := git("rev-parse", "HEAD")
	if err := mutateSource(ctx, root, "git.branch", c.SourceControlRequest{Action: "merge", Branch: "side"}); err == nil {
		t.Fatal("expected merge conflict")
	}
	status, err := readSourceStatus(ctx, root.Name())
	if err != nil || status.Operation != "merge" {
		t.Fatalf("merge was not reported: %#v, %v", status, err)
	}
	if err := mutateSource(ctx, root, "git.recover", c.SourceControlRequest{Action: "abort", Operation: "rebase"}); err == nil {
		t.Fatal("wrong operation accepted")
	}
	if err := mutateSource(ctx, root, "git.recover", c.SourceControlRequest{Action: "abort", Operation: "merge"}); err != nil {
		t.Fatal(err)
	}
	data, err := root.ReadFile("tracked.txt")
	if err != nil || string(data) != "main\n" || git("rev-parse", "HEAD") != head {
		t.Fatalf("abort lost pre-merge work: %q, %v", data, err)
	}
}

func TestSourceTurnStorageReopensSnapshotsWithoutReadingTheWorktree(t *testing.T) {
	t.Parallel()
	ctx, _, git, write := sourceTestRepo(t)
	write("tracked.txt", "pre-existing draft\n")
	git("add", "--", "tracked.txt")
	write("tracked.txt", "pre-existing draft\nturn edit\n")
	files := turnPatchFiles(git("diff", "--", "tracked.txt"))
	if len(files) != 1 {
		t.Fatalf("missing turn patch: %#v", files)
	}
	path := filepath.Join(t.TempDir(), "hearth.sqlite")
	storage, err := OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	seedSQLiteWorktrees(t, storage, "worktree")
	seedSQLiteThread(t, storage, "worktree", "thread", nil)
	evidence, err := prepareTurnEvidence(files)
	if err != nil {
		t.Fatal(err)
	}
	if err = storage.mutateChat("thread", func(_ *c.ChatThread, write *chatWrite) error {
		write.EvidenceTurnID, write.Evidence = "turn", evidence
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = storage.Close(); err != nil {
		t.Fatal(err)
	}
	write("tracked.txt", "present-day contents\n")
	storage, err = OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = storage.Close() }()
	src := c.GitDiffSource{ThreadID: "thread", TurnID: new("turn"), Path: "tracked.txt"}
	got, found, err := storage.readStoredTurnEvidence(ctx, "worktree", src, false)
	if err != nil || !found || len(got) != 1 || got[0].Patch != files[0].Patch {
		t.Fatalf("reopened evidence: %#v, %v, %v", got, found, err)
	}
	if _, found, err = storage.readStoredTurnEvidence(ctx, "other worktree", src, false); err != nil || found {
		t.Fatalf("evidence escaped Worktree ownership: %v, %v", found, err)
	}
	sqliteExec(t, storage, `UPDATE chat_turn_evidence_blobs SET bytes=x'00'`)
	if _, _, err = storage.readStoredTurnEvidence(ctx, "worktree", src, false); err == nil {
		t.Fatal("corrupt Diff bytes were returned as historical evidence")
	}

}

// A small net-patch update must keep unchanged large-file evidence readable
// without rewriting it inside the Chat transaction.
func TestSourceTurnEvidencePreservesUnchangedAndSharedBlobs(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, store, "worktree")
	seedSQLiteThread(t, store, "worktree", "thread", nil)
	seedSQLiteThread(t, store, "worktree", "other", nil)
	stable := c.SourceControlDiff{Path: "stable.txt", State: "text", Modified: strings.Repeat("unchanged\n", 2048)}
	changed := c.SourceControlDiff{Path: "changed.txt", State: "text", Modified: "previous"}
	removed := c.SourceControlDiff{Path: "removed.txt", State: "text", Modified: "removed"}
	save := func(thread string, files ...c.SourceControlDiff) {
		t.Helper()
		evidence, err := prepareTurnEvidence(files)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.mutateChat(thread, func(_ *c.ChatThread, write *chatWrite) error {
			write.EvidenceTurnID, write.Evidence = "turn", evidence
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	save("thread", stable, changed, removed)
	save("other", changed)
	sqliteExec(t, store, `CREATE TEMP TRIGGER preserve_stable_evidence BEFORE DELETE ON chat_turn_evidence
		WHEN OLD.path='stable.txt' BEGIN SELECT RAISE(ABORT,'unchanged evidence was removed'); END;
		CREATE TEMP TRIGGER preserve_stable_update BEFORE UPDATE ON chat_turn_evidence
		WHEN OLD.path='stable.txt' BEGIN SELECT RAISE(ABORT,'unchanged evidence was overwritten'); END`)
	updated := changed
	updated.Modified = "updated"
	save("thread", stable, updated)
	for _, want := range []struct {
		thread string
		file   c.SourceControlDiff
	}{{"thread", stable}, {"thread", updated}, {"other", changed}} {
		src := c.GitDiffSource{ThreadID: want.thread, TurnID: new("turn"), Path: want.file.Path}
		files, found, err := store.readStoredTurnEvidence(ctx, "worktree", src, false)
		if err != nil || !found || len(files) != 1 || files[0].Modified != want.file.Modified {
			t.Fatalf("Diff body at %s/%s became unavailable: %v", want.thread, want.file.Path, err)
		}
	}
	src := c.GitDiffSource{ThreadID: "thread", TurnID: new("turn"), Path: removed.Path}
	if files, _, err := store.readStoredTurnEvidence(ctx, "worktree", src, false); err != nil || len(files) != 0 {
		t.Fatalf("removed path remained in the latest evidence: %v, %v", files, err)
	}
	save("other", updated)
	if count := sqliteCount(t, store, `SELECT count(*) FROM chat_turn_evidence_blobs
		WHERE NOT EXISTS(SELECT 1 FROM chat_turn_evidence WHERE chat_turn_evidence.hash=chat_turn_evidence_blobs.hash)`); count != 0 {
		t.Fatal("removed evidence left unreferenced bodies on disk")
	}
}

// A long Chat must not store the content of every turn: only the latest turn that changed
// files can be opened, and those before it keep their files and line counts. This holds for
// turns that ran here and for those of an imported session.
func TestOnlyTheLatestTurnKeepsItsDiffs(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, store, "worktree")
	diffs := func(turn string) []c.SourceControlDiff {
		return []c.SourceControlDiff{
			{Path: "a.txt", State: "text", Modified: turn, Additions: new(3), Deletions: new(1)},
			{Path: "b.txt", State: "patch", Patch: turn, PreviousPath: "old.txt", Additions: new(2), Deletions: new(0)},
		}
	}
	// The change of one file is not known, so the turn shows none and ends no Diff. Its
	// files stay known for the agent that goes on with the Chat.
	unknown := []c.SourceControlDiff{{Path: "a.txt", State: "text", Modified: "x", Additions: new(1), Deletions: new(0)}, {Path: "unknown.txt", State: "missing"}}
	const imported = "6a2f4d0e-6f0b-4c39-9a53-0f6f7c1c2b11"
	for _, thread := range []string{"live", imported} {
		seedSQLiteThread(t, store, "worktree", thread, nil)
		if thread == imported {
			sqliteExec(t, store, `INSERT INTO provider_history_imports(provider_instance_id,provider_account_id,native_session_id,thread_id,synchronized_at,native_updated_at)
				VALUES('claude','','session',?,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`, thread)
			history := historyTranscript{turnDiffs: map[string][]c.SourceControlDiff{}}
			for _, turn := range []string{"first", "second", "third"} {
				history.turnDiffs[turn] = diffs(turn)
				history.activity("tool", "turn-diff:"+turn, turn, chatNow(), "done", map[string]any{})
				history.activities[len(history.activities)-1].EventType = c.ChatTurnDiffUpdated
			}
			history.turnDiffs["unknown"] = unknown
			history.activity("tool", "turn-diff:unknown", "unknown", chatNow(), "done", map[string]any{"fileCount": 2})
			history.activities[len(history.activities)-1].EventType = c.ChatTurnDiffUpdated
			// Reading the session again must not change the result.
			for range 2 {
				if err := store.transaction(func() error {
					return store.writeHistoryProjectionsLocked(ctx, historyBinding{threadID: thread, id: "session", instance: "claude"}, history)
				}); err != nil {
					t.Fatal(err)
				}
			}
		} else {
			// A turn without changes comes last and must not end the Diffs before it.
			for _, turn := range []string{"first", "second", "third", "unchanged", "unknown"} {
				var files []c.SourceControlDiff
				if turn == "unknown" {
					files = unknown
				} else if turn != "unchanged" {
					files = diffs(turn)
				}
				evidence, err := prepareTurnEvidence(files)
				if err != nil {
					t.Fatal(err)
				}
				if err := store.mutateChat(thread, func(_ *c.ChatThread, write *chatWrite) error {
					write.EvidenceTurnID, write.Evidence = turn, evidence
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
		}
		for _, turn := range []string{"first", "second", "third"} {
			src := c.GitDiffSource{ThreadID: thread, TurnID: &turn}
			files, _, err := store.readStoredTurnEvidence(ctx, "worktree", src, true)
			if err != nil || len(files) != 2 || *files[0].Additions != 3 || *files[0].Deletions != 1 || files[1].PreviousPath != "old.txt" {
				t.Fatalf("%s: the summary of the %s turn is incomplete: %+v, %v", thread, turn, files, err)
			}
			src.Path = "a.txt"
			opened, _, err := store.readStoredTurnEvidence(ctx, "worktree", src, false)
			if err != nil || len(opened) != 1 || opened[0].Path != src.Path || opened[0].State != files[0].State {
				t.Fatalf("%s: the %s turn opens as %+v, %v", thread, turn, opened, err)
			}
			if latest := turn == "third"; latest != (opened[0].Modified == turn) || !latest && (files[0].State != c.SourceControlDiffExpired || files[1].State != c.SourceControlDiffExpired) {
				t.Fatalf("%s: the %s turn holds %+v", thread, turn, opened)
			}
		}
		service := &SourceControlService{files: &FileService{storage: store}}
		summaries, err := service.readTurnSummaries(ctx, c.SourceControlRequest{WorktreeID: "worktree", ThreadID: thread, TurnIDs: []string{"third", "unknown"}})
		if err != nil || summaries[0].State != "ready" || len(summaries[0].Files) != 2 || summaries[1].State == "ready" || len(summaries[1].Files) != 0 {
			t.Fatalf("%s: wrong turns are shown: %+v, %v", thread, summaries, err)
		}
	}
	if turn, err := store.latestChangedTurn(ctx, imported); err != nil || turn != "third" {
		t.Fatalf("the latest turn that changed files is %q, %v", turn, err)
	}
	// Both Chats share the contents of the third turn, the unknown file and the expired
	// files. Only the live Chat's last turn keeps its known file, as a later one drops it.
	if count := sqliteCount(t, store, "SELECT count(*) FROM chat_turn_evidence_blobs"); count != 5 {
		t.Fatalf("%d bodies are stored", count)
	}
}

func TestSourceControlCreatesAndSwitchesBranchWithoutLosingWork(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	base := strings.TrimSpace(git("rev-parse", "HEAD"))
	git("branch", "base")
	write("tracked.txt", "committed change\n")
	git("commit", "-am", "update main")
	tip := strings.TrimSpace(git("rev-parse", "HEAD"))
	create := func(branch, start string) error {
		return mutateSource(ctx, root, "git.branch", c.SourceControlRequest{Action: "create", Branch: branch, StartPoint: start})
	}
	if err := create("from-head", "HEAD"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(git("symbolic-ref", "--short", "HEAD")); len(got) != 1 || got[0] != "from-head" {
		t.Fatalf("HEAD did not switch to the new branch: %v", got)
	}
	if got := strings.TrimSpace(git("rev-parse", "HEAD")); got != tip {
		t.Fatalf("branch from HEAD points to %s, want %s", got, tip)
	}
	write("tracked.txt", "uncommitted change\n")
	if err := create("from-base", "refs/heads/base"); err == nil {
		t.Fatal("checkout should reject overwriting the working tree")
	}
	if got := git("branch", "--list", "from-base"); got != "" {
		t.Fatalf("failed checkout left a branch behind: %s", got)
	}
	if content, err := root.ReadFile("tracked.txt"); err != nil || string(content) != "uncommitted change\n" {
		t.Fatalf("failed checkout changed the working tree: %q, %v", content, err)
	}
	if got := strings.TrimSpace(git("symbolic-ref", "--short", "HEAD")); got != "from-head" {
		t.Fatalf("failed checkout moved HEAD: %s", got)
	}
	write("tracked.txt", "committed change\n")
	if err := create("from-base", "refs/heads/base"); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(git("symbolic-ref", "--short", "HEAD")); got != "from-base" {
		t.Fatalf("HEAD did not switch to the selected branch: %s", got)
	}
	if got := strings.TrimSpace(git("rev-parse", "HEAD")); got != base {
		t.Fatalf("branch from selected ref points to %s, want %s", got, base)
	}
}

func TestSourceControlBranchOccupancyProtectsTheOtherWorktree(t *testing.T) {
	t.Parallel()
	ctx, root, git, _ := sourceTestRepo(t)
	other := filepath.Join(t.TempDir(), "linked")
	git("worktree", "add", "-b", "linked", other)
	if err := mutateSource(ctx, root, "git.branch", c.SourceControlRequest{Action: "switch", Branch: "linked"}); err == nil {
		t.Fatal("switched to a branch already owned by another worktree")
	}
	if got := strings.TrimSpace(git("branch", "--show-current")); got != "main" {
		t.Fatalf("switch changed the current branch: %q", got)
	}
}

func TestSourceControlTrackingCheckoutPreservesExistingBranchOwnership(t *testing.T) {
	t.Parallel()
	ctx, root, git, _ := sourceTestRepo(t)
	git("remote", "add", "origin", ".")
	git("fetch", "origin", "main:refs/remotes/origin/topic")
	git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/topic")
	checkout := func(branch, upstream string) error {
		return mutateSource(ctx, root, "git.branch", c.SourceControlRequest{
			Action: "checkout-tracking", Branch: branch, Upstream: upstream,
		})
	}
	if err := checkout("topic", "refs/remotes/origin/HEAD"); err == nil {
		t.Fatal("symbolic remote HEAD was accepted as a tracking branch")
	}
	if err := checkout("topic", "refs/remotes/origin/topic"); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(git("for-each-ref", "--format=%(upstream)", "refs/heads/topic")); got != "refs/remotes/origin/topic" {
		t.Fatalf("checkout set the wrong upstream: %q", got)
	}
	git("switch", "main")
	if err := checkout("main", "refs/remotes/origin/topic"); err == nil {
		t.Fatal("checkout reused a local branch with a different upstream")
	}
	if err := checkout("topic", "refs/remotes/origin/topic"); err != nil {
		t.Fatalf("checkout could not reuse a local branch tracking the same ref: %v", err)
	}
	git("switch", "main")
	git("worktree", "add", filepath.Join(t.TempDir(), "linked"), "topic")
	if err := checkout("topic", "refs/remotes/origin/topic"); err == nil {
		t.Fatal("checkout switched to a branch owned by another worktree")
	}
	if got := strings.TrimSpace(git("branch", "--show-current")); got != "main" {
		t.Fatalf("failed checkout changed the current branch to %q", got)
	}
}

func TestSourceControlBinaryExportKeepsBinaryPatch(t *testing.T) {
	t.Parallel()
	ctx, root, _, write := sourceTestRepo(t)
	write("binary.dat", "binary\x00data")
	binary, err := exportSourcePatch(ctx, root, c.SourceControlRequest{Source: c.GitDiffSource{Kind: "status", Area: "untracked", Path: "binary.dat"}})
	if err != nil || binary.State != "ready" || !strings.Contains(binary.Patch, "GIT binary patch") {
		t.Fatalf("binary export was not applicable: %#v, %v", binary, err)
	}
}

// A read or unsuccessful write in the same provider turn must never appear
// alongside the file whose edit was acknowledged.
func assertReportedTurnPath(t *testing.T, db *SQLiteStorage, turn, path string) {
	t.Helper()
	files, found, err := db.readStoredTurnEvidence(t.Context(), "ws", c.GitDiffSource{ThreadID: "chat", TurnID: &turn}, true)
	if err != nil || !found || len(files) != 1 || files[0].Path != path || files[0].Additions != nil || files[0].Deletions != nil {
		t.Fatalf("unexpected turn evidence: %+v, %v", files, err)
	}
}

// The net diff of an agent covers the Chat's own checkout and may leave out the other
// folders of the Project, whose files can have the same paths.
func TestTurnNetDiffSupersedesAcknowledgedEdits(t *testing.T) {
	t.Parallel()
	other := t.TempDir()
	e := &chatExecution{turnRoot: t.TempDir(), turnCheckouts: []turnCheckout{{"other", other}}, logicalTurn: "turn", activities: map[string]*c.ChatActivity{}}
	thread := &c.ChatThread{ID: "chat"}
	edit := func(files ...fileEdit) *chatWrite {
		t.Helper()
		w := new(chatWrite)
		items, changed, err := e.recordEdits(files)
		if err != nil {
			t.Fatal(err)
		}
		if changed {
			e.writeTurnFiles(thread, w, items, chatNow())
		}
		return w
	}
	aggregate := func(files ...c.SourceControlDiff) *chatWrite {
		t.Helper()
		w := new(chatWrite)
		items, err := prepareTurnEvidence(files)
		if err != nil {
			t.Fatal(err)
		}
		e.recordNetDiff(thread, w, items, chatNow())
		return w
	}
	edit(fileEdit{Path: filepath.Join(e.turnRoot, "before")})
	w := edit(fileEdit{Path: "after", PreviousPath: "before"}, fileEdit{Path: "after"}, fileEdit{Path: "../outside"})
	if len(w.Evidence) != 1 || w.Evidence[0].path != "after" {
		t.Fatalf("wrong rename evidence: %+v", w.Evidence)
	}
	w = aggregate(c.SourceControlDiff{Path: "net", State: "patch", Patch: "@@ -1 +1 @@\n-old\n+new\n"})
	if len(w.Evidence) != 1 || w.Evidence[0].path != "net" {
		t.Fatal("net diff retained intermediate edits")
	}
	w = aggregate()
	if w.EvidenceTurnID != "turn" || len(w.Evidence) != 0 {
		t.Fatal("empty net diff did not withdraw the stored evidence")
	}
	if w = edit(fileEdit{Path: "after"}); w.EvidenceTurnID != "" {
		t.Fatal("late acknowledgment restored a reverted edit")
	}
	places := func(w *chatWrite, want ...turnPlace) {
		t.Helper()
		got := map[turnPlace]bool{}
		for _, item := range w.Evidence {
			got[turnPlace{item.checkout, item.path}] = true
		}
		if len(got) != len(want) || len(w.Evidence) != len(want) || slices.ContainsFunc(want, func(place turnPlace) bool { return !got[place] }) {
			t.Fatalf("wrong places: %v, want %v", got, want)
		}
	}
	places(edit(fileEdit{Path: filepath.Join(other, "net")}), turnPlace{"other", "net"})
	places(aggregate(c.SourceControlDiff{Path: "net", State: "missing"}), turnPlace{"", "net"}, turnPlace{"other", "net"})
	places(aggregate(c.SourceControlDiff{Path: "net", Checkout: "other", State: "missing"}), turnPlace{"other", "net"})
}

// A tool call and a file too large to be stored whole are shown by a patch, so it must be
// small and exact.
func TestUnifiedDiffHoldsOnlyTheChangedParts(t *testing.T) {
	t.Parallel()
	var before, after strings.Builder
	for i := range 5000 {
		line := fmt.Sprintf("line %d\n", i+1)
		before.WriteString(line)
		switch i + 1 {
		case 10:
			line = "ten\n"
		case 14:
			line = ""
		case 4999:
			line += "more\n"
		case 5000:
			line = "line 5000"
		}
		after.WriteString(line)
	}
	want := "@@ -7,11 +7,10 @@\n line 7\n line 8\n line 9\n-line 10\n+ten\n line 11\n line 12\n line 13\n-line 14\n line 15\n line 16\n line 17\n" +
		"@@ -4997,4 +4996,5 @@\n line 4997\n line 4998\n line 4999\n-line 5000\n+more\n+line 5000\n\\ No newline at end of file\n"
	if got := unifiedDiff(before.String(), after.String(), 1, 1); got != want {
		t.Fatalf("got\n%s", got)
	}
	// Texts without a common line are one change, however long they are.
	other := strings.ReplaceAll(before.String(), "line", "row")
	if original, ok := undoTextEdits(other, patchTextEdits(unifiedDiff(before.String(), other, 1, 1))); !ok || original != before.String() {
		t.Fatal("the patch of a rewritten file does not lead back to the old text")
	}
	large := strings.Repeat("unchanged\n", sourceDiffLimit/len("unchanged\n"))
	file := turnFile{before: new(large + "old\n"), after: new(large + "new\n")}
	if got := file.diff(turnPlace{path: "a"}); len(got) != 1 || got[0].State != "patch" || got[0].Original != "" || len(got[0].Patch) > 100 || *got[0].Additions != 1 || *got[0].Deletions != 1 {
		t.Fatal("a large file is not stored as a patch")
	}
}

// Agents tell a change in their own ways, as their CLIs report it here. A past turn must
// show exactly what it changed in a file, whatever the number and order of its edits, and
// say that it does not know rather than show a wrong change.
func TestTurnShowsTheNetChangeOfReportedEdits(t *testing.T) {
	t.Parallel()
	decode := func(raw string) map[string]any {
		t.Helper()
		var value map[string]any
		if err := json.Unmarshal([]byte(raw), &value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	claude := func(name, result string) []fileEdit { return claudeFileEdits(name, nil, decode(result)) }
	antigravity := func(diff string) []fileEdit { return antigravityFileEdits(decode(`{"content":[` + diff + `]}`)) }
	grok := func(diff string) []fileEdit { return grokFileEdits(decode(`{"content":[` + diff + `]}`)) }
	deleted := func(text *string) []fileEdit {
		call := decode(`{"_meta":{"x.ai/tool":{"kind":"delete","name":"Delete"}},"rawInput":{"path":"a"}}`)
		call["deletedText"] = text
		return grokFileEdits(call)
	}
	pi := func(args, details string, before *string) []fileEdit {
		return []fileEdit{piFileEdit(decode(args), map[string]any{"details": decode(details)}, before)}
	}
	openCode := func(input, metadata string) []fileEdit {
		return openCodeEditedParts(map[string]any{"tool": "edit", "state": map[string]any{"status": "completed", "input": decode(input), "metadata": decode(metadata)}})
	}
	created := openCodeEditedParts(map[string]any{"tool": "write", "state": map[string]any{"status": "completed", "input": decode(`{"path":"a","content":"new\n"}`), "output": "Created file successfully: a"}})
	// step is an edit and what the file holds when it is reported.
	type step struct {
		edits []fileEdit
		disk  string
	}
	for name, test := range map[string]struct {
		steps             []step
		original, changed string
		state             string // "text" unless given; "none" if the turn left no change.
	}{
		"Claude edits twice": {
			steps: []step{
				{claude("Edit", `{"filePath":"a","oldString":"b","newString":"\tB","originalFile":"a\n\tb\nc\nd\n","structuredPatch":[{}]}`), ""},
				{claude("Edit", `{"filePath":"a","oldString":"c","newString":"","originalFile":"a\n\t\tB\nc\nd\n","structuredPatch":[{}]}`), ""},
			},
			original: "a\n\tb\nc\nd\n", changed: "a\n\t\tB\nd\n",
		},
		"Claude replaces everywhere": {
			steps:    []step{{claude("Edit", `{"filePath":"a","oldString":"x","newString":"y","originalFile":"x x\nx","replaceAll":true}`), ""}},
			original: "x x\nx", changed: "y y\ny",
		},
		"Claude creates a file and edits it": {
			steps: []step{
				{claude("Write", `{"type":"create","filePath":"a","content":"one\n","structuredPatch":[],"originalFile":null}`), ""},
				{claude("Edit", `{"filePath":"a","oldString":"one","newString":"two","originalFile":"one\n"}`), ""},
			},
			changed: "two\n",
		},
		"Claude leaves out a large file": {
			steps: []step{{claude("Edit", `{"filePath":"a","oldString":"x","newString":"y","originalFile":null}`), ""}},
			state: "missing",
		},
		"Claude edits a notebook": {
			steps:    []step{{claude("NotebookEdit", `{"notebook_path":"a","original_file":"{1}","updated_file":"{2}"}`), ""}},
			original: "{1}", changed: "{2}",
		},
		"Antigravity creates a file and edits it": {
			steps: []step{
				{antigravity(`{"type":"diff","path":"a","newText":"one\n"}`), ""},
				{antigravity(`{"type":"diff","path":"a","oldText":"one\n","newText":"one\ntwo\n"}`), ""},
			},
			changed: "one\ntwo\n",
		},
		"Antigravity adds the last line end": {
			steps:    []step{{antigravityFileEdits(decode(`{"rawInput":{"Path":"a","Content":"new\nend\n","Overwrite":true},"content":[{"type":"diff","path":"a","oldText":"old\nend","newText":"new\nend"}]}`)), ""}},
			original: "old\nend", changed: "new\nend\n",
		},
		"Antigravity undoes its edit": {
			steps: []step{
				{antigravity(`{"type":"diff","path":"a","oldText":"one\n","newText":"two\n"}`), ""},
				{antigravity(`{"type":"diff","path":"a","oldText":"two\n","newText":"one\n"}`), ""},
			},
			state: "none",
		},
		"Grok replaces a part of a line and removes another": {
			steps: []step{
				{grok(`{"type":"diff","path":"a","oldText":"two","newText":"2","_meta":{"details":[{"old_string":"two","old_line":2,"new_string":"2","new_line":2,"context_before":"one\n","context_after":"three\n","line_prefix":"line "}]}}`), "one\r\nline 2 end\r\nthree\r\nfour\r\n"},
				{grok(`{"type":"diff","path":"a","oldText":"three\n","newText":"","_meta":{"details":[{"old_string":"three\n","old_line":3,"new_string":"","new_line":3,"context_before":"one\nline 2 end\n","context_after":"","line_prefix":""}]}}`), "one\r\nline 2 end\r\nfour\r\n"},
			},
			original: "one\nline two end\nthree\nfour\n", changed: "one\nline 2 end\nfour\n",
		},
		"Grok replaces in several places": {
			steps:    []step{{grok(`{"type":"diff","path":"a","oldText":"x","newText":"yy\nz","_meta":{"details":[{"old_string":"x","old_line":2,"new_string":"yy\nz","new_line":2,"context_before":"a\n","context_after":"b\nyy\nz\n","line_prefix":""},{"old_string":"x","old_line":5,"new_string":"yy\nz","new_line":5,"context_before":"yy\nz\nb\n","context_after":"c\n","line_prefix":""}]}}`), "a\nyy\nz\nb\nyy\nz\nc\n"}},
			original: "a\nx\nb\nx\nc\n", changed: "a\nyy\nz\nb\nyy\nz\nc\n",
		},
		"Grok overwrites a file": {
			steps:    []step{{grok(`{"type":"diff","path":"a","oldText":"old\nend","newText":"new\n"}`), "new\n"}},
			original: "old\nend", changed: "new\n",
		},
		"Grok deletes a file": {
			steps:    []step{{deleted(new("gone\nnow\n")), ""}},
			original: "gone\nnow\n",
		},
		"Grok deleted a file before it was read": {
			steps: []step{{deleted(nil), ""}},
			state: "missing",
		},
		// Two calls at once: the first report finds the change of the second on the disk.
		"Grok edits a file twice at once": {
			steps: []step{
				{grok(`{"type":"diff","path":"a","_meta":{"details":[{"old_string":"one","new_string":"1\n1","new_line":1}]}}`), "1\n1\n2\n"},
				{grok(`{"type":"diff","path":"a","_meta":{"details":[{"old_string":"two","new_string":"2","new_line":3}]}}`), "1\n1\n2\n"},
			},
			original: "one\ntwo\n", changed: "1\n1\n2\n",
		},
		"Another program changed the file since": {
			steps: []step{{grok(`{"type":"diff","path":"a","_meta":{"details":[{"old_string":"one","new_string":"1","new_line":1}]}}`), "formatted\n1\n"}},
			state: "missing",
		},
		"OpenCode edits an indented part": {
			steps: []step{
				{openCode(`{"filePath":"a"}`, `{"diff":"@@ -2,3 +2,3 @@\n one\n \n-\ttwo\n+\t2\n"}`), "if x {\n\tone\n\n\t\t2\n}\n"},
			},
			original: "if x {\n\tone\n\n\t\ttwo\n}\n", changed: "if x {\n\tone\n\n\t\t2\n}\n",
		},
		"Pi edits a file without a line feed at its end": {
			steps:    []step{{pi(`{"path":"a"}`, `{"patch":"--- a\n+++ a\n@@ -1,2 +1,2 @@\n one\n-two\n\\ No newline at end of file\n+2\n"}`, nil), "one\n2\n"}},
			original: "one\ntwo", changed: "one\n2\n",
		},
		"Pi overwrites a file": {
			steps:    []step{{pi(`{"path":"a","content":"new\n"}`, `{}`, new("old\n")), "new\n"}},
			original: "old\n", changed: "new\n",
		},
		"Pi writes what the file already held": {
			steps: []step{{pi(`{"path":"a","content":"same\n"}`, `{}`, new("same\r\n")), "same\n"}},
			state: "none",
		},
		"OpenCode 2 creates a file": {
			steps:   []step{{created, "new\n"}},
			changed: "new\n",
		},
		"Pi writes over a file and edits it": {
			steps: []step{
				{pi(`{"path":"a","content":"new\n"}`, `{}`, nil), "new\n"},
				{pi(`{"path":"a"}`, `{"patch":"@@ -1 +1 @@\n-new\n+newer\n"}`, nil), "newer\n"},
			},
			state: "missing", // What the first write replaced is not known.
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			db, _ := sqliteFixture(t)
			seedSQLiteWorktrees(t, db, "ws")
			seedSQLiteThread(t, db, "ws", "chat", nil)
			e := &chatExecution{turnRoot: t.TempDir(), logicalTurn: "turn", activities: map[string]*c.ChatActivity{}}
			for _, step := range test.steps {
				if err := os.WriteFile(filepath.Join(e.turnRoot, "a"), []byte(step.disk), 0o600); err != nil {
					t.Fatal(err)
				}
				evidence, _, err := e.recordEdits(step.edits)
				if err != nil {
					t.Fatal(err)
				}
				if err := db.mutateChat("chat", func(thread *c.ChatThread, write *chatWrite) error {
					e.writeTurnFiles(thread, write, evidence, chatNow())
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			files, _, err := db.readStoredTurnEvidence(t.Context(), "ws", c.GitDiffSource{ThreadID: "chat", TurnID: new("turn"), Path: "a"}, false)
			if err != nil {
				t.Fatal(err)
			}
			if test.state == "none" {
				if len(files) != 0 {
					t.Fatalf("a change is left: %+v", files)
				}
				return
			}
			if len(files) != 1 || files[0].State != cmp.Or(test.state, "text") || files[0].Original != test.original || files[0].Modified != test.changed {
				t.Fatalf("got %+v", files)
			}
		})
	}
}

// Each side of a Diff must open the exact version it names: staged content is
// neither the commit's nor the Worktree's, and a later edit must not replace it.
func TestSourceDiffSidesOpenTheVersionTheyName(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	write("a.png", "\x89PNG\x00committed")
	git("add", "--", "a.png")
	git("commit", "-m", "image")
	write("a.png", "\x89PNG\x00staged")
	git("add", "--", "a.png")
	write("a.png", "\x89PNG\x00working")
	open := func(side *c.SourceControlDiffSide) string {
		t.Helper()
		if side == nil {
			t.Fatal("the Diff has no such version")
		}
		if side.Object == "" {
			data, err := root.ReadFile("a.png")
			if err != nil {
				t.Fatal(err)
			}
			return string(data)
		}
		data, err := sourceObjectContent(ctx, root.Name(), side.Object, objectPreviewLimit)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	for area, want := range map[string][2]string{
		"staged":              {"committed", "staged"},
		"unstaged":            {"staged", "working"},
		c.GitDiffAreaCombined: {"committed", "working"},
	} {
		diff, err := readSourceDiff(ctx, root, c.GitDiffSource{Kind: "status", Area: area, Path: "a.png"})
		if err != nil || diff.State != "binary" || diff.Unchanged {
			t.Fatalf("%s: %#v, %v", area, diff, err)
		}
		if old, current := open(diff.Old), open(diff.New); !strings.HasSuffix(old, want[0]) || !strings.HasSuffix(current, want[1]) {
			t.Fatalf("%s opened %q and %q", area, old, current)
		}
	}
	git("commit", "-m", "staged image")
	if err := root.Remove("a.png"); err != nil {
		t.Fatal(err)
	}
	diff, err := readSourceDiff(ctx, root, c.GitDiffSource{Kind: "status", Area: "unstaged", Path: "a.png"})
	if err != nil || diff.New != nil || !strings.HasSuffix(open(diff.Old), "staged") {
		t.Fatalf("a deleted image lost its last version: %#v, %v", diff, err)
	}
}

// A renamed file keeps its old version under the old path, and is not reported
// as edited when its bytes are the same.
func TestSourceDiffReportsPureRename(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	write("old.png", "\x89PNG\x00same")
	git("add", "--", "old.png")
	git("commit", "-m", "image")
	git("mv", "old.png", "new.png")
	previous := "old.png"
	for _, area := range []string{"staged", c.GitDiffAreaCombined} {
		src := c.GitDiffSource{Kind: "status", Area: area, Path: "new.png", PreviousPath: &previous}
		if diff, err := readSourceDiff(ctx, root, src); err != nil || !diff.Unchanged || diff.Old == nil || diff.New == nil {
			t.Fatalf("%s: %#v, %v", area, diff, err)
		}
	}
	write("new.png", "\x89PNG\x00edited")
	if diff, err := readSourceDiff(ctx, root, c.GitDiffSource{Kind: "status", Area: c.GitDiffAreaCombined, Path: "new.png", PreviousPath: &previous}); err != nil || diff.Unchanged {
		t.Fatalf("an edited rename was reported as unchanged: %#v, %v", diff, err)
	}
}

// Text in an older encoding is shown as its characters, and a file that is not
// text is never shown as if it were.
func TestSourceDiffReadsLegacyTextAndRejectsBinary(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	const before, after = "// 计算用户的总金额，并且保存到数据库\n", "// 计算用户的总金额，并且保存到文件\n"
	legacy, err := simplifiedchinese.GB18030.NewEncoder().String(before)
	if err != nil {
		t.Fatal(err)
	}
	write("a.c", legacy)
	write("data.bin", "\xff\x01\x02\xfe")
	git("add", "-A")
	git("commit", "-m", "legacy")
	write("a.c", after)
	write("data.bin", "\xff\x01\x03\xfe")
	diff, err := readSourceDiff(ctx, root, c.GitDiffSource{Kind: "status", Area: "unstaged", Path: "a.c"})
	if err != nil || diff.State != "text" || diff.Original != before || diff.Modified != after || diff.Old.Encoding != "GB18030" || diff.New.Encoding != "" {
		t.Fatalf("legacy text was misread: %#v, %v", diff, err)
	}
	if diff, err := readSourceDiff(ctx, root, c.GitDiffSource{Kind: "status", Area: "unstaged", Path: "data.bin"}); err != nil || diff.State != "binary" {
		t.Fatalf("binary data was read as text: %#v, %v", diff, err)
	}
	// Systems name .ts a video, yet it is source that must be reviewed by line.
	write("a.ts", "let a = 1\n")
	git("add", "--", "a.ts")
	write("a.ts", "let a = 2\n")
	if diff, err := readSourceDiff(ctx, root, c.GitDiffSource{Kind: "status", Area: "unstaged", Path: "a.ts"}); err != nil || diff.State != "text" {
		t.Fatalf("TypeScript was not compared as text: %#v, %v", diff, err)
	}
	// Converted text grows, and must still fit what an SSH host can send.
	write("a.c", strings.Repeat(legacy, 2_900_000/len(legacy)))
	git("add", "--", "a.c")
	write("a.c", strings.Repeat(legacy, 2_900_000/len(legacy)+1))
	if diff, err := readSourceDiff(ctx, root, c.GitDiffSource{Kind: "status", Area: "unstaged", Path: "a.c"}); err != nil || diff.State != "too-large" {
		t.Fatalf("converted text exceeded the limit: %s, %v", diff.State, err)
	}
}

// A Git LFS pointer stands for content: the content is compared when this host
// has it, and its absence is reported rather than showing the pointer.
func TestSourceDiffResolvesLFSContent(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	pointer := func(content string) (string, string) {
		sum := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
		return sum, fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize %d\n", sum, len(content))
	}
	present, old := pointer("old content\n")
	_, missing := pointer("content elsewhere\n")
	folder := filepath.Join(root.Name(), ".git", "lfs", "objects", present[:2], present[2:4])
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, present), []byte("old content\n"), 0600); err != nil {
		t.Fatal(err)
	}
	write("a.txt", old)
	write("b.txt", missing)
	git("add", "-A")
	git("commit", "-m", "lfs")
	write("a.txt", "new content\n")
	write("b.txt", "new content\n")
	diff, err := readSourceDiff(ctx, root, c.GitDiffSource{Kind: "status", Area: "unstaged", Path: "a.txt"})
	if err != nil || diff.State != "text" || diff.Original != "old content\n" || diff.Modified != "new content\n" {
		t.Fatalf("LFS content was not compared: %#v, %v", diff, err)
	}
	diff, err = readSourceDiff(ctx, root, c.GitDiffSource{Kind: "status", Area: "unstaged", Path: "b.txt"})
	if err != nil || diff.State != "binary" || !diff.Old.LFSMissing || diff.Old.Size != int64(len("content elsewhere\n")) {
		t.Fatalf("missing LFS content was not reported: %#v, %v", diff, err)
	}
	base := strings.TrimSpace(git("rev-parse", "HEAD"))
	next, changed := pointer("old content\nadded\n")
	folder = filepath.Join(root.Name(), ".git", "lfs", "objects", next[:2], next[2:4])
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, next), []byte("old content\nadded\n"), 0600); err != nil {
		t.Fatal(err)
	}
	write("a.txt", changed)
	git("commit", "-am", "lfs edit")
	diff, err = readSourceDiff(ctx, root, c.GitDiffSource{Kind: "committed", Target: base, Path: "a.txt"})
	if err != nil || diff.State != "text" || diff.Additions == nil || *diff.Additions != 1 || *diff.Deletions != 0 {
		t.Fatalf("committed LFS lines were not counted: %#v, %v", diff, err)
	}
}

// A submodule change is a move between commits, with its own edits reported.
func TestSourceDiffReportsSubmoduleCommits(t *testing.T) {
	t.Parallel()
	ctx, root, git, _ := sourceTestRepo(t)
	_, module, inner, writeInner := sourceTestRepo(t)
	first := strings.TrimSpace(inner("rev-parse", "HEAD"))
	git("-c", "protocol.file.allow=always", "submodule", "add", module.Name(), "lib")
	git("commit", "-m", "module")
	writeInner("tracked.txt", "next\n")
	inner("commit", "-am", "next")
	second := strings.TrimSpace(inner("rev-parse", "HEAD"))
	git("-C", "lib", "fetch", "origin")
	git("-C", "lib", "checkout", "--detach", second)
	src := c.GitDiffSource{Kind: "status", Area: "unstaged", Path: "lib"}
	diff, err := readSourceDiff(ctx, root, src)
	if err != nil || diff.State != "submodule" || diff.Old.Commit != first || diff.New.Commit != second || diff.New.Dirty {
		t.Fatalf("submodule commits: %#v, %v", diff, err)
	}
	if err := root.WriteFile("lib/tracked.txt", []byte("edited\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if diff, err = readSourceDiff(ctx, root, src); err != nil || !diff.New.Dirty {
		t.Fatalf("submodule edits were not reported: %#v, %v", diff, err)
	}
}
