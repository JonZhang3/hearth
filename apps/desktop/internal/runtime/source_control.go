package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

const sourceDiffLimit = 6_000_000

// SourceControlService owns Git operations for worktrees registered on this host.
type SourceControlService struct {
	files        *FileService
	mu           sync.Mutex
	repositories map[string]chan struct{}
}

func NewSourceControlService(files *FileService) *SourceControlService {
	return &SourceControlService{files: files, repositories: map[string]chan struct{}{}}
}

func sourceGit(ctx context.Context, root string, args ...string) (string, error) {
	return projectGit(ctx, sourceDiffLimit+1, true, append([]string{"-C", root, "--literal-pathspecs"}, args...)...)
}

func sourcePath(path string) bool {
	return path != "" && len(path) <= 4096 && c.ValidFileRelativePath(path) && !strings.Contains(path, "\\") &&
		filepath.ToSlash(filepath.Clean(path)) == path && path != "." &&
		!slices.Contains(strings.Split(strings.ToLower(path), "/"), ".git")
}

func (s *SourceControlService) Handle(ctx context.Context, req c.Request) (any, error) {
	var in c.SourceControlRequest
	if !c.IsSourceControlMethod(req.Method) || json.Unmarshal(req.Params, &in) != nil || in.WorktreeID == "" {
		return nil, errors.New("Invalid Git request")
	}
	timeout := 45 * time.Second
	if req.Method == "git.remote" {
		timeout = c.SourceControlRemoteTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if req.Method == "git.turnChanges" {
		return s.readTurnSummaries(ctx, in)
	}
	if (req.Method == "git.diff" || req.Method == "git.turnDiffFiles") && in.Source.Kind == "chat-activity" {
		return s.readTurnDiff(ctx, in)
	}
	root, err := s.files.root(in.WorktreeID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	dir := root.Name()
	prefix, err := sourceGit(ctx, dir, "rev-parse", "--show-prefix")
	if err != nil || strings.TrimSpace(prefix) != "" {
		return nil, errors.New("Worktree is not the root of a Git working tree")
	}
	switch req.Method {
	case "git.status":
		return readSourceStatusWithDiffStats(ctx, dir, in.Collection == "uncommitted")
	case "git.diff":
		return readSourceDiff(ctx, root, in.Source)
	case "git.exportPatch":
		return exportSourcePatch(ctx, root, in)
	case "git.history", "git.historyCount", "git.historyAuthors":
		return sourceHistory(ctx, dir, in)
	case "git.historyContext":
		return sourceHistoryContext(ctx, dir, in)
	case "git.branchDivergence":
		return sourceBranchDivergence(ctx, dir, in.Refs)
	case "git.commitFiles":
		return sourceCommitChanges(ctx, dir, in.Commit)
	case "git.branches":
		rows, err := sourceBranches(ctx, dir)
		if err != nil {
			return nil, err
		}
		s.attachSourceWorktrees(in.WorktreeID, rows, in.IncludeDivergence == nil || *in.IncludeDivergence)
		return rows, nil
	case "git.compare":
		return sourceComparison(ctx, dir, in.Target, in.KnownComparison)
	case "git.remotes":
		return sourceRemotes(ctx, dir)
	}

	common, err := sourceGit(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil, err
	}
	key, err := filepath.EvalSymlinks(strings.TrimSpace(common))
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	gate := s.repositories[key]
	if gate == nil {
		gate = make(chan struct{}, 1)
		s.repositories[key] = gate
	}
	s.mu.Unlock()
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	var remoteResults []c.SourceControlRemoteResult
	var remoteSummary *c.SourceControlRemoteSummary
	var remoteChange *c.SourceControlRemoteChange
	if req.Method == "git.remote" {
		beforeRefs := map[string]string{}
		var before c.SourceControlStatus
		track := slices.Contains([]string{"fetch", "fetch-all", "pull", "fast-forward", "sync", "rename", "remove"}, in.Action)
		if track {
			beforeRefs = sourceRemoteRefs(ctx, dir)
			before, _ = readSourceStatus(ctx, dir)
		}
		remoteResults, err = mutateSourceRemote(ctx, dir, in)
		var partial *sourceRemotePartial
		if errors.As(err, &partial) {
			err = nil
		}
		if track && err == nil {
			after, _ := readSourceStatus(ctx, dir)
			afterRefs := sourceRemoteRefs(ctx, dir)
			if in.Action == "rename" || in.Action == "remove" {
				remoteChange = sourceRemoteChanges(in, beforeRefs, afterRefs)
				remoteChange.WorktreeIDs = s.sourceRelatedWorktrees(ctx, in.WorktreeID, key)
			} else {
				remoteSummary = sourceRemoteSummary(ctx, dir, in.Action, before, after, beforeRefs, afterRefs, remoteResults, partial)
			}
		}
	} else {
		err = mutateSource(ctx, root, req.Method, in)
	}
	// A failed Git command can still change the index or enter a conflict.
	if s.files.fileEvents != nil {
		_, _ = s.files.fileEvents.Publish(c.RuntimeEvent{Type: "git.changed", GitChanged: &c.GitChangedEvent{
			Type: "git.changed", EventID: uuid.NewString(), CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
			WorktreeID: in.WorktreeID, Origin: "mutation",
		}})
	}
	if err != nil {
		return nil, err
	}
	status, err := readSourceStatus(ctx, dir)
	if err == nil {
		_ = s.files.storage.recordSourceWorktreeRevision(ctx, in.WorktreeID, status)
	}
	// Git may have committed or pushed successfully before a status refresh
	// fails. Preserve its outcome so clients never retry the mutation itself.
	return c.SourceControlMutation{Status: status, StatusUnavailable: err != nil, RemoteResults: remoteResults, RemoteSummary: remoteSummary, RemoteChange: remoteChange}, nil
}

func readSourceStatus(ctx context.Context, root string) (c.SourceControlStatus, error) {
	return readSourceStatusWithDiffStats(ctx, root, false)
}

func readSourceStatusWithDiffStats(ctx context.Context, root string, includeFileStats bool) (c.SourceControlStatus, error) {
	// Read status without writing the watched index and invalidating history.
	out, err := sourceGit(ctx, root, "--no-optional-locks", "status", "--porcelain=v1", "-b", "-z", "--untracked-files=all")
	result := c.SourceControlStatus{Operation: "none", Entries: []c.SourceControlChange{}}
	if err != nil {
		return result, err
	}
	if head, err := sourceGit(ctx, root, "rev-parse", "--verify", "HEAD"); err == nil {
		value := strings.TrimSpace(head)
		result.Head = &value
	}
	if branch, err := sourceGit(ctx, root, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		value := strings.TrimSpace(branch)
		result.Branch = &value
	}
	if ref, err := sourceGit(ctx, root, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}"); err == nil {
		value := strings.TrimSpace(ref)
		result.Upstream = &value
		if counts, err := sourceGit(ctx, root, "rev-list", "--left-right", "--count", "HEAD...@{upstream}"); err == nil {
			_, _ = fmt.Sscan(counts, &result.Ahead, &result.Behind)
		}
	}
	result.Operation = sourceOperation(ctx, root)
	fields := strings.Split(out, "\x00")
	codes := map[byte]string{'A': "added", 'M': "modified", 'D': "deleted", 'R': "renamed", 'C': "copied", 'T': "type-changed", 'U': "unmerged", '?': "added"}
	for i := 0; i < len(fields); i++ {
		row := fields[i]
		if len(row) < 4 || strings.HasPrefix(row, "## ") {
			continue
		}
		xy, path := row[:2], row[3:]
		prev := ""
		if strings.ContainsAny(xy, "RC") && i+1 < len(fields) {
			i++
			prev = fields[i]
		}
		add := func(area, status, previous string) {
			result.Entries = append(result.Entries, c.SourceControlChange{ExplorerGitDecoration: c.ExplorerGitDecoration{Path: path, PreviousPath: previous, Area: area, Status: status}})
		}
		switch {
		case strings.Contains(xy, "U") || xy == "AA" || xy == "DD":
			add("conflict", "unmerged", "")
		case xy == "??":
			add("untracked", "added", "")
		default:
			for j, area := range []string{"staged", "unstaged"} {
				code := xy[j]
				if code == ' ' {
					continue
				}
				status := codes[code]
				if status == "" {
					status = "unknown"
				}
				prior := ""
				if code == 'R' || code == 'C' {
					prior = prev
				}
				add(area, status, prior)
			}
		}
	}
	for _, area := range []string{"staged", "unstaged"} {
		args := []string{"diff", "--no-ext-diff", "--no-textconv", "--numstat", "-z"}
		if area == "staged" {
			args = append(args, "--cached")
		}
		counts, err := sourceGit(ctx, root, args...)
		if err != nil {
			continue
		}
		stats := sourceNumstat(counts)
		for i := range result.Entries {
			entry := &result.Entries[i]
			if n, ok := stats[entry.Path]; ok && entry.Area == area {
				entry.Additions, entry.Deletions = &n[0], &n[1]
			}
		}
	}
	if files, err := os.OpenRoot(root); err == nil {
		defer func() { _ = files.Close() }()
		left := 6_000_000
		for i := range result.Entries {
			e := &result.Entries[i]
			if left <= 0 || ctx.Err() != nil {
				break
			}
			if e.Area != "untracked" || !sourcePath(e.Path) {
				continue
			}
			info, err := files.Lstat(e.Path)
			if err != nil || !info.Mode().IsRegular() || info.Size() > 300*1024 || info.Size() > int64(left) {
				continue
			}
			f, err := sourceWorking(files, e.Path)
			if err != nil || !f.exists || f.tooLarge {
				continue
			}
			left -= max(1, len(f.data))
			if strings.ContainsRune(f.data, 0) || !utf8.ValidString(f.data) {
				continue
			}
			count := strings.Count(f.data, "\n")
			if f.data != "" && !strings.HasSuffix(f.data, "\n") {
				count++
			}
			e.Additions, e.Deletions = &count, new(0)
		}
	}
	if includeFileStats {
		result.WorktreeFileLineStats = make(map[string]c.SourceControlLineStats)
	}
	result.WorktreeLineStats = sourceWorktreeLineStats(ctx, root, result)
	if includeFileStats {
		sourceCombinedFileLineStats(ctx, root, result)
	}
	return result, nil
}

// Match the file viewer's snapshots when whole-tree rename detection or an
// empty net diff cannot supply counts for the combined row.
func sourceCombinedFileLineStats(ctx context.Context, root string, status c.SourceControlStatus) {
	unstaged := make(map[string]string)
	for _, entry := range status.Entries {
		if entry.Area == "unstaged" || entry.Area == "untracked" {
			unstaged[entry.Path] = entry.Status
		}
	}
	var files *os.Root
	for _, entry := range status.Entries {
		working, combined := unstaged[entry.Path]
		if entry.Area != "staged" || !combined ||
			(entry.PreviousPath == "" && (entry.Status != "added" || working != "deleted")) {
			continue
		}
		delete(status.WorktreeFileLineStats, entry.Path)
		if ctx.Err() != nil {
			continue
		}
		if files == nil {
			var err error
			files, err = os.OpenRoot(root)
			if err != nil {
				return
			}
			defer func() { _ = files.Close() }()
		}
		src := c.GitDiffSource{Kind: "status", Area: c.GitDiffAreaCombined, Path: entry.Path}
		if entry.PreviousPath != "" {
			src.PreviousPath = &entry.PreviousPath
		}
		diff, err := readSourceDiff(ctx, files, src)
		if err == nil && diff.Additions != nil && diff.Deletions != nil {
			status.WorktreeFileLineStats[entry.Path] = c.SourceControlLineStats{
				Additions: *diff.Additions, Deletions: *diff.Deletions,
			}
		}
	}
}

// A fresh diff against the committed tree counts an edited line once even if
// the file has both staged and unstaged hunks.
func sourceWorktreeLineStats(ctx context.Context, root string, status c.SourceControlStatus) *c.SourceControlLineStats {
	if len(status.Entries) == 0 {
		return nil
	}
	removed := map[string]bool{}
	for _, entry := range status.Entries {
		if entry.Area != "staged" {
			continue
		}
		switch entry.Status {
		case "deleted":
			removed[entry.Path] = true
		case "renamed":
			removed[entry.PreviousPath] = true
		}
	}
	recreated := map[string]bool{}
	for _, entry := range status.Entries {
		if entry.Area == "untracked" && removed[entry.Path] {
			recreated[entry.Path] = true
		}
	}
	base := ""
	if status.Head != nil {
		base = *status.Head
	} else if empty, err := sourceGit(ctx, root, "hash-object", "-t", "tree", "--stdin"); err == nil {
		base = strings.TrimSpace(empty)
	}
	if base == "" {
		return nil
	}
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "--numstat", "-z"}
	if len(recreated) > 0 {
		args = append(args, "--no-renames")
	}
	raw, err := sourceGit(ctx, root, append(args, base, "--")...)
	if err != nil {
		return nil
	}
	counts := sourceNumstat(raw)
	total := &c.SourceControlLineStats{}
	for _, entry := range status.Entries {
		if entry.Area != "untracked" {
			continue
		}
		if recreated[entry.Path] {
			// The index does not see this path, so its Git diff reports a deletion
			// even though the file is present. Compare its two bounded snapshots.
			delete(counts, entry.Path)
			if entry.Additions != nil {
				stats, ok := sourceRecreatedLineStats(ctx, root, base, entry.Path)
				if !ok {
					return nil
				}
				total.Additions += stats.Additions
				total.Deletions += stats.Deletions
				if status.WorktreeFileLineStats != nil {
					status.WorktreeFileLineStats[entry.Path] = stats
				}
			}
		} else if entry.Additions != nil {
			total.Additions += *entry.Additions
		}
	}
	for path, count := range counts {
		total.Additions += count[0]
		total.Deletions += count[1]
		if status.WorktreeFileLineStats != nil {
			status.WorktreeFileLineStats[path] = c.SourceControlLineStats{Additions: count[0], Deletions: count[1]}
		}
	}
	if status.WorktreeFileLineStats != nil {
		// Git omits text files whose index and working edits cancel out.
		modified := make(map[string]int)
		for _, entry := range status.Entries {
			if (entry.Area == "staged" || entry.Area == "unstaged") && entry.Status == "modified" && entry.Additions != nil {
				modified[entry.Path]++
			}
		}
		for path, count := range modified {
			if _, present := status.WorktreeFileLineStats[path]; count == 2 && !present {
				status.WorktreeFileLineStats[path] = c.SourceControlLineStats{}
			}
		}
	}
	return total
}

