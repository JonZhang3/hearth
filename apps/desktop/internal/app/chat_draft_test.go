package app

import (
	"context"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type draftRuntimeFunc func(context.Context, c.ChatDraftUpdateInput) (*c.ChatThreadSnapshot, error)

func (f draftRuntimeFunc) SaveChatDraft(ctx context.Context, input c.ChatDraftUpdateInput) (*c.ChatThreadSnapshot, error) {
	return f(ctx, input)
}

// Typing during an asynchronous save must be persisted after its predecessor;
// acknowledging the older generation must not restore old editor contents.
func TestChatDraftTypingDuringSavePreservesNewestInput(t *testing.T) {
	started := make(chan c.ChatDraftUpdateInput, 2)
	release := make(chan struct{})
	sink := draftRuntimeFunc(func(ctx context.Context, input c.ChatDraftUpdateInput) (*c.ChatThreadSnapshot, error) {
		started <- input
		if input.ExpectedDraftRevision == 0 {
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: input.ThreadID, Draft: input.Draft, DraftDocument: input.Document, DraftRevision: input.ExpectedDraftRevision + 1}}, nil
	})
	owner := NewChatDraftOwner(sink, c.ChatThread{ID: "thread"})
	owner.Set("first", nil)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- owner.Flush(ctx) }()
	first := <-started
	owner.Set("newest", nil)
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	second := <-started
	if first.Draft != "first" || second.Draft != "newest" || second.ExpectedDraftRevision != 1 {
		t.Fatal("new input lost its durable revision ownership", first, second)
	}
	snapshot := owner.Snapshot()
	if snapshot.Text != "newest" || snapshot.Dirty || snapshot.Revision != 2 {
		t.Fatal("older acknowledgement restored stale input", snapshot)
	}
}

// A submission-clear event may arrive before its response. New text remains
// owned by the editor, while a revision conflict retains the complete draft.
func TestChatDraftSubmissionAndConflictRetainNewInput(t *testing.T) {
	sink := draftRuntimeFunc(func(_ context.Context, input c.ChatDraftUpdateInput) (*c.ChatThreadSnapshot, error) {
		return nil, &c.RuntimeError{Code: "CHAT_DRAFT_REVISION_CONFLICT"}
	})
	owner := NewChatDraftOwner(sink, c.ChatThread{ID: "thread", Draft: "sent", DraftRevision: 4})
	generation := owner.HoldSubmission()
	owner.Set("typed while sending", nil)
	cleared := c.ChatThread{ID: "thread", DraftRevision: 5}
	owner.Accept(cleared)
	owner.FinishSubmission(generation, &cleared, true)
	if err := owner.Flush(context.Background()); err == nil {
		t.Fatal("conflict was hidden")
	}
	snapshot := owner.Snapshot()
	if snapshot.Text != "typed while sending" || !snapshot.Dirty || snapshot.Revision != 5 || snapshot.Error == nil {
		t.Fatal("send response or conflict erased the newer draft", snapshot)
	}
	newer := c.ChatThread{ID: "thread", Draft: "other writer", DraftRevision: 6}
	owner.Accept(newer)
	if owner.Snapshot().Text != "typed while sending" || !owner.RestoreConflict(newer) || owner.Snapshot().Dirty || owner.Snapshot().Text != newer.Draft {
		t.Fatal("the newer saved version must replace local text only on explicit reload")
	}

}
