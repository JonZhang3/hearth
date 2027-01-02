package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// turnPatchFiles indexes only Provider-owned evidence. It never opens paths
// supplied by the provider or reconstructs a past turn from the worktree. A file
// outside the worktree has its full path.
func turnPatchFiles(patch string) []c.SourceControlDiff {
	files := []c.SourceControlDiff{}

	for _, section := range strings.Split("\n"+patch, "\ndiff --git ")[1:] {
		section = "diff --git " + section
		heading, body, _ := strings.Cut(section, "\n")
		var oldPath, newPath string
		for line := range strings.SplitSeq(body, "\n") {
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
		named := func(path string) bool { return sourcePath(path) || filepath.IsAbs(path) }
		if !named(path) {
			continue
		}
		previous := ""
		if named(oldPath) && oldPath != path {
			previous = oldPath
		}
		if len(section) > sourceDiffLimit {
			files = append(files, c.SourceControlDiff{Path: path, PreviousPath: previous, State: "too-large"})
		} else if strings.Contains(body, "\nGIT binary patch") || strings.HasPrefix(body, "Binary files ") || strings.Contains(body, "\nBinary files ") {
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
	list := in.Collection == "turn"
	latest := list && src.TurnID == nil // The tab follows the Chat instead of naming a turn.
	if src.ThreadID == "" || !latest && (src.TurnID == nil || *src.TurnID == "" || src.ActivityID == "") {
		return nil, errors.New("Chat turn identity required")
	}
	storage := s.files.storage
	storage.mu.Lock()
	thread, err := storage.chatThreadLocked(src.ThreadID)
	storage.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if thread.WorktreeID != in.WorktreeID {
		return nil, errors.New("Chat does not belong to this Worktree")
	}
	if latest {
		turn, err := storage.latestChangedTurn(ctx, src.ThreadID)
		if err != nil || turn == "" {
			return []c.SourceControlDiffEntry{}, err
		}
		src.TurnID, src.ActivityID = &turn, "turn:"+turn
	}
	persisted, found, err := storage.readStoredTurnEvidence(ctx, in.WorktreeID, src, list)
	if err != nil {
		return nil, err
	}
	if found {
		// A Chat continued from an earlier message can have nothing but expired turns.
		if latest && !slices.ContainsFunc(persisted, func(file c.SourceControlDiff) bool { return file.State != c.SourceControlDiffExpired }) {
			return []c.SourceControlDiffEntry{}, nil
		}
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
	files := slices.DeleteFunc(turnPatchFiles(patch), func(file c.SourceControlDiff) bool { return !sourcePath(file.Path) })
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
	return c.SourceControlDiff{Path: src.Path, Checkout: src.Checkout, State: "missing"}, nil
}

func sourceTurnEntries(src c.GitDiffSource, files []c.SourceControlDiff) []c.SourceControlDiffEntry {
	entries := make([]c.SourceControlDiffEntry, 0, len(files))
	for _, file := range files {
		entry := src
		entry.Path, entry.Checkout = file.Path, file.Checkout
		if file.PreviousPath != "" {
			entry.PreviousPath = &file.PreviousPath
		} else {
			entry.PreviousPath = nil
		}
		entries = append(entries, c.SourceControlDiffEntry{GitDiffSource: entry, Additions: file.Additions, Deletions: file.Deletions})
	}
	return entries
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
	if thread.WorktreeID != in.WorktreeID {
		return nil, errors.New("Chat does not belong to this Worktree")
	}
	summaries := make([]c.SourceControlTurnSummary, 0, len(in.TurnIDs))
	for _, turn := range in.TurnIDs {
		files, found, err := storage.readStoredTurnEvidence(ctx, in.WorktreeID, c.GitDiffSource{ThreadID: in.ThreadID, TurnID: &turn}, true)
		if err != nil {
			return nil, err
		}
		summary := c.SourceControlTurnSummary{TurnID: turn, State: "unavailable", Files: []c.SourceControlDiff{}}
		if found {
			summary.State = "ready"
			summary.Files = files
			// Chats from before may hold turns that are known only in part.
			if slices.ContainsFunc(files, func(file c.SourceControlDiff) bool { return !turnFileExact(file) }) {
				summary.State, summary.Files = "partial", []c.SourceControlDiff{}
			}
		}
		summaries = append(summaries, summary)
	}
	return summaries, nil
}
