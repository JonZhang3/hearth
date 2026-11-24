package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// turnPatchFiles indexes only Provider-owned evidence. It never opens paths
// supplied by the provider or reconstructs a past turn from the worktree.
func turnPatchFiles(patch string) []c.SourceControlDiff {
	files := []c.SourceControlDiff{}
	if len(patch) > sourceDiffLimit {
		return files
	}
	for _, section := range strings.Split("\n"+patch, "\ndiff --git ")[1:] {
		section = "diff --git " + section
		heading, body, _ := strings.Cut(section, "\n")
		var oldPath, newPath string
		for _, line := range strings.Split(body, "\n") {
			if strings.HasPrefix(line, "@@") {
				break
			}
			switch {
			case strings.HasPrefix(line, "--- "):
				oldPath = turnPatchPath(line[4:], "a/")
			case strings.HasPrefix(line, "+++ "):
				newPath = turnPatchPath(line[4:], "b/")
			case strings.HasPrefix(line, "rename from "):
				oldPath = turnPatchPath(line[12:], "")
			case strings.HasPrefix(line, "rename to "):
				newPath = turnPatchPath(line[10:], "")
			}
		}
		path := newPath
		if path == "" {
			path = oldPath
		}
		if path == "" {
			if i := strings.LastIndex(heading, " b/"); i >= 0 {
				path = turnPatchPath(heading[i+1:], "b/")
			} else if i := strings.LastIndex(heading, " \"b/"); i >= 0 {
				path = turnPatchPath(heading[i+1:], "b/")
			}
		}
		if !sourcePath(path) {
			continue
		}
		previous := ""
		if sourcePath(oldPath) && oldPath != path {
			previous = oldPath
		}
		if strings.Contains(body, "\nGIT binary patch") || strings.HasPrefix(body, "Binary files ") || strings.Contains(body, "\nBinary files ") {
			files = append(files, c.SourceControlDiff{Path: path, PreviousPath: previous, State: "binary"})
		} else {
			added, deleted := 0, 0
			hunk := false
			for line := range strings.SplitSeq(body, "\n") {
				switch {
				case strings.HasPrefix(line, "@@ "):
					hunk = true
				case hunk && strings.HasPrefix(line, "+"):
					added++
				case hunk && strings.HasPrefix(line, "-"):
					deleted++
				}
			}
			files = append(files, c.SourceControlDiff{Path: path, PreviousPath: previous, State: "patch", Patch: strings.TrimSuffix(section, "\n") + "\n", Additions: &added, Deletions: &deleted})
		}
	}
	return files
}

func turnPatchPath(value, prefix string) string {
	value, _, _ = strings.Cut(value, "\t")
	if strings.HasPrefix(value, "\"") {
		if decoded, err := strconv.Unquote(value); err == nil {
			value = decoded
		} else {
			return ""
		}
	}
	if value == "/dev/null" {
		return ""
	}
	return strings.TrimPrefix(value, prefix)
}

