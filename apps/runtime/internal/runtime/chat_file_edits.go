package runtime

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// historyEditLimit is how much text the edits of an imported session may hold in memory.
// Beyond it, a new turn drops the texts of the turns before it, whose files are then listed
// without line counts, and a single larger turn has its later files listed without changes.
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
	// Trimmed tells that both texts lack the indentation that all their lines share.
	Trimmed bool `json:"trimmed,omitempty"`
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

// replacesUnknown tells that an edit gave the whole new text, but not what it replaced.
func (f *turnFile) replacesUnknown() bool { return f.settled && f.before == nil && f.after != nil }

// record adds an edit of the file, which read returns as it is now.
func (f *turnFile) record(read func() *string, edit fileEdit) {
	if len(edit.Parts) == 0 {
		if !f.settled && f.before == nil {
			f.before = withLineFeeds(edit.Before)
		}
		f.after, f.settled, f.parts = withLineFeeds(edit.After), true, nil
		return
	}
	f.after = read()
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
func (f *turnFile) diff(place turnPlace) []c.SourceControlDiff {
	diff := c.SourceControlDiff{Path: place.path, Checkout: place.checkout, PreviousPath: f.previous, State: "missing"}
	if f.before == nil || f.after == nil {
		return []c.SourceControlDiff{diff}
	}
	if *f.before == *f.after && *f.after != "" && f.previous == "" {
		return nil
	}
	patch := unifiedDiff(*f.before, *f.after, 1, 1)
	switch {
	case len(*f.before)+len(*f.after) <= sourceDiffLimit:
		// The whole texts let the unchanged lines be shown as well.
		diff.State, diff.Original, diff.Modified = "text", *f.before, *f.after
	case len(patch) <= sourceDiffLimit:
		diff.State, diff.Patch = "patch", patch
	default:
		diff.State = "too-large"
		return []c.SourceControlDiff{diff}
	}
	added, deleted := 0, 0
	for line := range strings.Lines(patch) {
		switch line[0] {
		case '+':
			added++
		case '-':
			deleted++
		}
	}
	diff.Additions, diff.Deletions = &added, &deleted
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
		if edit.Trimmed {
			indent := missingIndent(text[at:], is)
			was, is = indentLines(was, indent), indentLines(is, indent)
		}
		if !strings.HasPrefix(text[at:], is) {
			return "", false
		}
		text = text[:at] + was + text[at+len(is):]
	}
	return text, true
}

// missingIndent is the indentation that the first line of a trimmed text with something in
// it has in the file, where the text begins.
func missingIndent(file, trimmed string) string {
	for line := range strings.Lines(trimmed) {
		in, rest, _ := strings.Cut(file, "\n")
		if line = strings.TrimSuffix(line, "\n"); strings.TrimSpace(line) != "" {
			if indent, ok := strings.CutSuffix(in, line); ok && strings.TrimSpace(indent) == "" {
				return indent
			}
			return ""
		}
		file = rest
	}
	return ""
}