func sourceRecreatedLineStats(ctx context.Context, root, base, path string) (c.SourceControlLineStats, bool) {
	var totals c.SourceControlLineStats
	original, err := sourceBlob(ctx, root, base+":"+path)
	if err != nil || !original.exists || original.tooLarge {
		return totals, false
	}
	files, err := os.OpenRoot(root)
	if err != nil {
		return totals, false
	}
	defer func() { _ = files.Close() }()
	current, err := sourceWorking(files, path)
	if err != nil || !current.exists || current.tooLarge {
		return totals, false
	}
	return sourceSnapshotLineStats(ctx, original.data, current.data)
}

func sourceSnapshotLineStats(ctx context.Context, original, current string) (c.SourceControlLineStats, bool) {
	var totals c.SourceControlLineStats
	if original == current {
		return totals, true
	}
	dir, err := os.MkdirTemp("", "hearth-worktree-diff-")
	if err != nil {
		return totals, false
	}
	defer func() { _ = os.RemoveAll(dir) }()
	before, after := filepath.Join(dir, "before"), filepath.Join(dir, "after")
	if os.WriteFile(before, []byte(original), 0600) != nil || os.WriteFile(after, []byte(current), 0600) != nil {
		return totals, false
	}
	raw, err := sourceGit(ctx, dir, "diff", "--no-index", "--no-ext-diff", "--no-textconv", "--numstat", "-z", "--", before, after)
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return totals, false
	}
	for _, count := range sourceNumstat(raw) {
		totals.Additions += count[0]
		totals.Deletions += count[1]
	}
	return totals, true
}