func (s *SourceControlService) readTurnDiff(ctx context.Context, in c.SourceControlRequest) (any, error) {
	src := in.Source
	if src.ThreadID == "" || src.TurnID == nil || *src.TurnID == "" || src.ActivityID == "" {
		return nil, errors.New("Chat turn identity required")
	}
	storage := s.files.storage
	storage.mu.Lock()
	thread, err := storage.chatThreadLocked(src.ThreadID)
	storage.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if thread.WorkspaceID != in.WorkspaceID {
		return nil, errors.New("Chat does not belong to this Workspace")
	}
	list := in.Collection == "turn"
	persisted, found, err := storage.readStoredTurnEvidence(ctx, in.WorkspaceID, src, list)
	if err != nil {
		return nil, err
	}
	if found {
		if list {
			return sourceTurnEntries(src, persisted), nil
		}
		if len(persisted) > 0 && persisted[0].State != "missing" {
			return persisted[0], nil
		}
	}
	var raw string
	storage.mu.Lock()
	err = storage.conn.QueryRowContext(ctx, `SELECT snapshot_json FROM chat_activities WHERE thread_id=? AND activity_id=? AND json_extract(snapshot_json,'$.logicalTurnId')=? AND json_extract(snapshot_json,'$.eventType')='codex.diff.updated'`, src.ThreadID, src.ActivityID, *src.TurnID).Scan(&raw)
	storage.mu.Unlock()
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	var activity c.ChatActivity
	if raw != "" && json.Unmarshal([]byte(raw), &activity) != nil {
		return nil, errors.New("Stored turn evidence is invalid")
	}
	patch, _ := activity.Payload["patch"].(string)
	if patch == "" {
		if params, ok := activity.Payload["params"].(map[string]any); ok {
			patch, _ = params["diff"].(string)
		}
	}
	files := turnPatchFiles(patch)
	if list {
		if count, _ := activity.Payload["fileCount"].(float64); count > 0 && len(files) == 0 {
			return nil, errors.New("Stored turn evidence is unavailable")
		}
		return sourceTurnEntries(src, files), nil
	}
	for _, file := range files {
		if file.Path == src.Path {
			if stored, ok := activity.Payload["snapshots"].(map[string]any); ok {
				if snapshot, ok := stored[src.Path]; ok {
					raw, err := json.Marshal(snapshot)
					var value c.SourceControlDiff
					if err == nil && json.Unmarshal(raw, &value) == nil && value.Path == src.Path && value.State == "text" {
						return value, nil
					}
				}
			}
			return file, nil
		}
	}
	return c.SourceControlDiff{Path: src.Path, State: "missing"}, nil
}

type sourceTurnBaseline struct {
	root, head string
	dirty      map[string]sourceSnapshot
}

// sourceStatusPaths lists every current and previous path in porcelain v1 -z
// status output.
func sourceStatusPaths(out string) []string {
	var paths []string
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		row := fields[i]
		if len(row) < 4 {
			continue
		}
		xy := row[:2]
		paths = append(paths, row[3:])
		if strings.ContainsAny(xy, "RC") && i+1 < len(fields) {
			i++
			paths = append(paths, fields[i])
		}
	}
	return paths
}

// captureSourceTurnBaseline samples only the state visible before this turn is
// dispatched. Clean files use the pinned commit; dirty pre-images are copied.
func captureSourceTurnBaseline(ctx context.Context, path string) *sourceTurnBaseline {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil
	}
	defer func() { _ = root.Close() }()
	// The baseline needs only HEAD and the changed paths. Read them together
	// rather than the full status, which also asks for branch, upstream,
	// operation and line counts in sequence.
	var prefix, status, head string
	var prefixErr, statusErr, headErr error
	var wait sync.WaitGroup
	wait.Go(func() { prefix, prefixErr = sourceGit(ctx, path, "rev-parse", "--show-prefix") })
	wait.Go(func() {
		status, statusErr = sourceGit(ctx, path, "--no-optional-locks", "status", "--porcelain=v1", "-z", "--untracked-files=all")
	})
	wait.Go(func() { head, headErr = sourceGit(ctx, path, "rev-parse", "--verify", "HEAD") })
	wait.Wait()
	if prefixErr != nil || strings.TrimSpace(prefix) != "" || statusErr != nil {
		return nil
	}
	baseline := &sourceTurnBaseline{root: path, dirty: map[string]sourceSnapshot{}}
	if headErr == nil {
		baseline.head = strings.TrimSpace(head)
	}
	left := 1200000
	for _, name := range sourceStatusPaths(status) {
		if !sourcePath(name) {
			continue
		}
		if _, known := baseline.dirty[name]; known {
			continue
		}
		baseline.dirty[name] = sourceSnapshot{tooLarge: true}
		if ctx.Err() != nil || left <= 0 {
			continue
		}
		if f, err := sourceWorking(root, name); err == nil && !f.tooLarge && len(f.data) <= left {
			baseline.dirty[name] = f
			left -= len(f.data)
		}
	}
	return baseline
}

