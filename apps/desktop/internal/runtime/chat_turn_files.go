package runtime

import (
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

// Confirmed edits establish file identity, but cannot establish a net line count.
func (e *chatExecution) recordEditedPaths(thread *c.ChatThread, write *chatWrite, files []c.SourceControlDiff, now string) error {
	if e.turnHasDiff {
		return nil
	}
	if e.turnEdited == nil {
		e.turnEdited = map[string]string{}
	}
	changed := false
	for _, file := range files {
		path := turnFilePath(e.turnRoot, file.Path)
		if path == "" {
			continue
		}
		previous := turnFilePath(e.turnRoot, file.PreviousPath)
		if prior, exists := e.turnEdited[path]; exists && (previous == "" || previous == prior) {
			continue
		}
		if origin, exists := e.turnEdited[previous]; exists {
			delete(e.turnEdited, previous)
			if origin != "" {
				previous = origin
			}
		}
		e.turnEdited[path] = previous
		changed = true
	}
	if !changed {
		return nil
	}
	paths := make([]c.SourceControlDiff, 0, len(e.turnEdited))
	for path, previous := range e.turnEdited {
		paths = append(paths, c.SourceControlDiff{Path: path, PreviousPath: previous, State: "missing"})
	}
	evidence, err := prepareTurnEvidence(paths)
	if err != nil {
		return err
	}
	e.writeTurnFiles(thread, write, evidence, now)
	return nil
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

func (p *chatProviderTurn) editedPath(path string) error {
	if path == "" {
		return nil
	}
	return p.emit("provider.editedFiles", map[string]any{"files": []c.SourceControlDiff{{Path: path}}}, "")
}