func sourceNumstat(out string) map[string][2]int {
	values := map[string][2]int{}
	rows := strings.Split(out, "\x00")
	for i := 0; i < len(rows); i++ {
		parts := strings.SplitN(rows[i], "\t", 3)
		if len(parts) != 3 {
			continue
		}
		path := parts[2]
		if path == "" && i+2 < len(rows) {
			i += 2
			path = rows[i]
		}
		a, ea := strconv.Atoi(parts[0])
		d, ed := strconv.Atoi(parts[1])
		if ea == nil && ed == nil {
			values[path] = [2]int{a, d}
		}
	}
	return values
}

func sourceOperation(ctx context.Context, root string) string {
	out, err := sourceGit(ctx, root, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "unknown"
	}
	for _, state := range []struct{ marker, name string }{
		{"rebase-merge", "rebase"}, {"rebase-apply", "rebase"}, {"MERGE_HEAD", "merge"}, {"CHERRY_PICK_HEAD", "cherry-pick"}, {"REVERT_HEAD", "revert"},
	} {
		if _, err := os.Stat(filepath.Join(strings.TrimSpace(out), state.marker)); err == nil {
			return state.name
		}
	}
	return "none"
}

type sourceSnapshot struct {
	data             string
	exists, tooLarge bool
}

func sourceBlob(ctx context.Context, root, ref string) (sourceSnapshot, error) {
	out, err := sourceGit(ctx, root, "cat-file", "-s", ref)
	if err != nil {
		if ctx.Err() != nil {
			return sourceSnapshot{}, ctx.Err()
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return sourceSnapshot{}, nil
		}
		return sourceSnapshot{}, err
	}
	size, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return sourceSnapshot{}, err
	}
	if size > sourceDiffLimit {
		return sourceSnapshot{exists: true, tooLarge: true}, nil
	}
	data, err := sourceGit(ctx, root, "cat-file", "blob", ref)
	return sourceSnapshot{data: data, exists: err == nil}, err
}