// settle applies the Provider's net patch to the captured pre-image in a
// scratch directory and checks the exact post-image against the end-of-turn
// worktree. Uncertain files retain the patch alone.
func (b *sourceTurnBaseline) settle(patch string) map[string]c.SourceControlDiff {
	result := map[string]c.SourceControlDiff{}
	if b == nil || len(patch) > sourceDiffLimit {
		return result
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	root, err := os.OpenRoot(b.root)
	if err != nil {
		return result
	}
	defer func() { _ = root.Close() }()
	left := 1200000
	for _, file := range turnPatchFiles(patch) {
		if ctx.Err() != nil || left <= 0 {
			break
		}
		if file.State != "patch" {
			continue
		}
		previous := file.Path
		if file.PreviousPath != "" {
			previous = file.PreviousPath
		}
		if !sourcePath(previous) {
			continue
		}
		pre, known := b.dirty[previous]
		if !known && b.head != "" {
			pre, err = sourceBlob(ctx, b.root, b.head+":"+previous)
			if err != nil {
				continue
			}
		}
		post, err := sourceWorking(root, file.Path)
		if err != nil || pre.tooLarge || post.tooLarge || len(pre.data)+len(post.data) > left || strings.ContainsRune(pre.data, 0) || strings.ContainsRune(post.data, 0) || !utf8.ValidString(pre.data) || !utf8.ValidString(post.data) {
			continue
		}
		if !verifyTurnPatch(ctx, previous, file, pre, post) {
			continue
		}
		left -= len(pre.data) + len(post.data)
		result[file.Path] = c.SourceControlDiff{Path: file.Path, PreviousPath: file.PreviousPath, State: "text", Original: pre.data, Modified: post.data}
	}
	return result
}

func verifyTurnPatch(ctx context.Context, previous string, file c.SourceControlDiff, pre, post sourceSnapshot) bool {
	// Use sibling paths so a provider path cannot collide with the patch input.
	scratch, err := os.MkdirTemp("", "hearth-turn-evidence-")
	if err != nil {
		return false
	}
	defer func() { _ = os.RemoveAll(scratch) }()
	cwd := filepath.Join(scratch, "worktree")
	if os.Mkdir(cwd, 0700) != nil {
		return false
	}
	if pre.exists {
		filename := filepath.Join(cwd, filepath.FromSlash(previous))
		if os.MkdirAll(filepath.Dir(filename), 0700) != nil || os.WriteFile(filename, []byte(pre.data), 0600) != nil {
			return false
		}
	}
	path := filepath.Join(scratch, "turn.patch")
	if os.WriteFile(path, []byte(file.Patch), 0600) != nil {
		return false
	}
	if _, err = sourceGit(ctx, cwd, "apply", "--whitespace=nowarn", "--", path); err != nil {
		return false
	}
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return false
	}
	defer func() { _ = root.Close() }()
	check, err := sourceWorking(root, file.Path)
	return err == nil && !check.tooLarge && check.exists == post.exists && check.data == post.data
}

func sourceTurnEntries(src c.GitDiffSource, files []c.SourceControlDiff) []c.SourceControlDiffEntry {
	entries := make([]c.SourceControlDiffEntry, 0, len(files))
	for _, file := range files {
		entry := src
		entry.Path = file.Path
		if file.PreviousPath != "" {
			entry.PreviousPath = &file.PreviousPath
		} else {
			entry.PreviousPath = nil
		}
		entries = append(entries, c.SourceControlDiffEntry{GitDiffSource: entry, Additions: file.Additions, Deletions: file.Deletions})
	}
	return entries
}

