package runtime

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// historyEditLimit is how much text the edits of an imported session may hold in memory.
// The files changed after that are listed without their changes.
const historyEditLimit = 256 << 20

// fileEdit is one change of a file as an agent reports it: with the whole file, with the
// replaced texts, or with the path alone.
type fileEdit struct {
	Path         string `json:"path"`
	PreviousPath string `json:"previousPath,omitempty"`
	// The whole file before and after the change. A file that did not exist is empty.
	// Before is nil if the agent does not tell what the change replaced.
	Before *string `json:"before,omitempty"`
	After  *string `json:"after,omitempty"`
	// The replaced texts in order. What the file holds is read from the disk.
	Parts []textEdit `json:"parts,omitempty"`
}

// textEdit replaced Old with New, which begins at the start of a line of the new file.
type textEdit struct {
	Line int    `json:"line"`
	Old  string `json:"old"`
	New  string `json:"new"`
}

func (e fileEdit) pathOnly() bool { return e.Before == nil && e.After == nil && len(e.Parts) == 0 }

// turnFile is what a turn did to a file, from all of its edits. The net change is known
// once the file is known as it was before the first edit and after the last one.
type turnFile struct {
	previous      string // The path before the turn, if the file was renamed.
	before, after *string
	parts         []textEdit           // Undone together, they give before.
	settled       bool                 // No later edit can tell more about before.
	evidence      []storedTurnEvidence // Of the file as it is now; none if nothing changed.
}

// record adds an edit of the file at a path in root.
func (f *turnFile) record(root, path string, edit fileEdit) {
	if len(edit.Parts) == 0 {
		if !f.settled && f.before == nil {
			f.before = withLineFeeds(edit.Before)
		}
		f.after, f.settled, f.parts = withLineFeeds(edit.After), true, nil
		return
	}
	f.after = readEditedFile(root, path)
	if f.settled {
		return
	}
	f.parts = append(f.parts, edit.Parts...)
	if f.after == nil {
		return
	}
	// The disk can already hold an edit that is reported only later, when several run at
	// once. Undoing all of them each time gives the right text after the last report.
	if before, ok := undoTextEdits(*f.after, f.parts); ok {
		f.before = &before
	}
}

// diff is the net change of the file, or none if the turn undid its own edits.
func (f *turnFile) diff(path string) []c.SourceControlDiff {
	diff := c.SourceControlDiff{Path: path, PreviousPath: f.previous, State: "missing"}
	if f.before == nil || f.after == nil {
		return []c.SourceControlDiff{diff}
	}
	if *f.before == *f.after && *f.after != "" && f.previous == "" {
		return nil
	}
	if len(*f.before)+len(*f.after) > sourceDiffLimit {
		diff.State = "too-large"
		return []c.SourceControlDiff{diff}
	}
	diff.State, diff.Original, diff.Modified = "text", *f.before, *f.after
	diff.Additions, diff.Deletions = changedLines(diff.Original, diff.Modified)
	return []c.SourceControlDiff{diff}
}

// withLineFeeds returns a text with line feeds alone as line ends. Agents differ in whether
// they report the carriage returns of a file.
func withLineFeeds(text *string) *string {
	if text == nil {
		return nil
	}
	return new(strings.ReplaceAll(*text, "\r\n", "\n"))
}

// readEditedFile reads a text file in root, with line feeds alone as line ends. It is
// nil if there is none, or if the file is too large or not a text.
func readEditedFile(root, path string) *string {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil
	}
	defer func() { _ = dir.Close() }()
	file, err := sourceWorking(dir, path)
	if err != nil || !file.exists || file.symlink || file.tooLarge || !utf8.ValidString(file.data) || strings.Contains(file.data, "\x00") {
		return nil
	}
	return withLineFeeds(&file.data)
}

// undoTextEdits returns a text as it was before edits, the last of which gave the text.
func undoTextEdits(text string, edits []textEdit) (string, bool) {
	for _, edit := range slices.Backward(edits) {
		at := 0
		for range edit.Line - 1 {
			next := strings.IndexByte(text[at:], '\n')
			if next < 0 {
				return "", false
			}
			at += next + 1
		}
		was, is := strings.ReplaceAll(edit.Old, "\r\n", "\n"), strings.ReplaceAll(edit.New, "\r\n", "\n")
		if !strings.HasPrefix(text[at:], is) {
			return "", false
		}
		text = text[:at] + was + text[at+len(is):]
	}
	return text, true
}

var patchHunk = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`)

// patchTextEdits reads the hunks of a file's unified patch.
func patchTextEdits(patch string) []textEdit {
	var edits []textEdit
	last := "" // The mark of the line before.
	for line := range strings.Lines(patch) {
		if hunk := patchHunk.FindStringSubmatch(line); hunk != nil {
			first, _ := strconv.Atoi(hunk[1])
			if hunk[2] == "0" {
				first++ // An empty side is named by the line before it.
			}
			edits = append(edits, textEdit{Line: first})
			continue
		}
		if len(edits) == 0 {
			continue
		}
		edit, mark, text := &edits[len(edits)-1], line[:1], line[1:]
		if mark == "\\" { // The line before has no line feed at its end.
			if last != "+" {
				edit.Old = strings.TrimSuffix(edit.Old, "\n")
			}
			if last != "-" {
				edit.New = strings.TrimSuffix(edit.New, "\n")
			}
			continue
		}
		if mark != "+" {
			edit.Old += text
		}
		if mark != "-" {
			edit.New += text
		}
		last = mark
	}
	return edits
}

// changedLines counts the lines that the shortest way from one text to another adds and
// removes. It gives up on texts that differ too much to compare quickly.
func changedLines(before, after string) (added, deleted *int) {
	from, to := slices.Collect(strings.Lines(before)), slices.Collect(strings.Lines(after))
	if len(from) == 0 || len(to) == 0 {
		return new(len(to)), new(len(from))
	}
	const most = 10_000
	// reach holds, per diagonal, how far into the first text a number of changes leads.
	reach := make([]int, 2*min(most, len(from)+len(to))+3)
	middle := len(reach) / 2
	for changes := range middle {
		for diagonal := -changes; diagonal <= changes; diagonal += 2 {
			at := middle + diagonal
			x := 0
			if diagonal == -changes || diagonal != changes && reach[at-1] < reach[at+1] {
				x = reach[at+1]
			} else {
				x = reach[at-1] + 1
			}
			for x < len(from) && x-diagonal < len(to) && from[x] == to[x-diagonal] {
				x++
			}
			reach[at] = x
			if x >= len(from) && x-diagonal >= len(to) {
				plus := (changes + len(to) - len(from)) / 2
				return &plus, new(changes - plus)
			}
		}
	}
	return nil, nil
}
