package main

import (
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo/ui/editor"
)

// A change is drawn line by line, so its size matters rather than the file's.
const (
	// One file beyond these shows only its line counts.
	diffFileLines = 15_000
	diffFileBytes = 3 << 20
	diffLineBytes = 1 << 20
	// A Diff beyond these shows one file at a time.
	diffReviewFiles = 128
	diffReviewLines = 9_000
	diffReviewBytes = 12 << 20
	// diffEditBytes bounds the patch of one edit shown within a Chat.
	diffEditBytes = 1 << 20
)

// diffChangeSize measures the lines that a Diff adds and deletes.
type diffChangeSize struct {
	added, deleted, bytes, longest int
}

func (s *diffChangeSize) count(line string) {
	s.bytes += len(line)
	s.longest = max(s.longest, len(line))
}

func (s diffChangeSize) tooLarge() bool {
	return s.added+s.deleted > diffFileLines || s.bytes > diffFileBytes || s.longest > diffLineBytes
}

// patchChangeSize measures a unified patch, with or without its file header.
func patchChangeSize(patch string) diffChangeSize {
	var size diffChangeSize
	hunk := false
	for line := range strings.SplitSeq(patch, "\n") {
		switch {
		case strings.HasPrefix(line, "@@"):
			hunk = true
		case hunk && strings.HasPrefix(line, "+"):
			size.added++
			size.count(line[1:])
		case hunk && strings.HasPrefix(line, "-"):
			size.deleted++
			size.count(line[1:])
		}
	}
	return size
}

// measureSourceDiff compares the two versions, which can take long: call it off
// the main thread.
func measureSourceDiff(result *c.SourceControlDiff) diffChangeSize {
	if result.State == "patch" {
		return patchChangeSize(result.Patch)
	}
	if result.State != "text" {
		return diffChangeSize{}
	}
	state := editor.DiffState{Old: editor.NewBuffer(result.Original), New: editor.NewBuffer(result.Modified)}
	old, current := state.Old.Snapshot(), state.New.Snapshot()
	var size diffChangeSize
	size.added, size.deleted = state.Stats()
	for _, hunk := range state.Hunks() {
		for i := hunk.OldStart; i < min(hunk.OldEnd, old.LineCount()); i++ {
			size.count(old.Line(i))
		}
		for i := hunk.NewStart; i < min(hunk.NewEnd, current.LineCount()); i++ {
			size.count(current.Line(i))
		}
	}
	return size
}

// limitSourceDiff replaces contents too large to draw with their line counts.
func limitSourceDiff(result *c.SourceControlDiff) diffChangeSize {
	size := measureSourceDiff(result)
	if size.tooLarge() {
		result.State, result.Original, result.Modified, result.Patch = "too-large", "", "", ""
		result.Additions, result.Deletions = &size.added, &size.deleted
		size.bytes = 0
	}
	return size
}

// oneAtATime reports whether the Diff is too large to show several files.
func (v *sourceDiffView) oneAtATime() bool {
	if len(v.entries) > diffReviewFiles {
		return true
	}
	lines, bytes := 0, 0
	for _, entry := range v.entries {
		file := v.files[sourceDiffFileKey(entry.GitDiffSource)]
		if file == nil {
			continue
		}
		bytes += file.changedBytes
		if file.result != nil && file.result.State == "too-large" {
			continue // draws a message
		}
		// One still to load that has more lines will draw a message too.
		if stats := sourceDiffStats(entry, file); stats != nil && stats.Additions+stats.Deletions <= diffFileLines {
			lines += stats.Additions + stats.Deletions
		}
	}
	return lines > diffReviewLines || bytes > diffReviewBytes
}

// keepOneOpen closes all but the focused file, or the first when that one is
// closed, and reports whether it closed any.
func (v *sourceDiffView) keepOneOpen() bool {
	kept := ""
	if file := v.files[v.focused]; file != nil && file.open {
		kept = v.focused
	}
	closed := false
	for _, entry := range v.entries {
		key := sourceDiffFileKey(entry.GitDiffSource)
		file := v.files[key]
		if file == nil || !file.open || key == kept {
			continue
		}
		if kept == "" {
			kept = key
			continue
		}
		file.open = false
		closed = true
		if v.findFile == key {
			v.findFile = ""
		}
	}
	return closed
}
