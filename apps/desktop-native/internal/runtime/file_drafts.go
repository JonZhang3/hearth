package runtime

import (
	"fmt"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"reflect"
)

type fileDraftState struct {
	owner          string
	revision       int64
	workspace, tab string
	content        *string
	baseline       *c.FileDiskBaseline
}

// UpdateFileDraft rebases recovery data under the same lock as Workspace writes.
// A delayed editor cannot overwrite navigation, recreate a closed Tab, change
// file identity, or replace a more recent draft accepted from its owner.
func (s *SessionSnapshotStore) UpdateFileDraft(input *c.FileDraftUpdateInput) (*c.FileDraftUpdateResult, error) {
	copy := *input
	if input.DirtyDraftContent != nil {
		value := *input.DirtyDraftContent
		copy.DirtyDraftContent = &value
	}
	if input.DiskBaseline != nil {
		baseline := *input.DiskBaseline
		if baseline.Mtime != nil {
			value := *baseline.Mtime
			baseline.Mtime = &value
		}
		if baseline.Size != nil {
			value := *baseline.Size
			baseline.Size = &value
		}
		copy.DiskBaseline = &baseline
	}
	input = &copy
	s.mu.Lock()
	revision, err := func() (int64, error) {
		session, err := s.getWorkspaceLocked(input.WorkspaceID)
		if err != nil {
			return 0, err
		}
		var file *c.FileTab
		for _, tab := range session.Tabs {
			if current, ok := tab.(*c.FileTab); ok && current.ID == input.TabID && current.WorkspaceID == input.WorkspaceID && current.ExternalPath == nil {
				file = current
				break
			}
		}
		if file == nil {
			return 0, fmt.Errorf("File draft owner is no longer present")
		}
		if s.fileDrafts == nil {
			s.fileDrafts = map[string]fileDraftState{}
		}
		key := input.WorkspaceID + ":" + input.TabID
		previous, claimed := s.fileDrafts[key]
		if claimed && previous.owner != input.OwnerID {
			if previous.content != nil {
				return 0, fmt.Errorf("File draft belongs to another editor")
			}
			claimed = false
		}
		if claimed && input.Revision <= previous.revision {
			if input.Revision == previous.revision && (!reflect.DeepEqual(input.DirtyDraftContent, previous.content) || !reflect.DeepEqual(input.DiskBaseline, previous.baseline)) {
				return 0, fmt.Errorf("A file draft revision cannot identify different content")
			}
			return previous.revision, nil
		}
		next, err := cloneSession(session)
		if err != nil {
			return 0, err
		}
		for _, tab := range next.Tabs {
			if current, ok := tab.(*c.FileTab); ok && current.ID == input.TabID {
				current.DirtyDraftContent = input.DirtyDraftContent
				current.DiskBaseline = input.DiskBaseline
				break
			}
		}
		next.UpdatedAt = s.timestamp()
		if _, err = s.updateLocked(next); err != nil {
			return 0, err
		}
		s.fileDrafts[key] = fileDraftState{owner: input.OwnerID, revision: input.Revision, workspace: input.WorkspaceID, tab: input.TabID, content: input.DirtyDraftContent, baseline: input.DiskBaseline}
		return input.Revision, nil
	}()
	s.mu.Unlock()
	s.drainNotifications()
	if err != nil {
		return nil, err
	}
	// ACK means durable recovery, including a retry of an already accepted revision.
	if err = s.Flush(); err != nil {
		return nil, err
	}
	return &c.FileDraftUpdateResult{Revision: revision}, nil
}
func (s *SessionSnapshotStore) overlayFileDraftsLocked(session *c.WorkspaceSession) {
	for i, tab := range session.Tabs {
		file, ok := tab.(*c.FileTab)
		if !ok || file.ExternalPath != nil || file.WorkspaceID != session.WorkspaceID {
			continue
		}
		if draft, ok := s.fileDrafts[session.WorkspaceID+":"+file.ID]; ok {
			copy := *file
			copy.DirtyDraftContent = draft.content
			copy.DiskBaseline = draft.baseline
			session.Tabs[i] = &copy
		}
	}
}
func (s *SessionSnapshotStore) pruneFileDraftsLocked(session *c.WorkspaceSession) {
	present := map[string]bool{}
	for _, tab := range session.Tabs {
		if file, ok := tab.(*c.FileTab); ok && file.ExternalPath == nil {
			present[file.ID] = true
		}
	}
	for key, draft := range s.fileDrafts {
		if draft.workspace == session.WorkspaceID && !present[draft.tab] {
			delete(s.fileDrafts, key)
		}
	}
}
