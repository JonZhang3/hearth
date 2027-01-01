package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// WorktreeUpdateRouter owns remote dispatch and mirror updates. It must obey
// explicit host routing and never report unhandled for an SSH-owned Worktree.
type WorktreeUpdateRouter interface {
	RouteWorktreeUpdate(context.Context, c.Request) (*c.Worktree, bool, error)
}
type WorktreeUpdateStorage interface {
	WorktreeExecutionStorage
	GetWorktree(string) (*c.Worktree, error)
	UpdateWorktreeDisplayName(string, string) (*c.Worktree, error)
}
type WorktreeUpdateService struct {
	storage    WorktreeUpdateStorage
	router     WorktreeUpdateRouter
	operations *KeyedOperationQueue
}

func NewWorktreeUpdateService(storage WorktreeUpdateStorage, router WorktreeUpdateRouter, operations *KeyedOperationQueue) *WorktreeUpdateService {
	if storage == nil || router == nil || operations == nil {
		panic("Worktree update requires storage, routing and shared Project queue")
	}
	return &WorktreeUpdateService{storage, router, operations}
}
func (s *WorktreeUpdateService) Handle(ctx context.Context, request c.Request) (*c.Worktree, error) {
	if request.Method != "worktree.update" {
		return nil, errors.New("unsupported Worktree update method")
	}
	input, err := c.ParseWorktreeUpdateInput(request.Params)
	if err != nil {
		return nil, err
	}
	request.Params, err = json.Marshal(input)
	if err != nil {
		return nil, err
	}
	if worktree, handled, err := s.router.RouteWorktreeUpdate(ctx, request); err != nil || handled {
		return worktree, err
	}
	worktree, err := s.storage.GetWorktree(input.WorktreeID)
	if err != nil {
		return nil, err
	}
	if worktree == nil {
		return nil, sshPromptError("WORKTREE_NOT_FOUND", "Worktree "+input.WorktreeID+" does not exist.")
	}
	result, err := s.operations.Run(worktree.ProjectID, func() (any, error) {
		// A partially composed router must never turn remote failure into local writes.
		if err := AssertLocalWorktree(s.storage, input.WorktreeID); err != nil {
			return nil, err
		}
		return s.storage.UpdateWorktreeDisplayName(input.WorktreeID, input.DisplayName)
	})
	if err != nil {
		return nil, err
	}
	return result.(*c.Worktree), nil
}
