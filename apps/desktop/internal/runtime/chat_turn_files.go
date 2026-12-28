package runtime

import (
	"cmp"
	"path/filepath"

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

// recordEdits adds edits that the agent confirmed to what the turn changed, and returns
// the evidence for all of its files. changed is false if the edits tell nothing new.
func (e *chatExecution) recordEdits(edits []fileEdit) (evidence []storedTurnEvidence, changed bool, err error) {
	if e.turnHasDiff {
		return nil, false, nil
	}
	if e.turnEdited == nil {
		e.turnEdited = map[string]*turnFile{}
	}
	for _, edit := range edits {
		path := turnFilePath(e.turnRoot, edit.Path)
		if path == "" {
			continue
		}
		previous := turnFilePath(e.turnRoot, edit.PreviousPath)
		file := e.turnEdited[path]
		if file != nil && edit.pathOnly() && (previous == "" || previous == file.previous) {
			continue
		}
		if origin := e.turnEdited[previous]; origin != nil {
			delete(e.turnEdited, previous)
			file = origin
			previous = cmp.Or(origin.previous, previous)
		}
		if file == nil {
			file = &turnFile{}
		}
		e.turnEdited[path] = file
		file.previous = cmp.Or(previous, file.previous)
		file.record(e.turnRoot, path, edit)
		if file.evidence, err = prepareTurnEvidence(file.diff(path)); err != nil {
			return nil, false, err
		}
		changed = true
	}
	for _, file := range e.turnEdited {
		evidence = append(evidence, file.evidence...)
	}
	return evidence, changed, nil
}

// Even an empty aggregate supersedes all intermediate edit acknowledgments.
func (e *chatExecution) recordNetDiff(thread *c.ChatThread, write *chatWrite, evidence []storedTurnEvidence, now string) {
	e.turnHasDiff = true
	e.turnEdited = nil
	e.writeTurnFiles(thread, write, evidence, now)
}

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
	a.Payload = map[string]any{"fileCount": len(evidence)}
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
