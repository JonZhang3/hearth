package runtime

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

func turnFilePath(root, path string) string {
	if filepath.IsAbs(path) {
		var err error
		path, err = filepath.Rel(root, path)
		if err != nil {
			return ""
		}
	}
	path = filepath.ToSlash(filepath.Clean(path))
	if !sourcePath(path) {
		return ""
	}
	return path
}

// turnCheckout is a checkout beside the Chat's own that a turn may change.
type turnCheckout struct{ id, root string }

// turnPlace is where a changed file is: the checkout, empty for the Chat's own, and the
// path in it.
type turnPlace struct{ checkout, path string }

// mainCheckouts lists the folders of a Worktree's Project other than that Worktree.
func (s *SQLiteStorage) mainCheckouts(ctx context.Context, worktree string) (checkouts []turnCheckout, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(ctx, `SELECT o.id,o.path FROM worktrees w JOIN worktrees o ON o.project_id=w.project_id AND o.id<>w.id
		WHERE w.id=? AND o.is_main_worktree=1 AND o.availability='available'`, worktree)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var checkout turnCheckout
		if err := rows.Scan(&checkout.id, &checkout.root); err != nil {
			return nil, err
		}
		checkouts = append(checkouts, checkout)
	}
	return checkouts, rows.Err()
}

// otherCheckouts lists the checkouts beside a Worktree's own that its Chats may change, by
// every path that leads there: those in the Worktree's folder, behind a link or not, and
// the folders of its Project. The folder a linked Worktree belongs to is one, as an agent
// can leave its Worktree.
func (s *SQLiteStorage) otherCheckouts(ctx context.Context, id string) ([]turnCheckout, error) {
	worktree, err := s.GetWorktree(id)
	if err != nil || worktree == nil || worktree.ProjectID == c.StandaloneProjectID {
		return nil, err
	}
	checkouts, err := s.WorktreeCheckouts(id)
	if err != nil {
		return nil, err
	}
	var others []turnCheckout
	for _, checkout := range checkouts[1:] {
		if info, err := os.Lstat(checkout.Path); err == nil && info.IsDir() {
			others = append(others, turnCheckout{checkout.ID, checkout.Path})
		}
	}
	mains, err := s.mainCheckouts(ctx, id)
	if err != nil {
		return nil, err
	}
	if worktree.Shared() {
		// A Worktree whose folder is gone can't run a Chat, but its history stays readable.
		links, err := folderLinks(filepath.Dir(worktree.Path))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		for _, main := range mains {
			if link := links[accountPathKey(main.root)]; link != "" {
				others = append(others, turnCheckout{main.id, link})
			}
		}
	}
	return append(others, mains...), nil
}

// place finds the checkout of a path that an agent reported, which may be relative to the
// Chat's own. It is empty for a path outside the Project.
func (e *chatExecution) place(path string) turnPlace {
	if path == "" {
		return turnPlace{}
	}
	if own := turnFilePath(e.turnRoot, path); own != "" {
		return turnPlace{path: own}
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(e.turnRoot, path)
	}
	for _, checkout := range e.turnCheckouts {
		if inside := turnFilePath(checkout.root, path); inside != "" {
			return turnPlace{checkout.id, inside}
		}
	}
	return turnPlace{}
}

// beside is the path of a renamed file before the turn in the checkout it is in now, or
// empty if it came from another.
func (e *chatExecution) beside(place turnPlace, previous string) string {
	if from := e.place(previous); from.checkout == place.checkout {
		return from.path
	}
	return ""
}

// readEdited returns the text of a file of a turn as it is now, or nil.
func (e *chatExecution) readEdited(place turnPlace) *string {
	root := e.turnRoot
	for _, checkout := range e.turnCheckouts {
		if checkout.id == place.checkout {
			root = checkout.root
		}
	}
	return readEditedFile(root, place.path)
}

// recordEdits adds edits that the agent confirmed to what the turn changed, and returns
// the evidence for all of its files. changed is false if the edits tell nothing new.
func (e *chatExecution) recordEdits(edits []fileEdit) (evidence []storedTurnEvidence, changed bool, err error) {
	if e.turnEdited == nil {
		e.turnEdited = map[turnPlace]*turnFile{}
	}
	for _, edit := range edits {
		place := e.place(edit.Path)
		// A net diff knows all about the Chat's own checkout, but may leave out others.
		if place.path == "" || e.turnHasDiff && place.checkout == "" {
			continue
		}
		previous := e.beside(place, edit.PreviousPath)
		file := e.turnEdited[place]
		if file != nil && edit.pathOnly() && (previous == "" || previous == file.previous) {
			continue
		}
		if from := (turnPlace{place.checkout, previous}); e.turnEdited[from] != nil {
			file = e.turnEdited[from]
			delete(e.turnEdited, from)
			previous = cmp.Or(file.previous, previous)
		}
		if file == nil {
			file = &turnFile{}
		}
		e.turnEdited[place] = file
		file.previous = cmp.Or(previous, file.previous)
		file.record(func() *string { return e.readEdited(place) }, edit)
		if file.evidence, err = prepareTurnEvidence(file.diff(place)); err != nil {
			return nil, false, err
		}
		changed = true
	}
	if !changed {
		return nil, false, nil
	}
	return e.turnEvidence(), true, nil
}