func sourceWorking(root *os.Root, path string) (sourceSnapshot, error) {
	info, err := root.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return sourceSnapshot{}, nil
	}
	if err != nil {
		return sourceSnapshot{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		value, err := root.Readlink(path)
		return sourceSnapshot{data: value, exists: err == nil}, err
	}
	if !info.Mode().IsRegular() {
		return sourceSnapshot{}, errors.New("Git path is not a regular file")
	}
	if info.Size() > sourceDiffLimit {
		return sourceSnapshot{exists: true, tooLarge: true}, nil
	}
	file, err := root.Open(path)
	if err != nil {
		return sourceSnapshot{}, err
	}
	defer func() { _ = file.Close() }()
	info, err = file.Stat()
	if err != nil {
		return sourceSnapshot{}, err
	}
	if !info.Mode().IsRegular() {
		return sourceSnapshot{}, errors.New("Git path is not a regular file")
	}
	raw, err := io.ReadAll(io.LimitReader(file, sourceDiffLimit+1))
	return sourceSnapshot{data: string(raw), exists: err == nil, tooLarge: len(raw) > sourceDiffLimit}, err
}

func sourceCommit(ctx context.Context, root, ref string) (string, error) {
	if !sourceRef(ref) {
		return "", errors.New("Invalid Git revision")
	}
	out, err := sourceGit(ctx, root, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	return strings.TrimSpace(out), err
}

func sourceRef(ref string) bool {
	return ref != "" && len(ref) <= 1024 && !strings.HasPrefix(ref, "-") && !strings.ContainsAny(ref, "\x00\r\n")
}

// sourceTreeBlob resolves a file without trying to read a tree or gitlink as a blob.
func sourceTreeBlob(ctx context.Context, dir, revision, path string) (string, error) {
	entry, err := sourceGit(ctx, dir, "ls-tree", "-z", revision, "--", path)
	if err != nil {
		return "", err
	}
	info, name, _ := strings.Cut(strings.TrimSuffix(entry, "\x00"), "\t")
	fields := strings.Fields(info)
	if name == path && len(fields) == 3 && fields[1] == "blob" {
		return fields[2], nil
	}
	return "", nil
}

func readSourceCommittedSnapshots(ctx context.Context, dir, target string, src c.GitDiffSource, result *c.SourceControlDiff) (left, right sourceSnapshot, err error) {
	head, err := sourceCommit(ctx, dir, "HEAD")
	if err != nil {
		return left, right, err
	}
	base, err := sourceMergeBase(ctx, dir, head, target)
	if err != nil {
		return left, right, err
	}
	if base == "" {
		base = target
	}
	oldBlob, err := sourceTreeBlob(ctx, dir, base, src.Path)
	if err != nil {
		return left, right, err
	}
	newBlob := oldBlob
	if base != head {
		newBlob, err = sourceTreeBlob(ctx, dir, head, src.Path)
		if err != nil {
			return left, right, err
		}
		// Resolve renames across the whole tree. A persisted old path may belong
		// to a different comparison, and a path-limited scan can pair it incorrectly.
		if newBlob != "" && oldBlob != newBlob && (oldBlob == "" || src.PreviousPath != nil && *src.PreviousPath != src.Path) {
			rows, err := sourceGit(ctx, dir, "diff", "--name-status", "-z", "--find-renames", "--diff-filter=R", "--no-ext-diff", "--no-textconv", base, head, "--")
			if err != nil {
				return left, right, err
			}
			for _, change := range sourceNameChanges(rows, "committed") {
				if change.Path != src.Path {
					continue
				}
				result.PreviousPath = change.PreviousPath
				oldBlob, err = sourceTreeBlob(ctx, dir, base, change.PreviousPath)
				if err != nil {
					return left, right, err
				}
				break
			}
		}
	}
	if oldBlob != "" && oldBlob == newBlob {
		left, err = sourceBlob(ctx, dir, oldBlob)
		result.Additions, result.Deletions = new(int), new(int)
		return left, left, err
	}
	if oldBlob != "" || newBlob != "" {
		args := []string{"diff", "--numstat", "-z", "--no-ext-diff", "--no-textconv"}
		if result.PreviousPath == "" {
			args = append(args, "--no-renames", base, head, "--", src.Path)
		} else {
			args = append(args, "--find-renames", "--diff-filter=R", base, head, "--")
		}
		raw, err := sourceGit(ctx, dir, args...)
		if err != nil {
			return left, right, err
		}
		if counts, ok := sourceNumstat(raw)[src.Path]; ok {
			result.Additions, result.Deletions = &counts[0], &counts[1]
		}
	}
	if oldBlob != "" {
		left, err = sourceBlob(ctx, dir, oldBlob)
	}
	if err == nil && newBlob != "" {
		right, err = sourceBlob(ctx, dir, newBlob)
	}
	return left, right, err
}

func readSourceDiff(ctx context.Context, root *os.Root, src c.GitDiffSource) (c.SourceControlDiff, error) {
	result := c.SourceControlDiff{Path: src.Path}
	previous := src.Path
	if src.PreviousPath != nil {
		previous = *src.PreviousPath
	}
	if !sourcePath(src.Path) || !sourcePath(previous) {
		return result, errors.New("Invalid Git diff path")
	}
	dir := root.Name()
	var left, right sourceSnapshot
	var err error
	switch src.Kind {
	case "status":
		switch src.Area {
		case c.GitDiffAreaCombined:
			left, err = sourceBlob(ctx, dir, "HEAD:"+previous)
			if err == nil {
				right, err = sourceWorking(root, src.Path)
			}
		case "staged":
			left, err = sourceBlob(ctx, dir, "HEAD:"+previous)
			if err == nil {
				right, err = sourceBlob(ctx, dir, ":"+src.Path)
			}
		case "unstaged", "conflict", "untracked":
			if src.Area == "unstaged" {
				left, err = sourceBlob(ctx, dir, ":"+previous)
			}
			if src.Area == "conflict" {
				left, err = sourceBlob(ctx, dir, ":1:"+previous)
			}
			if err == nil {
				right, err = sourceWorking(root, src.Path)
			}
		default:
			return result, errors.New("Unknown Git status area")
		}
	case "commit", "committed":
		ref := src.Commit
		if src.Kind == "committed" {
			ref = src.Target
		}
		oid, verifyErr := sourceCommit(ctx, dir, ref)
		if verifyErr != nil {
			return result, verifyErr
		}
		if src.Kind == "commit" {
			parent, _ := sourceGit(ctx, dir, "rev-parse", "--verify", oid+"^1")
			if p := strings.TrimSpace(parent); p != "" {
				left, err = sourceBlob(ctx, dir, p+":"+previous)
			}
			if err == nil {
				right, err = sourceBlob(ctx, dir, oid+":"+src.Path)
			}
		} else {
			left, right, err = readSourceCommittedSnapshots(ctx, dir, oid, src, &result)
		}
	default:
		return result, errors.New("This Diff source is unavailable")
	}
	if err != nil {
		return result, err
	}
	switch {
	case left.exists && !right.exists:
		result.ChangeType = "deleted"
	case !left.exists && right.exists:
		result.ChangeType = "added"
	default:
		result.ChangeType = "modified"
	}
	switch {
	case left.tooLarge || right.tooLarge || len(left.data)+len(right.data) > sourceDiffLimit:
		result.State = "too-large"
	case !left.exists && !right.exists && src.Area != c.GitDiffAreaCombined:
		result.State = "missing"
	case strings.ContainsRune(left.data, 0) || strings.ContainsRune(right.data, 0) || !utf8.ValidString(left.data) || !utf8.ValidString(right.data):
		result.State = "binary"
	default:
		result.State, result.Original, result.Modified = "text", left.data, right.data
		if src.Kind == "commit" || src.Area == c.GitDiffAreaCombined {
			if stats, ok := sourceSnapshotLineStats(ctx, left.data, right.data); ok {
				result.Additions, result.Deletions = &stats.Additions, &stats.Deletions
			}
		}
	}
	return result, nil
}

func mutateSource(ctx context.Context, root *os.Root, method string, in c.SourceControlRequest) error {
	dir := root.Name()
	run := func(args ...string) error { _, err := sourceGit(ctx, dir, args...); return err }
	switch method {
	case "git.change":
		if in.Action == "discard" {
			return discardSourceChanges(ctx, root, in)
		}
		if len(in.Paths) == 0 {
			switch in.Action {
			case "stage-all":
				return run("add", "-A")
			case "unstage-all":
				if _, err := sourceCommit(ctx, dir, "HEAD"); err != nil {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					return run("rm", "--cached", "--ignore-unmatch", "-r", "--", ".")
				}
				return run("restore", "--staged", "--", ".")
			}
		}
		if len(in.Paths) == 0 {
			return errors.New("Invalid Git change paths")
		}
		paths := make([]string, 0, len(in.Paths))
		seen := make(map[string]bool, len(in.Paths))
		for _, path := range in.Paths {
			if !sourcePath(path) {
				return errors.New("Invalid Git change path")
			}
			if !seen[path] {
				paths = append(paths, path)
				seen[path] = true
			}
		}
		var progress sourceChangeProgress
		write := func(args []string) error { return progress.record(run(args...)) }
		switch in.Action {
		case "stage":
			return runSourcePathBatches(dir, []string{"add", "--"}, paths, write)
		case "unstage":
			if _, err := sourceCommit(ctx, dir, "HEAD"); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return runSourcePathBatches(dir, []string{"rm", "--cached", "--ignore-unmatch", "--"}, paths, write)
			}
			return runSourcePathBatches(dir, []string{"restore", "--staged", "--"}, paths, write)

		}
	case "git.commit":
		message := strings.TrimSpace(in.Message)
		if len(message) == 0 || len(message) > 100000 || strings.ContainsRune(message, 0) {
			return errors.New("Enter a valid commit message")
		}
		if in.All {
			if err := run("add", "-A"); err != nil {
				return err
			}
		}
		args := []string{"commit", "-m", message}
		if in.Amend {
			args = append(args, "--amend")
		}
		if in.Signoff {
			args = append(args, "--signoff")
		}
		return run(args...)
	case "git.createTag":
		if !sourceRef(in.Name) || len(in.Message) > 100000 {
			return errors.New("Invalid Git tag")
		}
		if err := run("check-ref-format", "refs/tags/"+in.Name); err != nil {
			return err
		}
		oid, err := sourceCommit(ctx, dir, in.Commit)
		if err != nil {
			return err
		}
		if message := strings.TrimSpace(in.Message); message != "" {
			return run("tag", "-a", "-m", message, "--", in.Name, oid)
		}
		return run("tag", "--", in.Name, oid)
	case "git.branch":
		if !sourceRef(in.Branch) {
			return errors.New("Invalid Git branch")
		}
		switch in.Action {
		case "create":
			if !sourceRef(in.StartPoint) {
				return errors.New("Invalid Git branch start point")
			}
			if sourceOperation(ctx, dir) != "none" {
				return errors.New("Finish the active Git operation before creating a branch")
			}
			return run("switch", "-c", in.Branch, "--", in.StartPoint)
		case "switch":
			return run("switch", "--", in.Branch)
		case "rename":
			if !sourceRef(in.NewName) {
				return errors.New("Invalid Git branch")
			}
			return run("branch", "-m", "--", in.Branch, in.NewName)
		case "delete":
			return run("branch", "-d", "--", in.Branch)
		case "merge", "rebase":
			return run(in.Action, "--", in.Branch)
		case "set-upstream":
			if !sourceRef(in.Upstream) {
				return errors.New("Invalid upstream")
			}
			return run("branch", "--set-upstream-to="+in.Upstream, "--", in.Branch)
		case "checkout-tracking":
			if sourceOperation(ctx, dir) != "none" {
				return errors.New("Finish the active Git operation before switching branches")
			}
			local := "refs/heads/" + in.Branch
			if err := run("check-ref-format", local); err != nil {
				return errors.New("Invalid Git branch")
			}
			if !sourceRef(in.Upstream) || !strings.HasPrefix(in.Upstream, "refs/remotes/") {
				return errors.New("Select a remote tracking branch")
			}
			if err := run("show-ref", "--verify", "--quiet", in.Upstream); err != nil {
				return errors.New("Select an existing remote tracking branch")
			}
			if symbolic, _ := sourceGit(ctx, dir, "symbolic-ref", "--quiet", in.Upstream); symbolic != "" {
				return errors.New("Select a branch, not a symbolic remote HEAD")
			}
			if run("show-ref", "--verify", "--quiet", local) == nil {
				upstream, err := sourceGit(ctx, dir, "for-each-ref", "--format=%(upstream)", local)
				if err != nil {
					return err
				}
				if strings.TrimSpace(upstream) != in.Upstream {
					return &c.RuntimeError{Code: "GIT_TRACKING_BRANCH_NAME_EXISTS", Message: "A local branch with this name already exists. Choose another name."}
				}
				return run("switch", "--", in.Branch)
			}
			return run("switch", "-c", in.Branch, "--track", "--", in.Upstream)
		case "unset-upstream":
			return run("branch", "--unset-upstream", "--", in.Branch)
		}
	case "git.recover":
		if !slices.Contains([]string{"merge", "rebase", "cherry-pick", "revert"}, in.Operation) ||
			!slices.Contains([]string{"continue", "abort"}, in.Action) || sourceOperation(ctx, dir) != in.Operation {
			return errors.New("The requested Git operation is not in progress")
		}
		return run("-c", "core.editor=true", in.Operation, "--"+in.Action)
	}
	return errors.New("Unsupported Git operation")
}

