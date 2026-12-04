package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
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
	write("tracked.txt", "first\nsecond\n")
	git("add", "--", "tracked.txt")
	git("commit", "-m", "initial")
	return ctx, root, git, write
}

func TestSourceCommitGenerationPassesRepositoryDataThroughStdin(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("shell probe requires POSIX")
	}
	for _, kind := range []string{"claude", "opencode", "pi"} {
		t.Run(kind, func(t *testing.T) {
			cwd := t.TempDir()
			canonical, err := filepath.EvalSymlinks(cwd)
			if err != nil {
				t.Fatal(err)
			}
			binary := filepath.Join(cwd, "provider")
			script := "#!/bin/sh\nif [ \"$(pwd -P)\" != \"$EXPECT_CWD\" ]; then exit 1; fi\nexec /bin/cat\n"
			if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			selection := &c.ModelSelection{InstanceID: kind, Model: "-model-name"}
			config := c.ProviderInstanceConfig{Kind: kind, BinaryPath: binary}
			prompt := "explain fixtures\n\nContent stays on stdin"
			got, err := generateSourceCommitCLI(context.Background(), config, cwd, map[string]string{"EXPECT_CWD": canonical}, selection, prompt)
			if err != nil || got != prompt {
				t.Fatalf("provider in the isolated directory should receive the entire prompt, output %q, err %v", got, err)
			}
		})
	}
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

func TestCombinedSourceDiffUsesCommittedAndWorkingSnapshots(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	git("mv", "tracked.txt", "renamed.txt")
	write("renamed.txt", "staged\nsecond\n")
	git("add", "--", "renamed.txt")
	write("renamed.txt", "working\nchanged\n")
	src := c.GitDiffSource{Kind: "status", Area: c.GitDiffAreaCombined, Path: "renamed.txt", PreviousPath: new("tracked.txt")}
	diff, err := readSourceDiff(ctx, root, src)
	if err != nil || diff.Original != "first\nsecond\n" || diff.Modified != "working\nchanged\n" {
		t.Fatalf("combined diff = %+v, %v", diff, err)
	}
	if diff.Additions == nil || diff.Deletions == nil || *diff.Additions != 2 || *diff.Deletions != 2 {
		t.Fatalf("combined diff has incorrect counts: %+v", diff)
	}
	status, err := readSourceStatusWithDiffStats(ctx, root.Name(), true)
	if stats, ok := status.WorktreeFileLineStats["renamed.txt"]; err != nil || !ok || stats.Additions != *diff.Additions || stats.Deletions != *diff.Deletions {
		t.Fatalf("rename counts disagree with the opened diff: %+v, %v", status.WorktreeFileLineStats, err)
	}
	write("tracked.txt", "staged\nsecond\n")
	git("add", "--", "tracked.txt")
	write("tracked.txt", "first\nsecond\n")
	status, err = readSourceStatusWithDiffStats(ctx, root.Name(), true)
	if stats, ok := status.WorktreeFileLineStats["tracked.txt"]; err != nil || !ok || stats.Additions != 0 || stats.Deletions != 0 {
		t.Fatalf("cancelling edits have nonzero or missing counts: %+v, %v", status.WorktreeFileLineStats, err)
	}
}