// indentLines puts an indentation before each line that has something in it.
func indentLines(text, indent string) string {
	var indented strings.Builder
	for line := range strings.Lines(text) {
		if strings.TrimSpace(line) != "" {
			indented.WriteString(indent)
		}
		indented.WriteString(line)
	}
	return indented.String()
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

// lineChange is a run of lines that others replaced: those from oldStart up to oldEnd of
// one text by those from newStart up to newEnd of the other.
type lineChange struct{ oldStart, oldEnd, newStart, newEnd int }

// lineChanges is the shortest way from one text to another, in order. Texts that differ
// too much to compare quickly give one change from the first difference to the last.
func lineChanges(before, after []string) []lineChange {
	// The search needs memory for the square of this number.
	const most = 3000
	start := 0
	for start < len(before) && start < len(after) && before[start] == after[start] {
		start++
	}
	oldEnd, newEnd := len(before), len(after)
	for oldEnd > start && newEnd > start && before[oldEnd-1] == after[newEnd-1] {
		oldEnd--
		newEnd--
	}
	whole := []lineChange{{start, oldEnd, start, newEnd}}
	if start == oldEnd && start == newEnd {
		return nil
	}
	if start == oldEnd || start == newEnd {
		return whole
	}
	from, to := before[start:oldEnd], after[start:newEnd]
	// reach holds, per diagonal, how far into the first text a number of changes leads,
	// and rounds what it held before each further change.
	reach := make([]int32, 2*min(most, len(from)+len(to))+3)
	middle := len(reach) / 2
	var rounds [][]int32
	// comesFrom is the diagonal that leads farthest onto another one.
	comesFrom := func(reach []int32, middle, diagonal, changes int) int {
		if diagonal == -changes || diagonal != changes && reach[middle+diagonal-1] < reach[middle+diagonal+1] {
			return diagonal + 1 // A line of the second text is added.
		}
		return diagonal - 1
	}
	for changes := range middle {
		rounds = append(rounds, slices.Clone(reach[middle-changes-1:middle+changes+2]))
		for diagonal := -changes; diagonal <= changes; diagonal += 2 {
			previous := comesFrom(reach, middle, diagonal, changes)
			x := int(reach[middle+previous])
			if previous < diagonal {
				x++
			}
			for x < len(from) && x-diagonal < len(to) && from[x] == to[x-diagonal] {
				x++
			}
			reach[middle+diagonal] = int32(x)
			if x < len(from) || x-diagonal < len(to) {
				continue
			}
			// Follow the way back, and join the changes that touch.
			var found []lineChange
			for ; changes > 0; changes-- {
				round := rounds[changes]
				previous := comesFrom(round, changes+1, diagonal, changes)
				x := int(round[changes+1+previous])
				step := lineChange{x, x, x - previous, x - previous}
				if previous < diagonal {
					step.oldEnd++
				} else {
					step.newEnd++
				}
				if last := len(found) - 1; last >= 0 && found[last].oldStart == step.oldEnd && found[last].newStart == step.newEnd {
					found[last].oldStart, found[last].newStart = step.oldStart, step.newStart
				} else {
					found = append(found, step)
				}
				diagonal = previous
			}
			slices.Reverse(found)
			for i := range found {
				found[i] = lineChange{found[i].oldStart + start, found[i].oldEnd + start, found[i].newStart + start, found[i].newEnd + start}
			}
			return found
		}
	}
	return whole
}

// unifiedDiff describes the change from one text to another as the hunks of a unified
// patch, with the lines around each change. The texts begin at the lines oldLine and
// newLine of the file.
func unifiedDiff(before, after string, oldLine, newLine int) string {
	const context = 3 // Unchanged lines shown around a change.
	old, new := slices.Collect(strings.Lines(before)), slices.Collect(strings.Lines(after))
	var patch strings.Builder
	write := func(mark string, lines []string) {
		for _, line := range lines {
			patch.WriteString(mark + line)
			if !strings.HasSuffix(line, "\n") {
				patch.WriteString("\n\\ No newline at end of file\n")
			}
		}
	}
	first := func(line, count int) int { // An empty side is named by the line before it.
		if count == 0 {
			line--
		}
		return line
	}
	changes := lineChanges(old, new)
	for len(changes) > 0 {
		// Changes whose surroundings touch share a hunk.
		count := 1
		for count < len(changes) && changes[count].oldStart-changes[count-1].oldEnd <= 2*context {
			count++
		}
		hunk, last := changes[:count], changes[count-1]
		changes = changes[count:]
		lead, tail := min(context, hunk[0].oldStart), min(context, len(old)-last.oldEnd)
		at, newAt := hunk[0].oldStart-lead, hunk[0].newStart-lead
		oldCount, newCount := last.oldEnd+tail-at, last.newEnd+tail-newAt
		fmt.Fprintf(&patch, "@@ -%d,%d +%d,%d @@\n", first(oldLine+at, oldCount), oldCount, first(newLine+newAt, newCount), newCount)
		for _, change := range hunk {
			write(" ", old[at:change.oldStart])
			write("-", old[change.oldStart:change.oldEnd])
			write("+", new[change.newStart:change.newEnd])
			at = change.oldEnd
		}
		write(" ", old[at:at+tail])
	}
	return patch.String()
}