func exportSourcePatch(ctx context.Context, root *os.Root, in c.SourceControlRequest) (c.SourceControlPatch, error) {
	unavailable := func(reason string) (c.SourceControlPatch, error) {
		return c.SourceControlPatch{State: "unavailable", Reason: reason}, nil
	}
	src := in.Source
	if src.Kind == "chat-activity" || in.Collection == "turn" {
		return unavailable("historical")
	}
	dir := root.Name()
	flags := []string{"--no-ext-diff", "--no-textconv", "--binary", "--full-index", "--no-color", "--src-prefix=a/", "--dst-prefix=b/"}
	base := append([]string{"diff"}, flags...)
	paths := []string{}
	if in.Collection == "" {
		if !sourcePath(src.Path) {
			return unavailable("failed")
		}
		paths = append(paths, src.Path)
		if src.PreviousPath != nil {
			if !sourcePath(*src.PreviousPath) {
				return unavailable("failed")
			}
			paths = append(paths, *src.PreviousPath)
		}
	}
	var calls [][]string
	switch {
	case in.Collection == "staged":
		calls = append(calls, append(slices.Clone(base), "--cached", "--"))
	case in.Collection == "uncommitted":
		status, err := readSourceStatus(ctx, dir)
		if err != nil {
			return unavailable("failed")
		}
		baseline := ""
		if status.Head != nil {
			baseline = *status.Head
		} else if empty, err := sourceGit(ctx, dir, "hash-object", "-t", "tree", "--stdin"); err == nil {
			baseline = strings.TrimSpace(empty)
		}
		if baseline == "" {
			return unavailable("failed")
		}
		calls = append(calls, append(slices.Clone(base), baseline, "--"))
		for _, entry := range status.Entries {
			if entry.Area == "conflict" {
				return unavailable("conflict")
			}
			if entry.Area == "untracked" && sourcePath(entry.Path) {
				calls = append(calls, append(slices.Clone(base), "--no-index", "--", os.DevNull, entry.Path))
			}
		}
	case src.Kind == "status":
		switch src.Area {
		case "staged":
			calls = append(calls, append(append(slices.Clone(base), "--cached", "--"), paths...))
		case "unstaged":
			calls = append(calls, append(append(slices.Clone(base), "--"), paths...))
		case "untracked":
			calls = append(calls, append(slices.Clone(base), "--no-index", "--", os.DevNull, src.Path))
		case "conflict":
			return unavailable("conflict")
		default:
			return unavailable("failed")
		}
	case src.Kind == "commit":
		oid, err := sourceCommit(ctx, dir, src.Commit)
		if err != nil {
			return unavailable("failed")
		}
		parent, _ := sourceCommit(ctx, dir, oid+"^1")
		args := append(slices.Clone(base), parent, oid, "--")
		if parent == "" {
			args = append(append([]string{"diff-tree", "--no-commit-id", "--root", "-r", "-p"}, flags...), oid, "--")
		}
		calls = append(calls, append(args, paths...))
	case src.Kind == "committed":
		oid, err := sourceCommit(ctx, dir, src.Target)
		if err != nil {
			return unavailable("failed")
		}
		baseOID, err := sourceGit(ctx, dir, "merge-base", "--", oid, "HEAD")
		if err != nil {
			return unavailable("failed")
		}
		calls = append(calls, append(append(base, strings.TrimSpace(baseOID), "HEAD", "--"), paths...))
	default:
		return unavailable("failed")
	}
	var patch bytes.Buffer
	for _, args := range calls {
		data, err := sourceGit(ctx, dir, args...)
		if errors.Is(err, errProjectCommandOutputLimit) || len(data)+patch.Len() > sourceDiffLimit {
			return unavailable("tooLarge")
		}
		if err != nil {
			var exit *exec.ExitError
			if !slices.Contains(args, "--no-index") || !errors.As(err, &exit) || exit.ExitCode() != 1 {
				return unavailable("failed")
			}
		}
		patch.WriteString(data)
	}
	if patch.Len() == 0 {
		return unavailable("empty")
	}
	return c.SourceControlPatch{State: "ready", Patch: patch.String()}, nil
}