func TestCombinedSourceDiffForStagedAdditionDeletedFromWorktreeIsEmpty(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	write("new.txt", "added\n")
	git("add", "--", "new.txt")
	if err := root.Remove("new.txt"); err != nil {
		t.Fatal(err)
	}
	status, err := readSourceStatusWithDiffStats(ctx, root.Name(), true)
	if stats, ok := status.WorktreeFileLineStats["new.txt"]; err != nil || !ok || stats != (c.SourceControlLineStats{}) {
		t.Fatalf("empty net change has nonzero or missing counts: %+v, %v", status.WorktreeFileLineStats, err)
	}
	diff, err := readSourceDiff(ctx, root, c.GitDiffSource{Kind: "status", Area: c.GitDiffAreaCombined, Path: "new.txt"})
	if err != nil || diff.State != "text" || diff.Original != "" || diff.Modified != "" ||
		diff.Additions == nil || *diff.Additions != 0 || diff.Deletions == nil || *diff.Deletions != 0 {
		t.Fatalf("empty net change was not returned as an empty diff: %+v, %v", diff, err)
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

func TestSourceControlWorktreeTotalsCountFinalChangesOnce(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	assertTotals := func(additions, deletions int) {
		t.Helper()
		status, err := readSourceStatus(ctx, root.Name())
		want := c.SourceControlLineStats{Additions: additions, Deletions: deletions}
		if err != nil || status.WorktreeLineStats == nil || *status.WorktreeLineStats != want {
			t.Fatalf("working tree stats = %+v, err = %v, want %+v", status.WorktreeLineStats, err, want)
		}
	}
	write("tracked.txt", "staged\nsecond\n")
	git("add", "--", "tracked.txt")
	write("tracked.txt", "final\nsecond\n")
	write("new.txt", "one\ntwo")
	assertTotals(3, 1)
	git("add", "--", "tracked.txt", "new.txt")
	assertTotals(3, 1)
	git("reset", "HEAD", "--", "tracked.txt", "new.txt")
	assertTotals(3, 1)

	// A staged deletion followed by a recreated file still has one net edit.
	git("rm", "--cached", "--", "tracked.txt")
	assertTotals(3, 1)
	write("tracked.txt", "first\nsecond\n")
	assertTotals(2, 0)
}

// Binary files in the comparison must not suppress the committed text delta.
func TestSourceControlComparisonCountsTextAlongsideBinary(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	git("branch", "comparison-base")
	write("tracked.txt", "committed\nsecond\n")
	write("binary.bin", "\x00binary")
	git("add", "--", "tracked.txt", "binary.bin")
	git("commit", "-m", "change text and add binary")
	write("tracked.txt", "committed\nsecond\nuncommitted\n")

	result, err := sourceComparison(ctx, root.Name(), "comparison-base", nil)
	want := c.SourceControlLineStats{Additions: 1, Deletions: 1}
	if err != nil || result.Ahead != 1 || result.Behind != 0 || result.LineStats == nil || *result.LineStats != want {
		t.Fatalf("comparison = %+v, line stats = %+v, err = %v", result, result.LineStats, err)
	}
}

func TestSourceControlComparisonRefreshesWhenTargetMoves(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	remote := t.TempDir()
	git("init", "--bare", remote)
	git("remote", "add", "origin", remote)
	target := "refs/remotes/origin/master"
	if err := root.Mkdir("renamed.txt", 0700); err != nil {
		t.Fatal(err)
	}
	write("renamed.txt/child.txt", "removed child\n")
	git("add", "renamed.txt")
	git("commit", "-m", "add destination directory")
	git("push", "origin", "HEAD:refs/heads/master")
	git("rm", "renamed.txt/child.txt")
	git("mv", "tracked.txt", "renamed.txt")
	write("renamed.txt", "first\nsecond\nthird\n")
	git("add", "renamed.txt")
	git("commit", "-m", "rename tracked file")
	write("renamed.txt", "first\nsecond\nthird\nlocal edit\n")
	storage, _ := sqliteFixture(t)
	project, err := NewProjectAdder(storage, root.Name(), t.TempDir(), nil).Add(ctx, c.ProjectAddInput{Path: root.Name(), Mode: "folder"})
	if err != nil {
		t.Fatal(err)
	}
	files := NewFileService(storage, NewWorktreeResources())
	t.Cleanup(files.closeWatches)
	service := NewSourceControlService(files)
	request := func(method string, input c.SourceControlRequest) any {
		t.Helper()
		input.WorktreeID = project.Project.Worktrees[0].ID
		params, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		value, err := service.Handle(ctx, c.Request{Method: method, Params: params})
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		return value
	}
	compare := func(known *c.SourceControlComparisonRevision) c.SourceControlComparison {
		t.Helper()
		return request("git.compare", c.SourceControlRequest{Target: target, KnownComparison: known}).(c.SourceControlComparison)
	}

	before := compare(nil)
	rename := slices.IndexFunc(before.Entries, func(entry c.SourceControlChange) bool { return entry.Path == "renamed.txt" })
	if before.Ahead != 1 || len(before.Entries) != 2 || rename < 0 || before.Entries[rename].PreviousPath != "tracked.txt" ||
		before.LineStats == nil || before.LineStats.Additions != 1 {
		t.Fatalf("expected the committed rename before the target moves, got %+v", before)
	}
	previous := before.Entries[rename].PreviousPath
	source := c.GitDiffSource{Kind: "committed", Path: "renamed.txt", PreviousPath: &previous, Target: target}
	diff := request("git.diff", c.SourceControlRequest{Source: source}).(c.SourceControlDiff)
	if diff.State != "text" || diff.PreviousPath != "tracked.txt" || diff.Original != "first\nsecond\n" || diff.Modified != "first\nsecond\nthird\n" ||
		diff.Additions == nil || *diff.Additions != 1 || diff.Deletions == nil || *diff.Deletions != 0 {
		t.Fatalf("expected the rename Diff when the old destination is a directory, got %+v", diff)
	}
	if unchanged := compare(&before.SourceControlComparisonRevision); !unchanged.Unchanged {
		t.Fatalf("expected an unchanged comparison for the same commits, got %+v", unchanged)
	}

	git("push", "origin", "HEAD:refs/heads/master")
	after := compare(&before.SourceControlComparisonRevision)
	if after.Unchanged || after.Head != before.Head || after.TargetHead != before.Head || after.Ahead != 0 || len(after.Entries) != 0 {
		t.Fatalf("expected no committed changes after the remote catches up, got %+v", after)
	}
	status := request("git.status", c.SourceControlRequest{}).(c.SourceControlStatus)
	if len(status.Entries) != 1 || status.Entries[0].Area != "unstaged" || status.Entries[0].Path != "renamed.txt" {
		t.Fatalf("expected the local edit to remain after the push, got %+v", status)
	}
	diff = request("git.diff", c.SourceControlRequest{Source: source}).(c.SourceControlDiff)
	if diff.State != "text" || diff.PreviousPath != "" || diff.Original != diff.Modified || diff.Additions == nil || *diff.Additions != 0 || diff.Deletions == nil || *diff.Deletions != 0 {
		t.Fatalf("expected the open rename Diff to report no changes, got %+v", diff)
	}

	git("push", "--force", "origin", "HEAD^:refs/heads/master")
	rewritten := compare(&after.SourceControlComparisonRevision)
	if rewritten.Unchanged || rewritten.SourceControlComparisonRevision != before.SourceControlComparisonRevision || rewritten.Ahead != 1 || len(rewritten.Entries) != 2 {
		t.Fatalf("expected the rename to return after the comparison target is rewritten, got %+v", rewritten)
	}
}

func TestSourceControlComparisonRefreshesAfterUnshallow(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	base := strings.TrimSpace(git("rev-parse", "HEAD"))
	git("switch", "-c", "target")
	write("target.txt", "target change\n")
	git("add", "target.txt")
	git("commit", "-m", "advance target")
	git("switch", "main")
	write("local.txt", "local change\n")
	git("add", "local.txt")
	git("commit", "-m", "advance local branch")
	shallow := filepath.Join(t.TempDir(), "shallow")
	git("clone", "--no-local", "--depth=1", "--no-single-branch", "--", root.Name(), shallow)
	target := "refs/remotes/origin/target"
	before, err := sourceComparison(ctx, shallow, target, nil)
	if err != nil || before.MergeBase != "" || len(before.Entries) != 2 {
		t.Fatalf("expected a shallow comparison without a merge base, got %+v, err = %v", before, err)
	}
	if _, err := sourceGit(ctx, shallow, "fetch", "--unshallow", "origin"); err != nil {
		t.Fatal(err)
	}
	after, err := sourceComparison(ctx, shallow, target, &before.SourceControlComparisonRevision)
	if err != nil || after.Unchanged || after.Head != before.Head || after.TargetHead != before.TargetHead ||
		after.MergeBase != base || len(after.Entries) != 1 || after.Entries[0].Path != "local.txt" {
		t.Fatalf("expected a refreshed comparison at the same endpoints with a visible common ancestor, got %+v, err = %v", after, err)
	}
}

func TestSourceControlComparisonKeepsStatsAboveDiffPreviewLimit(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	target := "comparison-base"
	git("branch", target)
	const path, line = "large.txt", "new text line\n"
	lines := sourceDiffLimit/len(line) + 1
	write(path, strings.Repeat(line, lines))
	git("add", path)
	git("commit", "-m", "add a large text file")

	comparison, err := sourceComparison(ctx, root.Name(), target, nil)
	if err != nil || len(comparison.Entries) != 1 || comparison.Entries[0].Additions == nil || *comparison.Entries[0].Additions != lines {
		t.Fatalf("expected a Git line count for the large file, got %+v, err = %v", comparison, err)
	}
	diff, err := readSourceDiff(ctx, root, c.GitDiffSource{Kind: "committed", Path: path, Target: target})
	if err != nil || diff.State != "too-large" || diff.Original != "" || diff.Modified != "" ||
		diff.Additions == nil || *diff.Additions != *comparison.Entries[0].Additions || diff.Deletions == nil || *diff.Deletions != 0 {
		t.Fatalf("expected a size-limited preview with the same Git line count, got state %q with additions %v and deletions %v, err = %v", diff.State, diff.Additions, diff.Deletions, err)
	}
}

func TestSourceControlComparisonFileStatsUseGitLines(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	git("branch", "comparison-base")
	write("new-file.txt", "one added line\n")
	git("add", "new-file.txt")
	git("commit", "-m", "add text file")
	write("new-file.txt", "one added line\nworktree-only line\n")

	result, err := readSourceDiff(ctx, root, c.GitDiffSource{Kind: "committed", Path: "new-file.txt", Target: "comparison-base"})
	if err != nil || result.Modified != "one added line\n" || result.Additions == nil || result.Deletions == nil ||
		*result.Additions != 1 || *result.Deletions != 0 {
		t.Fatalf("expected the committed line and its Git stats, got %+v, err = %v", result, err)
	}
}

func TestSourceControlCollectionPatchAppliesBothLayersAndUntracked(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	write("tracked.txt", "staged\nsecond\n")
	git("add", "--", "tracked.txt")
	write("tracked.txt", "staged\nworking\n")
	write("[literal].txt", "new\n")
	export, err := exportSourcePatch(ctx, root, c.SourceControlRequest{Collection: "uncommitted"})
	if err != nil || export.State != "ready" {
		t.Fatalf("export: %#v, %v", export, err)
	}
	clone := filepath.Join(t.TempDir(), "clone")
	git("clone", "--", root.Name(), clone)
	patch := filepath.Join(t.TempDir(), "export.patch")
	if err := os.WriteFile(patch, []byte(export.Patch), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := sourceGit(ctx, clone, "apply", "--", patch); err != nil {
		t.Fatalf("apply: %v\n%s", err, export.Patch)
	}
	for name, want := range map[string]string{"tracked.txt": "staged\nworking\n", "[literal].txt": "new\n"} {
		got, err := os.ReadFile(filepath.Join(clone, name))
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q (%v)", name, got, err)
		}
	}
	write("oversized.txt", strings.Repeat("a payload line\n", 450000))
	export, err = exportSourcePatch(ctx, root, c.SourceControlRequest{Collection: "uncommitted"})
	if err != nil || export.State != "unavailable" || export.Reason != "tooLarge" || export.Patch != "" {
		t.Fatalf("oversized export must explain the limit without returning a partial patch: %s %s (%v)", export.State, export.Reason, err)
	}
}

func TestSourceControlRootCommitDoesNotReadPresentWorkingContent(t *testing.T) {
	t.Parallel()
	ctx, root, _, write := sourceTestRepo(t)
	write("tracked.txt", "later work\n")
	history, err := sourceHistory(ctx, root.Name(), c.SourceControlRequest{})
	if err != nil || len(history.Items) != 1 || history.Items[0].Subject != "initial" {
		t.Fatalf("history: %#v, %v", history, err)
	}
	commit := history.Items[0].ID
	changes, err := sourceCommitChanges(ctx, root.Name(), commit)
	if err != nil || len(changes) != 1 || changes[0].Path != "tracked.txt" {
		t.Fatalf("commit files: %#v, %v", changes, err)
	}
	src := c.GitDiffSource{Kind: "commit", Commit: commit, Path: "tracked.txt"}
	diff, err := readSourceDiff(ctx, root, src)
	if err != nil || diff.Original != "" || diff.Modified != "first\nsecond\n" {
		t.Fatalf("root diff: %#v, %v", diff, err)
	}
	export, err := exportSourcePatch(ctx, root, c.SourceControlRequest{Source: src, Collection: "commit"})
	if err != nil || export.State != "ready" {
		t.Fatalf("root export: %#v, %v", export, err)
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
	if err != nil || status.Operation != "merge" || !slices.ContainsFunc(status.Entries, func(e c.SourceControlChange) bool { return e.Path == "tracked.txt" && e.Area == "conflict" }) {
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

func TestSourceControlHistoryFilterDoesNotMixCommitsOutsideSelectedRefs(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	git("switch", "-c", "side")
	write("tracked.txt", "other branch\n")
	git("commit", "--author=Other <other@example.invalid>", "-am", "alternate")
	other := strings.TrimSpace(git("rev-parse", "HEAD"))
	git("switch", "main")
	filter := c.SourceControlHistoryFilter{Query: other[:8]}
	result, err := sourceHistory(ctx, root.Name(), c.SourceControlRequest{Filter: filter})
	if err != nil || len(result.Items) != 0 {
		t.Fatalf("hash escaped history scope: %#v, %v", result, err)
	}
	filter.Refs = []string{"refs/heads/main", "refs/heads/side"}
	result, err = sourceHistory(ctx, root.Name(), c.SourceControlRequest{Filter: filter})
	if err != nil || len(result.Items) != 1 || result.Items[0].ID != other || result.Count != 1 || len(result.Authors) != 2 {
		t.Fatalf("hash or scope metadata lost: %#v, %v", result, err)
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
	summary, found, err := storage.readStoredTurnEvidence(ctx, "worktree", src, true)
	if err != nil || !found || len(summary) != 1 || summary[0].Additions == nil || *summary[0].Additions != 1 || summary[0].Deletions == nil || *summary[0].Deletions != 0 || summary[0].Modified != "" {
		t.Fatalf("reopened turn metadata must contain counts without reading file contents: %#v, %v", summary, err)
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
	stable := c.SourceControlDiff{Path: "stable.txt", State: "text", Modified: strings.Repeat("unchanged\n", 2048)}
	changed := c.SourceControlDiff{Path: "changed.txt", State: "text", Modified: "previous"}
	removed := c.SourceControlDiff{Path: "removed.txt", State: "text", Modified: "removed"}
	save := func(turn string, files ...c.SourceControlDiff) {
		t.Helper()
		evidence, err := prepareTurnEvidence(files)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.mutateChat("thread", func(_ *c.ChatThread, write *chatWrite) error {
			write.EvidenceTurnID, write.Evidence = turn, evidence
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	save("turn", stable, changed, removed)
	save("shared-turn", changed)
	sqliteExec(t, store, `CREATE TEMP TRIGGER preserve_stable_evidence BEFORE DELETE ON chat_turn_evidence
		WHEN OLD.path='stable.txt' BEGIN SELECT RAISE(ABORT,'unchanged evidence was removed'); END;
		CREATE TEMP TRIGGER preserve_stable_update BEFORE UPDATE ON chat_turn_evidence
		WHEN OLD.path='stable.txt' BEGIN SELECT RAISE(ABORT,'unchanged evidence was overwritten'); END`)
	updated := changed
	updated.Modified = "updated"
	save("turn", stable, updated)
	for _, want := range []struct {
		turn string
		file c.SourceControlDiff
	}{{"turn", stable}, {"turn", updated}, {"shared-turn", changed}} {
		src := c.GitDiffSource{ThreadID: "thread", TurnID: &want.turn, Path: want.file.Path}
		files, found, err := store.readStoredTurnEvidence(ctx, "worktree", src, false)
		if err != nil || !found || len(files) != 1 || files[0].Modified != want.file.Modified {
			t.Fatalf("Diff body at %s/%s became unavailable: %v", want.turn, want.file.Path, err)
		}
	}
	src := c.GitDiffSource{ThreadID: "thread", TurnID: new("turn"), Path: removed.Path}
	if files, _, err := store.readStoredTurnEvidence(ctx, "worktree", src, false); err != nil || len(files) != 0 {
		t.Fatalf("removed path remained in the latest evidence: %v, %v", files, err)
	}
	save("shared-turn", updated)
	if count := sqliteCount(t, store, `SELECT count(*) FROM chat_turn_evidence_blobs
		WHERE NOT EXISTS(SELECT 1 FROM chat_turn_evidence WHERE chat_turn_evidence.hash=chat_turn_evidence_blobs.hash)`); count != 0 {
		t.Fatal("removed evidence left unreferenced bodies on disk")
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
	branches, err := sourceBranches(ctx, root.Name())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(branches, func(b c.SourceControlBranch) bool { return b.Name == "linked" && b.Occupied && !b.Current }) {
		t.Fatalf("missing checked-out branch: %#v", branches)
	}
	if err := mutateSource(ctx, root, "git.branch", c.SourceControlRequest{Action: "switch", Branch: "linked"}); err == nil {
		t.Fatal("switched to a branch already owned by another worktree")
	}
	if got := strings.TrimSpace(git("branch", "--show-current")); got != "main" {
		t.Fatalf("switch changed the current branch: %q", got)
	}
	git("switch", "--detach", "HEAD")
	status, err := readSourceStatus(ctx, root.Name())
	if err != nil || status.Branch != nil || status.Head == nil {
		t.Fatalf("detached HEAD was reported as a branch: %#v, %v", status, err)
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

func TestSourceControlMergeCommitUsesFirstParentAndKeepsItsSecondParent(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	git("switch", "-c", "side")
	write("side.txt", "side file\n")
	git("add", "--", "side.txt")
	git("commit", "-m", "add side")
	side := strings.TrimSpace(git("rev-parse", "HEAD"))
	git("switch", "main")
	write("main.txt", "main file\n")
	git("add", "--", "main.txt")
	git("commit", "-m", "add main")
	main := strings.TrimSpace(git("rev-parse", "HEAD"))
	git("merge", "--no-ff", "--no-edit", "side")
	result, err := sourceHistory(ctx, root.Name(), c.SourceControlRequest{})
	if err != nil || len(result.Items) != 4 || !slices.Equal(result.Items[0].ParentIDs, []string{main, side}) {
		t.Fatalf("lost merge ancestry: %#v, %v", result.Items, err)
	}
	changes, err := sourceCommitChanges(ctx, root.Name(), result.Items[0].ID)
	if err != nil || len(changes) != 1 || changes[0].Path != "side.txt" {
		t.Fatalf("merge diff was not relative to the first parent: %#v, %v", changes, err)
	}
}

func TestSourceControlFetchAllRetainsSuccessWhenOneRemoteFails(t *testing.T) {
	t.Parallel()
	ctx, root, git, _ := sourceTestRepo(t)
	good := filepath.Join(t.TempDir(), "good.git")
	git("clone", "--bare", "--", root.Name(), good)
	git("remote", "add", "broken", filepath.Join(t.TempDir(), "does-not-exist.git"))
	git("remote", "add", "reachable", good)
	before := sourceRemoteRefs(ctx, root.Name())
	rows, err := mutateSourceRemote(ctx, root.Name(), c.SourceControlRequest{Action: "fetch-all"})
	if err != nil || len(rows) != 2 {
		t.Fatalf("fetch results: %#v, %v", rows, err)
	}
	after := sourceRemoteRefs(ctx, root.Name())
	if after["refs/remotes/reachable/main"] == "" {
		t.Fatalf("successful fetch was not applied: %#v", after)
	}
	summary := sourceRemoteSummary(ctx, root.Name(), "fetch-all", c.SourceControlStatus{}, c.SourceControlStatus{}, before, after, rows, nil)
	if summary.Completed || !summary.Changed || summary.FailedPhase != "fetch" || summary.AddedBranches != 1 {
		t.Fatalf("partial success was lost: %#v", summary)
	}
}

func TestSourceControlUnavailableDiffDoesNotMasqueradeAsEmptyText(t *testing.T) {
	t.Parallel()
	ctx, root, git, write := sourceTestRepo(t)
	write("binary.dat", "binary\x00data")
	write("large.txt", strings.Repeat("a", sourceDiffLimit+1))
	for _, item := range []struct{ path, state string }{{"binary.dat", "binary"}, {"large.txt", "too-large"}, {"missing.txt", "missing"}} {
		value, err := readSourceDiff(ctx, root, c.GitDiffSource{Kind: "status", Area: "untracked", Path: item.path})
		if err != nil || value.State != item.state || value.Original != "" || value.Modified != "" {
			t.Fatalf("%s was represented as text: %#v, %v", item.path, value, err)
		}
	}
	binary, err := exportSourcePatch(ctx, root, c.SourceControlRequest{Source: c.GitDiffSource{Kind: "status", Area: "untracked", Path: "binary.dat"}})
	if err != nil || binary.State != "ready" || !strings.Contains(binary.Patch, "GIT binary patch") {
		t.Fatalf("binary export was not applicable: %#v, %v", binary, err)
	}
	git("add", "--", "binary.dat")
	git("commit", "-m", "binary fixture")
	git("rm", "--", "binary.dat")
	value, err := readSourceDiff(ctx, root, c.GitDiffSource{Kind: "status", Area: "staged", Path: "binary.dat"})
	if err != nil || value.State != "binary" || value.ChangeType != "deleted" {
		t.Fatalf("binary removal: %#v, %v", value, err)
	}
}

func TestSourceControlHistoryPaginationCannotContinueWithNewRefs(t *testing.T) {
	t.Parallel()
	ctx, root, git, _ := sourceTestRepo(t)
	for i := 0; i < 54; i++ {
		git("commit", "--allow-empty", "-m", "page fixture")
	}
	in := c.SourceControlRequest{Filter: c.SourceControlHistoryFilter{All: true}}
	first, err := sourceHistory(ctx, root.Name(), in)
	if err != nil || first.NextCursor == nil || len(first.Items) != 50 || first.Count != 55 {
		t.Fatalf("first page: %d, %d, %v", len(first.Items), first.Count, err)
	}
	in.Cursor = *first.NextCursor
	next, err := sourceHistory(ctx, root.Name(), in)
	if err != nil || len(next.Items) != 5 || next.NextCursor != nil {
		t.Fatalf("last page: %d, %v", len(next.Items), err)
	}
	git("commit", "--allow-empty", "-m", "new revision")
	if _, err := sourceHistory(ctx, root.Name(), in); err == nil {
		t.Fatal("old pagination cursor silently mixed a new revision")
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

func TestTurnNetDiffSupersedesAcknowledgedEdits(t *testing.T) {
	e := &chatExecution{turnRoot: t.TempDir(), logicalTurn: "turn", activities: map[string]*c.ChatActivity{}}
	thread := &c.ChatThread{ID: "chat"}
	report := func(aggregate bool, files ...c.SourceControlDiff) *chatWrite {
		t.Helper()
		w := new(chatWrite)
		if aggregate {
			items, err := prepareTurnEvidence(files)
			if err != nil {
				t.Fatal(err)
			}
			e.recordNetDiff(thread, w, items, chatNow())
		} else if err := e.recordEditedPaths(thread, w, files, chatNow()); err != nil {
			t.Fatal(err)
		}
		return w
	}
	report(false, c.SourceControlDiff{Path: filepath.Join(e.turnRoot, "before")})
	w := report(false, c.SourceControlDiff{Path: "after", PreviousPath: "before"}, c.SourceControlDiff{Path: "after"}, c.SourceControlDiff{Path: "../outside"})
	if len(w.Evidence) != 1 || w.Evidence[0].path != "after" {
		t.Fatalf("wrong rename evidence: %+v", w.Evidence)
	}
	w = report(true, c.SourceControlDiff{Path: "net", State: "patch", Patch: "@@ -1 +1 @@\n-old\n+new\n"})
	if len(w.Evidence) != 1 || w.Evidence[0].path != "net" {
		t.Fatal("net diff retained intermediate edits")
	}
	w = report(true)
	if w.EvidenceTurnID != "turn" || len(w.Evidence) != 0 || len(w.Activities) != 1 || w.Activities[0].Payload["fileCount"] != 0 {
		t.Fatal("empty net diff did not withdraw the stored card")
	}
	if w = report(false, c.SourceControlDiff{Path: "after"}); w.EvidenceTurnID != "" {
		t.Fatal("late acknowledgment restored a reverted edit")
	}
}
