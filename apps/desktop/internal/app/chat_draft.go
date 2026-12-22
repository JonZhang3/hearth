package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type ChatDraftRuntime interface {
	SaveChatDraft(context.Context, c.ChatDraftUpdateInput) (*c.ChatThreadSnapshot, error)
}

// ChatDraftOwner survives tab/worktree switching. Flush serializes writes while
// allowing typing to continue, and never replaces a newer local generation with
// an older asynchronous acknowledgement.
type ChatDraftOwner struct {
	mu                 sync.Mutex
	writes             sync.Mutex
	runtime            ChatDraftRuntime
	threadID           string
	text               string
	document           json.RawMessage
	revision           int64
	generation         uint64
	documentGeneration uint64
	dirty              bool
	hold               int
	failure            error
}
type ChatDraftSnapshot struct {
	Text               string
	Document           json.RawMessage
	Revision           int64
	Generation         uint64
	DocumentGeneration uint64
	Dirty              bool
	Error              error
}

func NewChatDraftOwner(runtime ChatDraftRuntime, thread c.ChatThread) *ChatDraftOwner {
	return &ChatDraftOwner{runtime: runtime, threadID: thread.ID, text: thread.Draft, document: slices.Clone(thread.DraftDocument), revision: thread.DraftRevision}
}

// ViewSnapshot borrows the immutable document for rendering. Callers that need
// a writable copy must use Snapshot. DocumentGeneration changes independently of text.
func (owner *ChatDraftOwner) ViewSnapshot() ChatDraftSnapshot {
	owner.mu.Lock()
	defer owner.mu.Unlock()
	return ChatDraftSnapshot{Text: owner.text, Document: owner.document, Revision: owner.revision, Generation: owner.generation, DocumentGeneration: owner.documentGeneration, Dirty: owner.dirty, Error: owner.failure}
}
func (owner *ChatDraftOwner) Snapshot() ChatDraftSnapshot {
	s := owner.ViewSnapshot()
	s.Document = slices.Clone(s.Document)
	return s
}

func (owner *ChatDraftOwner) replaceDocument(document json.RawMessage) {
	if !bytes.Equal(owner.document, document) {
		owner.document = slices.Clone(document)
		owner.documentGeneration++
	}
}
func (owner *ChatDraftOwner) Set(text string, document json.RawMessage) {
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if owner.text == text && bytes.Equal(owner.document, document) {
		return
	}
	owner.text = text
	owner.replaceDocument(document)
	owner.generation++
	owner.dirty = true
	owner.failure = nil
}
func (owner *ChatDraftOwner) Accept(thread c.ChatThread) {
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if thread.ID != owner.threadID || thread.DraftRevision < owner.revision {
		return
	}
	if !owner.dirty && owner.hold == 0 {
		if owner.text != thread.Draft || !bytes.Equal(owner.document, thread.DraftDocument) {
			owner.text = thread.Draft
			owner.replaceDocument(thread.DraftDocument)
			owner.generation++
		}
		owner.revision = thread.DraftRevision
	}
}

// RestoreConflict replaces a conflicted draft only after the user chooses the newer saved version.
func (owner *ChatDraftOwner) RestoreConflict(thread c.ChatThread) bool {
	owner.mu.Lock()
	defer owner.mu.Unlock()
	var conflict *c.RuntimeError
	if thread.ID != owner.threadID || thread.DraftRevision <= owner.revision || !errors.As(owner.failure, &conflict) || conflict.Code != "CHAT_DRAFT_REVISION_CONFLICT" {
		return false
	}
	owner.replaceLocked(thread)
	return true
}

// Replace takes over the stored draft in place of what is written here.
func (owner *ChatDraftOwner) Replace(thread c.ChatThread) {
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if thread.ID == owner.threadID && thread.DraftRevision >= owner.revision {
		owner.replaceLocked(thread)
	}
}

func (owner *ChatDraftOwner) replaceLocked(thread c.ChatThread) {
	owner.text, owner.revision = thread.Draft, thread.DraftRevision
	owner.replaceDocument(thread.DraftDocument)
	owner.generation++
	owner.dirty, owner.failure = false, nil
}

func (owner *ChatDraftOwner) Flush(ctx context.Context) error {
	owner.writes.Lock()
	defer owner.writes.Unlock()
	for {
		owner.mu.Lock()
		if !owner.dirty {
			err := owner.failure
			owner.mu.Unlock()
			return err
		}
		generation := owner.generation
		input := c.ChatDraftUpdateInput{ThreadID: owner.threadID, Draft: owner.text, Document: slices.Clone(owner.document), ExpectedDraftRevision: owner.revision}
		owner.mu.Unlock()
		snapshot, err := owner.runtime.SaveChatDraft(ctx, input)
		owner.mu.Lock()
		if err != nil {
			owner.failure = err
			owner.mu.Unlock()
			return err
		}
		if snapshot == nil || snapshot.Thread.ID != owner.threadID || snapshot.Thread.DraftRevision <= owner.revision {
			owner.failure = errors.New("invalid Chat draft acknowledgement")
			err = owner.failure
			owner.mu.Unlock()
			return err
		}
		owner.revision = snapshot.Thread.DraftRevision
		owner.dirty = owner.generation != generation
		owner.failure = nil
		owner.mu.Unlock()
	}
}

// HoldSubmission prevents a remote draft-clear event from erasing text typed
// while a send acknowledgement is in flight. Finish must run for every hold.
func (owner *ChatDraftOwner) HoldSubmission() uint64 {
	owner.mu.Lock()
	defer owner.mu.Unlock()
	owner.hold++
	return owner.generation
}
func (owner *ChatDraftOwner) FinishSubmission(generation uint64, thread *c.ChatThread, accepted bool) {
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if owner.hold > 0 {
		owner.hold--
	}
	if thread == nil || thread.ID != owner.threadID {
		return
	}
	owner.revision = max(owner.revision, thread.DraftRevision)
	if accepted && owner.generation == generation {
		owner.text = thread.Draft
		owner.replaceDocument(thread.DraftDocument)
		owner.dirty = false
		owner.generation++
	} else if owner.generation != generation {
		owner.dirty = true
	}
}