// turnPatch is how a file changed while the agent answered one message, whoever changed it.
type turnPatch struct {
	Path  string `json:"path"`
	Patch string `json:"patch"`
}

// replacesUnknown tells whether the agent replaced a whole file without telling what it held.
func (e *chatExecution) replacesUnknown() bool {
	for _, file := range e.turnEdited {
		if file.replacesUnknown() {
			return true
		}
	}
	return false
}

// recordReplaced finds what the files held that the agent replaced as a whole. The patches
// of a file are in order and lead from the start of the turn to the text that the agent
// left, or they are not used. Other files in them are not the agent's.
func (e *chatExecution) recordReplaced(patches []turnPatch) (evidence []storedTurnEvidence, changed bool, err error) {
	for place, file := range e.turnEdited {
		if !file.replacesUnknown() {
			continue
		}
		var edits []textEdit
		for _, patch := range patches {
			if e.place(patch.Path) == place {
				edits = append(edits, patchTextEdits(patch.Patch)...)
			}
		}
		if len(edits) == 0 {
			continue
		}
		before, ok := undoTextEdits(*file.after, edits)
		if !ok {
			continue
		}
		file.before = &before
		if file.evidence, err = prepareTurnEvidence(file.diff(place)); err != nil {
			return nil, false, err
		}
		changed = true
	}
	return e.turnEvidence(), changed, nil
}

// turnEvidence is all that the turn changed: its net diff, and the edits of files that the
// net diff does not have.
func (e *chatExecution) turnEvidence() []storedTurnEvidence {
	evidence := slices.Clone(e.turnNet)
	for place, file := range e.turnEdited {
		if !slices.ContainsFunc(e.turnNet, func(item storedTurnEvidence) bool { return place == turnPlace{item.checkout, item.path} }) {
			evidence = append(evidence, file.evidence...)
		}
	}
	return evidence
}

// recordNetDiff takes what the agent reports as the net change of the turn. Even an empty
// one supersedes all edits in the Chat's own checkout.
func (e *chatExecution) recordNetDiff(thread *c.ChatThread, write *chatWrite, evidence []storedTurnEvidence, now string) {
	e.turnHasDiff, e.turnNet = true, evidence
	maps.DeleteFunc(e.turnEdited, func(place turnPlace, _ *turnFile) bool { return place.checkout == "" })
	e.writeTurnFiles(thread, write, e.turnEvidence(), now)
}

// writeTurnFiles stores what the turn changed. Its count is that of the files to show:
// none while the change of any file is not known exactly.
func (e *chatExecution) writeTurnFiles(thread *c.ChatThread, write *chatWrite, evidence []storedTurnEvidence, now string) {
	key := "turn-diff:" + e.logicalTurn
	a := e.activities[key]
	if a == nil {
		if len(evidence) == 0 {
			return
		}
		a = &c.ChatActivity{ID: uuid.NewString(), ThreadID: thread.ID, TurnID: e.logicalTurn, LogicalTurnID: e.logicalTurn, Ordinal: thread.NextOrdinal, Kind: "tool", EventType: c.ChatTurnDiffUpdated, Status: "done", Title: "Diff", CreatedAt: now}
		thread.NextOrdinal++
		e.activities[key] = a
	}
	a.UpdatedAt = now
	a.Payload = map[string]any{"fileCount": 0}
	if exactTurnEvidence(evidence) {
		a.Payload["fileCount"] = len(evidence)
	}
	if len(evidence) > 0 {
		first := evidence[0].path
		for _, item := range evidence[1:] {
			first = min(first, item.path)
		}
		a.Payload["firstPath"] = first
	}
	write.Activities = append(write.Activities, *a)
	write.EvidenceTurnID, write.Evidence = e.logicalTurn, evidence
}

// edited reports files that the agent changed.
func (p *chatProviderTurn) edited(edits ...fileEdit) error {
	if len(edits) == 0 {
		return nil
	}
	return p.emit("provider.editedFiles", map[string]any{"edits": edits}, "")
}