// sourceRelatedWorktrees only shares remote remaps with worktrees that use the
// same Git common directory, never with a clone on a different execution host.
func (s *SourceControlService) sourceRelatedWorktrees(ctx context.Context, id, common string) []string {
	ids := []string{id}
	owner, err := s.files.storage.GetWorktree(id)
	if err != nil || owner == nil {
		return ids
	}
	projects, err := s.files.storage.ListProjects()
	if err != nil {
		return ids
	}
	for _, project := range projects {
		if project.Project.ID != owner.ProjectID {
			continue
		}
		for _, worktree := range project.Worktrees {
			if worktree.ID == id || worktree.Availability != "available" {
				continue
			}
			binding, err := s.files.storage.ResolveWorktreeBinding(worktree.ID)
			if err != nil || binding == nil || binding.Host.Kind != "local" {
				continue
			}
			value, err := sourceGit(ctx, worktree.Path, "rev-parse", "--path-format=absolute", "--git-common-dir")
			if err != nil {
				continue
			}
			canonical, err := filepath.EvalSymlinks(strings.TrimSpace(value))
			if err == nil && canonical == common {
				ids = append(ids, worktree.ID)
			}
		}
	}
	return ids
}

func (s *SourceControlService) attachSourceWorktrees(id string, branches []c.SourceControlBranch, divergence bool) {
	owner, err := s.files.storage.GetWorktree(id)
	paths := map[string]string{}
	if err == nil && owner != nil {
		if projects, err := s.files.storage.ListProjects(); err == nil {
			for _, project := range projects {
				if project.Project.ID != owner.ProjectID {
					continue
				}
				for _, worktree := range project.Worktrees {
					if worktree.Availability != "available" {
						continue
					}
					binding, err := s.files.storage.ResolveWorktreeBinding(worktree.ID)
					if err != nil || binding == nil || binding.Host.Kind != "local" {
						continue
					}
					if path, err := filepath.EvalSymlinks(worktree.Path); err == nil {
						paths[path] = worktree.ID
					}
				}
			}
		}
	}
	for i := range branches {
		row := &branches[i]
		if !divergence {
			row.Ahead, row.Behind = nil, nil
		}
		if row.WorktreePath == "" {
			continue
		}
		if path, err := filepath.EvalSymlinks(row.WorktreePath); err == nil {
			if id, ok := paths[path]; ok {
				row.CheckedOutWorktreeID = &id
			}
		}
	}
}

// Updating the cached Git revision cannot change primary worktree ownership.
func (s *SQLiteStorage) recordSourceWorktreeRevision(ctx context.Context, id string, status c.SourceControlStatus) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.conn.ExecContext(ctx, `UPDATE worktrees SET branch=?,head=? WHERE id=? AND (branch IS NOT ? OR head IS NOT ?)`, status.Branch, status.Head, id, status.Branch, status.Head)
	return err
}