// captureEnd computes a full before/after snapshot for Git changes made by
// tools that do not supply a Provider patch. It is called before settling the
// turn, never from historical reads.
func (b *sourceTurnBaseline) captureEnd() []c.SourceControlDiff {
	if b == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	root, err := os.OpenRoot(b.root)
	if err != nil {
		return nil
	}
	defer func() { _ = root.Close() }()
	status, err := readSourceStatus(ctx, b.root)
	if err != nil {
		return nil
	}
	paths := map[string]bool{}
	for path := range b.dirty {
		paths[path] = true
	}
	for _, entry := range status.Entries {
		paths[entry.Path] = true
		if entry.PreviousPath != "" {
			paths[entry.PreviousPath] = true
		}
	}
	if status.Head != nil && b.head != *status.Head {
		var args []string
		if b.head == "" {
			args = []string{"diff-tree", "--root", "--no-commit-id", "-r", "--name-only", "-z", *status.Head, "--"}
		} else {
			args = []string{"diff", "--name-only", "-z", b.head, *status.Head, "--"}
		}
		if names, err := sourceGit(ctx, b.root, args...); err == nil {
			for _, name := range strings.Split(names, "\x00") {
				if sourcePath(name) {
					paths[name] = true
				}
			}
		}
	}
	names := make([]string, 0, len(paths))
	for path := range paths {
		if sourcePath(path) {
			names = append(names, path)
		}
	}
	slices.Sort(names)
	out := []c.SourceControlDiff{}
	left := 1200000
	for _, path := range names {
		if ctx.Err() != nil || len(out) >= 1000 {
			break
		}
		before, known := b.dirty[path]
		if !known && b.head != "" {
			before, err = sourceBlob(ctx, b.root, b.head+":"+path)
			if err != nil {
				continue
			}
		}
		after, err := sourceWorking(root, path)
		if err != nil {
			continue
		}
		if before.exists == after.exists && !before.tooLarge && !after.tooLarge && before.data == after.data {
			continue
		}
		file := c.SourceControlDiff{Path: path, State: "missing"}
		switch {
		case before.tooLarge || after.tooLarge || len(before.data)+len(after.data) > left:
		case !utf8.ValidString(before.data) || !utf8.ValidString(after.data) || strings.ContainsRune(before.data, 0) || strings.ContainsRune(after.data, 0):
			file.State = "binary"
		default:
			file.State, file.Original, file.Modified = "text", before.data, after.data
			left -= len(before.data) + len(after.data)
			switch {
			case before.exists && !after.exists:
				file.ChangeType = "deleted"
			case !before.exists && after.exists:
				file.ChangeType = "added"
			default:
				file.ChangeType = "modified"
			}
		}
		out = append(out, file)
	}
	// A slow stats query must not shorten the captured file list.
	for i := range out {
		if ctx.Err() != nil {
			break
		}
		file := &out[i]
		if file.State == "text" {
			if stats, ok := sourceSnapshotLineStats(ctx, file.Original, file.Modified); ok {
				file.Additions, file.Deletions = &stats.Additions, &stats.Deletions
			}
		}
	}
	return out
}

func (s *SourceControlService) readTurnSummaries(ctx context.Context, in c.SourceControlRequest) ([]c.SourceControlTurnSummary, error) {
	if in.ThreadID == "" || len(in.TurnIDs) == 0 || len(in.TurnIDs) > 100 {
		return nil, errors.New("Chat turn identities required")
	}
	storage := s.files.storage
	storage.mu.Lock()
	thread, err := storage.chatThreadLocked(in.ThreadID)
	storage.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if thread.WorkspaceID != in.WorkspaceID {
		return nil, errors.New("Chat does not belong to this Workspace")
	}
	summaries := make([]c.SourceControlTurnSummary, 0, len(in.TurnIDs))
	for _, turn := range in.TurnIDs {
		files, found, err := storage.readStoredTurnEvidence(ctx, in.WorkspaceID, c.GitDiffSource{ThreadID: in.ThreadID, TurnID: &turn}, true)
		if err != nil {
			return nil, err
		}
		summary := c.SourceControlTurnSummary{TurnID: turn, State: "unavailable", Files: []c.SourceControlDiff{}}
		if found {
			summary.State = "ready"
			summary.Files = files
			for i := range files {
				if files[i].State != "text" {
					summary.State = "partial"
				}
				if files[i].State == "binary" {
					files[i].State = "missing"
				}
			}
		}
		summaries = append(summaries, summary)
	}
	return summaries, nil
}
