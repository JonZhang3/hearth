package runtime

import (
	"fmt"
	"reflect"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type fileDraftState struct {
	owner         string
	revision      int64
	worktree, tab string
	content       *string
	baseline      *c.FileDiskBaseline
}

// UpdateFileDraft rebases recovery data under the same lock as Worktree writes.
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
		if _, err := s.getWorktreeLocked(input.WorktreeID); err != nil {
			return 0, err
		}
		// The Worktree's one shared File Tab holds the draft every view of
		// the file shows; a file no view holds any more takes none.
		ref := fileRef{input.WorktreeID, input.TabID}
		current := s.files[ref]
		if current == nil || current.WorktreeID != input.WorktreeID || current.ExternalPath != nil || s.tabOwnerLocked(input.WorktreeID, input.TabID, "") == "" {
			return 0, fmt.Errorf("File draft owner is no longer present")
		}
		if s.fileDrafts == nil {
			s.fileDrafts = map[string]fileDraftState{}
		}
		key := input.WorktreeID + ":" + input.TabID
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
		next := cloneFileTab(current)
		next.DirtyDraftContent, next.DiskBaseline = input.DirtyDraftContent, input.DiskBaseline
		s.files[ref] = next
		s.dirtyFiles[ref] = true
		s.fileDrafts[key] = fileDraftState{owner: input.OwnerID, revision: input.Revision, worktree: input.WorktreeID, tab: input.TabID, content: input.DirtyDraftContent, baseline: input.DiskBaseline}
		s.notifyLocked(input.WorktreeID)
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

// pruneFilesLocked forgets the File Tabs, and their drafts, that no view of
// the Worktree still shows.
func (s *SessionSnapshotStore) pruneFilesLocked(worktree string) {
	present := map[string]bool{}
	for _, id := range s.worktreeViews[worktree] {
		if view := s.views[id]; view != nil {
			for _, tab := range view.Tabs {
				if file, ok := tab.(*c.FileTab); ok {
					present[file.ID] = true
				}
			}
		}
	}
	for key, draft := range s.fileDrafts {
		if draft.worktree == worktree && !present[draft.tab] {
			delete(s.fileDrafts, key)
		}
	}
	for ref := range s.files {
		if ref.worktree == worktree && !present[ref.id] {
			delete(s.files, ref)
			s.dirtyFiles[ref] = true
		}
	}
}
